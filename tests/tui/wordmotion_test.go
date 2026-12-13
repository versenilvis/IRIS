package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Gaurav-Gosain/tuitest"
)

const ctrlLeft = "\x1b[1;5D"

func wordKeyHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	for _, sub := range []string{".config/iris", ".local/share/iris", ".cache"} {
		if err := os.MkdirAll(filepath.Join(home, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	extra := "bindkey '^[[1;5D' backward-word\n"
	if err := os.WriteFile(filepath.Join(home, ".zshrc.extra"), []byte(extra), 0o644); err != nil {
		t.Fatal(err)
	}
	return home
}

func promptLine(t *testing.T, term *tuitest.Terminal) string {
	t.Helper()
	for line := range strings.SplitSeq(screen(term), "\n") {
		if after, ok := strings.CutPrefix(line, "> "); ok {
			return strings.TrimSpace(after)
		}
	}
	return ""
}

// The reported failure: ctrl+arrow left iris' idea of the line out of step with
// the shell's, and the plain arrows afterwards did nothing at all.
func TestArrowsStillWorkAfterCtrlArrow(t *testing.T) {
	term := startIn(t, wordKeyHome(t))

	if err := term.Type("echo hello world"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(2 * time.Second); err != nil {
		t.Fatal(err)
	}

	for _, k := range []string{ctrlLeft, "\x1b[D", "\x1b[D"} {
		if err := term.SendKeys(k); err != nil {
			t.Fatal(err)
		}
		if err := term.WaitStable(time.Second); err != nil {
			t.Fatal(err)
		}
	}
	if err := term.Type("X"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(2 * time.Second); err != nil {
		t.Fatal(err)
	}

	// ctrl+left parks on the 'w', two lefts step back over "o ", so X lands
	// between "hell" and "o world"
	if got := promptLine(t, term); got != "echo hellXo world" {
		t.Errorf("prompt = %q; want %q\n%s", got, "echo hellXo world", screen(term))
	}
}
