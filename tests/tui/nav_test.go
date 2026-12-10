package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Gaurav-Gosain/tuitest"
)

// TestNavigatingOntoALongEntryKeepsTheBoxWhole walks the history menu with the
// arrow keys across entries of very different lengths. Selecting one rewrites
// the shell's line, so the input jumps between one row and several and the box
// moves with the cursor.
// TestBoxHoldsItsColumnWhileNavigating walks the list and checks the box does
// not slide sideways. Each step rewrites the shell's line to the selected
// entry, and entries differ in length, so a box that follows the cursor jumps
// to a new column under the entry the user is trying to read.
func startInFish(t *testing.T, home string, extraEnv ...string) *tuitest.Terminal {
	t.Helper()
	if _, err := exec.LookPath("fish"); err != nil {
		t.Skip("fish not installed")
	}
	bin := binary(t)
	confDir := filepath.Join(home, ".config", "fish")
	if err := os.MkdirAll(confDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fishrc := "set -g fish_greeting ''\nfunction fish_prompt\n    echo '> '\nend\neval (" + bin + " init fish | string collect)\n"
	if err := os.WriteFile(filepath.Join(confDir, "config.fish"), []byte(fishrc), 0o644); err != nil {
		t.Fatal(err)
	}

	cacheDir := t.TempDir()

	env := []string{
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"XDG_DATA_HOME=" + filepath.Join(home, ".local/share"),
		"XDG_CACHE_HOME=" + cacheDir,
		"SHELL=/usr/bin/fish",
		"IRIS_ACTIVE_SHELL=fish",
		"FISH_UNIT_TESTS_RUNNING=1", // Prevent detached man page completion generation.
		"PATH=" + os.Getenv("PATH"),
		"IRIS_UPDATER_CHECK_ON_STARTUP=false",
		"TERM=xterm-ghostty",
	}
	env = append(env, extraEnv...)

	term := tuitest.StartT(t, []string{bin, "--shell", "fish"},
		tuitest.WithSize(cols, rows),
		tuitest.WithEnv(env...),
		tuitest.WithDir(home),
	)

	if err := term.WaitForText(">", 5*time.Second); err != nil {
		t.Fatalf("iris never reached a prompt in fish: %v\n%s", err, term.Snapshot())
	}
	t.Cleanup(func() {
		if t.Failed() {
			return
		}
		// Let Fish and the wrapper reap their children before PTY teardown.
		if err := term.SendKeys("\x03"); err != nil {
			t.Error(err)
			return
		}
		if err := term.WaitFor(func(s tuitest.Screen) bool {
			last := strings.TrimSpace(s.Text())
			return last == ">" || strings.HasSuffix(last, "\n>")
		}, 5*time.Second); err != nil {
			t.Errorf("fish did not clear the prompt before exit: %v", err)
			return
		}
		if err := term.SendKeys("exit\n"); err != nil {
			t.Error(err)
			return
		}
		if err := term.WaitFor(func(s tuitest.Screen) bool {
			_, exited := s.ExitCode()
			return exited
		}, 5*time.Second); err != nil {
			t.Errorf("fish did not exit: %v", err)
		}
	})
	return term
}

func TestFishNavigationWithKittyKeys(t *testing.T) {
	home := t.TempDir()
	for _, sub := range []string{".config/iris", ".local/share/iris"} {
		if err := os.MkdirAll(filepath.Join(home, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	term := startInFish(t, home,
		"IRIS_CORE_MODE=spec",
		"IRIS_UI_MAX_HEIGHT=5",
	)

	if err := term.Type("git "); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitForText("Accept", 10*time.Second); err != nil {
		t.Fatalf("menu never appeared: %v\n%s", err, screen(term))
	}

	// navigate down using kitty keyboard sequence in fish
	if err := term.SendKeys("\x1b[57353u"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	if got := screen(term); !strings.Contains(got, "2/") {
		t.Fatalf("after kitty down in fish want 2/.. selection:\n%s", got)
	}

	// navigate up using kitty keyboard sequence in fish
	if err := term.SendKeys("\x1b[57352u"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	if got := screen(term); !strings.Contains(got, "1/") {
		t.Fatalf("after kitty up in fish want 1/.. selection:\n%s", got)
	}
}

func TestTabPreservesSubshellTailAndCursor(t *testing.T) {
	for _, tc := range []struct {
		name   string
		prefix string
		tail   string
	}{
		{"unquoted", "echo $(ls ", ")"},
		{"quoted", `echo "$(ls `, `)"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			term := start(t, "IRIS_CORE_MODE=spec", "IRIS_UI_GHOST_TEXT=0")
			input := tc.prefix + "--col" + tc.tail
			if err := term.Type(input); err != nil {
				t.Fatal(err)
			}
			if err := term.WaitForText("> "+input, 5*time.Second); err != nil {
				t.Fatal(err)
			}
			left := tuitest.Key(strings.Repeat(string(tuitest.Left), len(tc.tail)))
			if err := term.SendKeys(left); err != nil {
				t.Fatal(err)
			}
			if err := term.WaitForText(tc.prefix+"--color"+tc.tail, 5*time.Second); err != nil {
				t.Fatalf("completion is missing the closing delimiters: %v", err)
			}
			if err := term.SendKeys(tuitest.Tab); err != nil {
				t.Fatal(err)
			}
			if err := term.WaitForText("> "+tc.prefix+"--color"+tc.tail, 5*time.Second); err != nil {
				t.Fatalf("Tab did not insert the suggestion inside the delimiters: %v", err)
			}
			if err := term.Type("=auto"); err != nil {
				t.Fatal(err)
			}
			if err := term.WaitForText("> "+tc.prefix+"--color=auto"+tc.tail, 5*time.Second); err != nil {
				t.Fatalf("typing after Tab did not stay inside the delimiters: %v", err)
			}
		})
	}
}

func TestEnvVarTabTailQuoteAndBrace(t *testing.T) {
	home := t.TempDir()
	for _, sub := range []string{".config/iris", ".local/share/iris"} {
		if err := os.MkdirAll(filepath.Join(home, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	term := startIn(t, home,
		"IRIS_CORE_MODE=spec",
		"IRIS_UI_MAX_HEIGHT=5",
	)

	// define an unexported shell variable inside the live session
	if err := term.Type("IRIS_DEMO_TOK=secret123\r"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(2 * time.Second); err != nil {
		t.Fatal(err)
	}

	// 1) tail " inside double quotes must not get a trailing space on Tab
	if err := term.Type(`echo "Token: $IRIS_DEMO_T"`); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(time.Second); err != nil {
		t.Fatal(err)
	}
	if err := term.SendKeys("\x1b[D"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitForText("$IRIS_DEMO_TOK", 10*time.Second); err != nil {
		t.Fatalf("env var menu never appeared for quote tail: %v\n%s", err, screen(term))
	}
	if err := term.SendKeys("\t"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(time.Second); err != nil {
		t.Fatal(err)
	}
	scrQuote := screen(term)
	if !strings.Contains(scrQuote, `> echo "Token: $IRIS_DEMO_TOK"`) {
		t.Fatalf("expected quote tail prompt without space before \", got:\n%s", scrQuote)
	}

	// clear line and test 2) tail } inside braced var
	if err := term.SendKeys("\x15"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(time.Second); err != nil {
		t.Fatal(err)
	}
	if err := term.Type(`echo ${IRIS_DEMO_T}`); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(time.Second); err != nil {
		t.Fatal(err)
	}
	if err := term.SendKeys("\x1b[D"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitForText("${IRIS_DEMO_TOK", 10*time.Second); err != nil {
		t.Fatalf("env var menu never appeared for brace tail: %v\n%s", err, screen(term))
	}
	if err := term.SendKeys("\t"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(time.Second); err != nil {
		t.Fatal(err)
	}
	scrBrace := screen(term)
	if !strings.Contains(scrBrace, `> echo ${IRIS_DEMO_TOK}`) {
		t.Fatalf("expected brace tail prompt without space before }, got:\n%s", scrBrace)
	}
}

func TestMultilineCurlSessionVarInRealShell(t *testing.T) {
	home := t.TempDir()
	for _, sub := range []string{".config/iris", ".local/share/iris"} {
		if err := os.MkdirAll(filepath.Join(home, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	term := startIn(t, home,
		"IRIS_CORE_MODE=spec",
		"IRIS_UI_MAX_HEIGHT=5",
	)

	// mimic the 3-line assignment from user's screenshot (using echo subshell so no server needed)
	if err := term.Type("IRIS_SCREENSHOT_TOK=$(echo \\\r"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := term.Type("-n \\\r"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := term.Type(`'{"email":"alice"}' | cat)` + "\r"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(2 * time.Second); err != nil {
		t.Fatal(err)
	}

	if err := term.Type(`echo "TOKEN: $IRIS_SCREEN"`); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(time.Second); err != nil {
		t.Fatal(err)
	}
	if err := term.SendKeys("\x1b[D"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitForText("$IRIS_SCREENSHOT_TOK", 10*time.Second); err != nil {
		t.Fatalf("multiline session var never appeared: %v\n%s", err, screen(term))
	}
}
