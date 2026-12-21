package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Gaurav-Gosain/tuitest"
	"github.com/versenilvis/iris/integration"
	"github.com/versenilvis/iris/internal/scoring"
)

func predictionHome(t *testing.T) string {
	t.Helper()
	home := wordKeyHome(t)
	extra, _ := os.ReadFile(filepath.Join(home, ".zshrc.extra"))
	extra = append(extra, []byte("zle -N _iris_send_lbuffer\nadd-zle-hook-widget line-pre-redraw _iris_send_lbuffer\n")...)
	if err := os.WriteFile(filepath.Join(home, ".zshrc.extra"), extra, 0o644); err != nil {
		t.Fatal(err)
	}

	dbPath := filepath.Join(home, ".local/share/iris/history.db")
	store, err := scoring.NewFrecencyStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	_ = os.WriteFile(filepath.Join(home, "justfile"), []byte("build:\n\techo building\nreload:\n\techo reloading\n"), 0o644)
	_ = store.Record(ctx, "just reload", home, 0)
	_ = store.Record(ctx, "git add .", home, 0)

	return home
}

func TestPredictionShowsHintAndExpandsOnRightArrow(t *testing.T) {
	home := predictionHome(t)
	term := startIn(t, home, "IRIS_CORE_MODE=history")
	defer func() { _ = term.Close() }()

	if err := term.Type("just "); err != nil {
		t.Fatal(err)
	}
	waitForPrediction(t, term, "just reload")

	if err := term.SendKeys("\x1b[C"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(2 * time.Second); err != nil {
		t.Fatal(err)
	}

	if got := promptLine(t, term); got != "just reload" {
		t.Fatalf("prompt = %q; want %q\nscreen:\n%s", got, "just reload", screen(term))
	}
}

func TestPredictionUnrelatedInputDoesNotShowOrExpand(t *testing.T) {
	home := predictionHome(t)
	_ = os.Remove(filepath.Join(home, "justfile"))
	term := startIn(t, home, "IRIS_CORE_MODE=history")
	defer func() { _ = term.Close() }()

	if err := term.Type("jar "); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(2 * time.Second); err != nil {
		t.Fatal(err)
	}

	if got := screen(term); strings.Contains(got, integration.PredictionSymbol) || strings.Contains(got, "just reload") {
		t.Fatalf("expected no prediction hint for unrelated input 'jar ', got screen:\n%s", got)
	}

	if err := term.SendKeys("\x1b[C"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(2 * time.Second); err != nil {
		t.Fatal(err)
	}

	if got := promptLine(t, term); got != "jar" {
		t.Fatalf("prompt = %q; want 'jar'\nscreen:\n%s", got, screen(term))
	}
}

func TestSeparatePredictionBindings(t *testing.T) {
	for _, mode := range []string{"history", "spec"} {
		for _, key := range []string{"tab", "right", "disabled"} {
			t.Run(mode+"/"+key, func(t *testing.T) {
				home := predictionHome(t)
				store, err := scoring.NewFrecencyStore(filepath.Join(home, ".local/share/iris/history.db"))
				if err != nil {
					t.Fatal(err)
				}
				for _, session := range []string{"one", "two"} {
					if e := store.Record(t.Context(), "just build", home, 0); e != nil {
						t.Fatal(e)
					}
					id, e := store.StartExecution(t.Context(), scoring.HistoryEntry{Cmd: "just reload", RanAtNS: 1}, scoring.Execution{Session: session, Pane: session, CWD: home})
					if e != nil {
						t.Fatal(e)
					}
					if e = store.FinishExecution(t.Context(), id, time.Second, 0); e != nil {
						t.Fatal(e)
					}
				}
				if err = store.Close(); err != nil {
					t.Fatal(err)
				}
				if key == "disabled" {
					if err := os.WriteFile(filepath.Join(home, ".config/iris/config.toml"), []byte("[core]\nprediction=false\n"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.WriteFile(filepath.Join(home, ".zsh_history"), []byte(": 1700000000:0;just build\n"), 0600); err != nil {
					t.Fatal(err)
				}
				term := startIn(t, home, "IRIS_CORE_MODE="+mode)
				if err := term.Type("just "); err != nil {
					t.Fatal(err)
				}
				if err := term.WaitForText("Accept", 3*time.Second); err != nil {
					t.Fatalf("missing menu: %s", screen(term))
				}
				if key != "disabled" {
					waitForPrediction(t, term, "just reload")
				} else if err := term.WaitStable(time.Second); err != nil {
					t.Fatal(err)
				}
				line := promptLine(t, term)
				if !strings.HasPrefix(line, "just build") || strings.Contains(line, integration.PredictionSymbol+" just reload") != (key != "disabled") {
					t.Fatalf("unexpected hints: %s", screen(term))
				}
				want := "just build"
				binding := tuitest.Tab
				if key == "right" {
					binding = "\x1b[C"
					want = "just reload"
				}
				if err := term.SendKeys(binding); err != nil {
					t.Fatal(err)
				}
				if err := term.WaitStable(time.Second); err != nil {
					t.Fatal(err)
				}
				if got := promptLine(t, term); got != want {
					t.Fatalf("want %q, got %q\n%s", want, got, screen(term))
				}
			})
		}
	}
}

func TestRightArrowPassesThroughWhenNoPrediction(t *testing.T) {
	home := wordKeyHome(t)
	term := startIn(t, home, "IRIS_CORE_MODE=history")
	defer func() { _ = term.Close() }()

	if err := term.Type("echo hello"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(2 * time.Second); err != nil {
		t.Fatal(err)
	}

	if err := term.SendKeys("\x1b[D\x1b[D"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(2 * time.Second); err != nil {
		t.Fatal(err)
	}

	if err := term.SendKeys("\x1b[C"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(2 * time.Second); err != nil {
		t.Fatal(err)
	}

	if got := promptLine(t, term); got != "echo hello" {
		t.Fatalf("prompt = %q; want 'echo hello'", got)
	}
}

func TestTabIgnoresPredictionWhenNoMenuSelection(t *testing.T) {
	home := wordKeyHome(t)
	extra, _ := os.ReadFile(filepath.Join(home, ".zshrc.extra"))
	extra = append(extra, []byte("zle -N _iris_send_lbuffer\nadd-zle-hook-widget line-pre-redraw _iris_send_lbuffer\n")...)
	if err := os.WriteFile(filepath.Join(home, ".zshrc.extra"), extra, 0o644); err != nil {
		t.Fatal(err)
	}

	dbPath := filepath.Join(home, ".local/share/iris/history.db")
	store, err := scoring.NewFrecencyStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	_ = store.Record(ctx, "custom_deploy --prod", home, 0)

	term := startIn(t, home, "IRIS_CORE_MODE=history")
	defer func() { _ = term.Close() }()

	if err := term.Type("custom_deploy "); err != nil {
		t.Fatal(err)
	}
	waitForPrediction(t, term, "custom_deploy --prod")

	// tab must not expand the prediction when no menu selection exists
	if err := term.SendKeys("\t"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(2 * time.Second); err != nil {
		t.Fatal(err)
	}

	if err := term.Type("x"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitForText("custom_deploy x", time.Second); err != nil {
		t.Fatalf("Tab accepted prediction: %s", screen(term))
	}
}

func TestTabPassesThroughWhenNoPredictionAndNoMenu(t *testing.T) {
	home := wordKeyHome(t)
	term := startIn(t, home, "IRIS_CORE_MODE=history")
	defer func() { _ = term.Close() }()

	if err := term.Type("echo hello"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(2 * time.Second); err != nil {
		t.Fatal(err)
	}

	promptBefore := promptLine(t, term)

	// tab with no prediction and no menu goes to shell (zsh autocomplete or noop)
	if err := term.SendKeys("\t"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(2 * time.Second); err != nil {
		t.Fatal(err)
	}

	// iris must not intercept it (the line stays as-is or shell handles it)
	if got := promptLine(t, term); got != promptBefore && got != "echo hello" {
		t.Fatalf("tab was intercepted unexpectedly: prompt = %q; want %q", got, promptBefore)
	}
}

func TestMenuGhostTextExpandsOnRightArrow(t *testing.T) {
	home := wordKeyHome(t)
	extra, _ := os.ReadFile(filepath.Join(home, ".zshrc.extra"))
	extra = append(extra, []byte("zle -N _iris_send_lbuffer\nadd-zle-hook-widget line-pre-redraw _iris_send_lbuffer\n")...)
	if err := os.WriteFile(filepath.Join(home, ".zshrc.extra"), extra, 0o644); err != nil {
		t.Fatal(err)
	}

	hist := ": 1700000000:0;npx tailwindcss -i input.css\n"
	if err := os.WriteFile(filepath.Join(home, ".zsh_history"), []byte(hist), 0o644); err != nil {
		t.Fatal(err)
	}

	term := startIn(t, home, "IRIS_CORE_MODE=history")
	defer func() { _ = term.Close() }()

	if err := term.Type("np"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(2 * time.Second); err != nil {
		t.Fatal(err)
	}

	if err := term.SendKeys("\x1b[C"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(2 * time.Second); err != nil {
		t.Fatal(err)
	}

	if got := promptLine(t, term); got != "npx tailwindcss -i input.css" {
		t.Fatalf("prompt = %q; want 'npx tailwindcss -i input.css'\nscreen:\n%s", got, screen(term))
	}
}

func TestMenuGhostTextExpandsOnTab(t *testing.T) {
	home := wordKeyHome(t)
	extra, _ := os.ReadFile(filepath.Join(home, ".zshrc.extra"))
	extra = append(extra, []byte("zle -N _iris_send_lbuffer\nadd-zle-hook-widget line-pre-redraw _iris_send_lbuffer\n")...)
	if err := os.WriteFile(filepath.Join(home, ".zshrc.extra"), extra, 0o644); err != nil {
		t.Fatal(err)
	}

	hist := ": 1700000000:0;npx tailwindcss -i input.css\n"
	if err := os.WriteFile(filepath.Join(home, ".zsh_history"), []byte(hist), 0o644); err != nil {
		t.Fatal(err)
	}

	term := startIn(t, home, "IRIS_CORE_MODE=history")
	defer func() { _ = term.Close() }()

	if err := term.Type("np"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(2 * time.Second); err != nil {
		t.Fatal(err)
	}

	if err := term.SendKeys("\t"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(2 * time.Second); err != nil {
		t.Fatal(err)
	}

	if got := promptLine(t, term); got != "npx tailwindcss -i input.css" {
		t.Fatalf("prompt = %q; want 'npx tailwindcss -i input.css'\nscreen:\n%s", got, screen(term))
	}
}

func TestMenuGhostTextExpandsPrefixN(t *testing.T) {
	home := wordKeyHome(t)
	extra, _ := os.ReadFile(filepath.Join(home, ".zshrc.extra"))
	extra = append(extra, []byte("zle -N _iris_send_lbuffer\nadd-zle-hook-widget line-pre-redraw _iris_send_lbuffer\n")...)
	if err := os.WriteFile(filepath.Join(home, ".zshrc.extra"), extra, 0o644); err != nil {
		t.Fatal(err)
	}

	hist := ": 1700000000:0;npx tailwindcss -i input.css\n: 1700000001:0;git commit -m 'change'\n: 1700000002:0;find . -name test\n"
	if err := os.WriteFile(filepath.Join(home, ".zsh_history"), []byte(hist), 0o644); err != nil {
		t.Fatal(err)
	}

	term := startIn(t, home, "IRIS_CORE_MODE=history")
	defer func() { _ = term.Close() }()

	if err := term.Type("n"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(2 * time.Second); err != nil {
		t.Fatal(err)
	}

	if err := term.SendKeys("\t"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(2 * time.Second); err != nil {
		t.Fatal(err)
	}

	if got := promptLine(t, term); got != "npx tailwindcss -i input.css" {
		t.Fatalf("prompt = %q; want 'npx tailwindcss -i input.css'\nscreen:\n%s", got, screen(term))
	}
}

func TestTabAcceptsVisiblePredictionAtEmptyPrompt(t *testing.T) {
	home := predictionHome(t)
	store, err := scoring.NewFrecencyStore(filepath.Join(home, ".local/share/iris/history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Record(t.Context(), "git add .", home, 0); err != nil {
		t.Fatal(err)
	}
	term := startIn(t, home, "IRIS_CORE_MODE=history")
	defer func() { _ = term.Close() }()
	waitForPrediction(t, term, "git add .")
	if err := term.SendKeys(tuitest.Tab); err != nil {
		t.Fatal(err)
	}
	if err := term.Type("x"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitForText("git add .x", time.Second); err != nil {
		t.Fatalf("expected editable prediction after Tab: %s", screen(term))
	}
}
