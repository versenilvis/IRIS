package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Gaurav-Gosain/tuitest"
)

// seedHistory writes a zsh history file whose entries share a prefix long
// enough to wrap the prompt onto several rows while the menu stays populated.
func seedHistory(t *testing.T, home, prefix string) {
	t.Helper()
	var b strings.Builder
	for _, suffix := range []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot"} {
		b.WriteString(": 1700000000:0;")
		b.WriteString(prefix)
		b.WriteString(suffix)
		b.WriteString("\n")
	}
	if err := os.WriteFile(filepath.Join(home, ".zsh_history"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func startWithHistory(t *testing.T, prefix, extraRC string) *tuitest.Terminal {
	t.Helper()
	home := t.TempDir()
	for _, sub := range []string{".config/iris", ".local/share/iris", ".cache"} {
		if err := os.MkdirAll(filepath.Join(home, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if extraRC != "" {
		if err := os.WriteFile(filepath.Join(home, ".zshrc.extra"), []byte(extraRC), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	seedHistory(t, home, prefix)
	return startIn(t, home,
		"IRIS_CORE_MODE=history",
		"IRIS_UI_MAX_HEIGHT=5",
		"IRIS_UI_GHOST_TEXT=0",
		"HISTFILE="+filepath.Join(home, ".zsh_history"),
	)
}

// TestBoxStaysWholeWhenTheCommandWraps types past the width of the terminal so
// the input takes several rows, then deletes back across the boundary. The box
// hangs off the cursor, so both directions move it and anything the new
// position does not cover is left on screen.
func TestBoxStaysWholeWhenTheCommandWraps(t *testing.T) {
	prefix := "echo " + strings.Repeat("z", 300) + " "
	term := startWithHistory(t, prefix, "")

	if err := term.Type(prefix[:40]); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitForText("history", 10*time.Second); err != nil {
		t.Fatalf("menu never appeared: %v\n%s", err, screen(term))
	}
	if err := term.WaitStable(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	assertBoxIntact(t, term, 5, "one row of input")

	// grow the input across two wrap boundaries
	if err := term.Type(prefix[40:250]); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(3 * time.Second); err != nil {
		t.Fatal(err)
	}
	assertBoxIntact(t, term, 5, "three rows of input")

	// and back to one row
	for range 210 {
		if err := term.SendKeys(tuitest.Backspace); err != nil {
			t.Fatal(err)
		}
	}
	if err := term.WaitStable(3 * time.Second); err != nil {
		t.Fatal(err)
	}
	assertBoxIntact(t, term, 5, "back to one row")
}

func TestHistoryPasteNavigation(t *testing.T) {
	const prompt = "project main\n> "
	t.Setenv("IRIS_TUI_PROMPT", prompt)
	// A shell plugin can delay the paste until after the menu would normally draw.
	term := startWithHistory(t, "echo ", `
_slow_paste() {
  sleep 0.05
  zle .bracketed-paste
}
zle -N bracketed-paste _slow_paste
`)
	long := ": " + strings.Repeat("q", cols+20)
	paste := "echo first\n  echo second\n" + long
	for _, key := range []tuitest.Key{tuitest.Key("\x1b[200~" + paste + "\n\x1b[201~"), "\r"} {
		if err := term.SendKeys(key); err != nil {
			t.Fatal(err)
		}
		if err := term.WaitStable(2 * time.Second); err != nil {
			t.Fatal(err)
		}
	}
	wrapped := strings.Replace(paste, long, long[:cols]+"\n"+long[cols:], 1)
	for i, step := range []struct {
		key  tuitest.Key
		want string
	}{
		{tuitest.Up, wrapped},
		{tuitest.Up, "echo foxtrot"},
		{tuitest.Down, wrapped},
		{tuitest.Tab, wrapped},
	} {
		if err := term.SendKeys(step.key); err != nil {
			t.Fatal(err)
		}
		if err := term.WaitStable(2 * time.Second); err != nil {
			t.Fatal(err)
		}
		got := screen(term)
		parts := strings.Split(got, prompt)
		if len(parts) != 3 || !strings.HasPrefix(parts[2], step.want) {
			t.Fatalf("broken history preview at step %d:\n%s", i, got)
		}
		if step.key == tuitest.Tab {
			if parts[2] != wrapped {
				t.Fatalf("Tab left stale output:\n%s", got)
			}
			continue
		}
		assertBoxIntact(t, term, 5, "after navigating")
		if col, want := findBox(term).col, len(long)%cols; col != want {
			t.Fatalf("step %d: menu at column %d, want initial column %d", i, col, want)
		}
		input, menu, _ := strings.Cut(parts[2], "╭")
		if !strings.Contains(menu, "just now") || !strings.Contains(menu, time.Unix(1700000000, 0).Format("2006-01-02")) {
			t.Fatalf("missing session or Zsh history timestamp:\n%s", menu)
		}
		if strings.TrimRight(input, " \n") != step.want || strings.Count(got, "╭") != 1 ||
			strings.Count(got, "│") != 10 || !strings.Contains(menu, "echo first ↵   echo second ↵") {
			t.Fatalf("broken menu at step %d:\n%s", i, got)
		}
	}
}
