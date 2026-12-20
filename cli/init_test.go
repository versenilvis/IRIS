package cli

import (
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/versenilvis/iris/internal/config"
)

func captureInitScript(t *testing.T, shell string) string {
	t.Helper()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	original := os.Stdout
	os.Stdout = w
	InitCmd.Run(InitCmd, []string{shell})
	_ = w.Close()
	os.Stdout = original

	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestInitAutostartRequiresInteractiveShell(t *testing.T) {
	guards := map[string]string{
		"zsh":  "[[ -o interactive ]]",
		"bash": "[[ $- == *i* ]]",
		"fish": "status is-interactive",
	}

	for shell, guard := range guards {
		t.Run(shell, func(t *testing.T) {
			script := captureInitScript(t, shell)

			head, _, found := strings.Cut(script, "exec iris")
			if !found {
				t.Fatalf("%s init script has no autostart", shell)
			}

			cond := strings.LastIndex(head, "\nif ")
			if cond < 0 {
				t.Fatalf("%s autostart is not inside an if", shell)
			}

			if !strings.Contains(head[cond:], guard) {
				t.Fatalf("%s autostart is not guarded by %q:\n%s", shell, guard, head[cond:])
			}
		})
	}
}

func TestFishAutosuggestionsFollowGhostTextMode(t *testing.T) {
	const marker = "set -g fish_autosuggestion_enabled 0"

	cases := []struct {
		mode config.GhostTextMode
		want bool
	}{
		{config.GhostTextOff, false},
		{config.GhostTextOn, true},
		{config.GhostTextIndividual, true},
	}

	for _, tc := range cases {
		cfg := config.DefaultConfig()
		cfg.UI.GhostText = tc.mode
		config.Init(cfg)

		script := captureInitScript(t, "fish")
		if got := strings.Contains(script, marker); got != tc.want {
			t.Errorf("ghost-text=%d: fish autosuggestions disabled=%v, want %v", tc.mode, got, tc.want)
		}
	}
}

func TestInitAutostartSkipsExecutionString(t *testing.T) {
	guards := map[string]string{
		"zsh":  `[ -z "$ZSH_EXECUTION_STRING" ]`,
		"bash": `[ -z "$BASH_EXECUTION_STRING" ]`,
		"fish": "test -t 0",
	}

	for shell, guard := range guards {
		t.Run(shell, func(t *testing.T) {
			script := captureInitScript(t, shell)

			head, _, found := strings.Cut(script, "exec iris")
			if !found {
				t.Fatalf("%s init script has no autostart", shell)
			}

			cond := strings.LastIndex(head, "\nif ")
			if cond < 0 {
				t.Fatalf("%s autostart is not inside an if", shell)
			}

			if !strings.Contains(head[cond:], guard) {
				t.Fatalf("%s autostart is not guarded by %q:\n%s", shell, guard, head[cond:])
			}
		})
	}
}

func TestInitAutostartSkipsHerdr(t *testing.T) {
	guards := map[string]string{
		"zsh":  `[ "${HERDR_ENV:-}" != "1" ]`,
		"bash": `[ "${HERDR_ENV:-}" != "1" ]`,
		"fish": `test "$HERDR_ENV" != "1"`,
	}

	for shell, guard := range guards {
		t.Run(shell, func(t *testing.T) {
			script := captureInitScript(t, shell)

			head, _, found := strings.Cut(script, "exec iris")
			if !found {
				t.Fatalf("%s init script has no autostart", shell)
			}

			cond := strings.LastIndex(head, "\nif ")
			if cond < 0 {
				t.Fatalf("%s autostart is not inside an if", shell)
			}

			if !strings.Contains(head[cond:], guard) {
				t.Fatalf("%s autostart is not guarded by %q:\n%s", shell, guard, head[cond:])
			}
		})
	}
}

func TestMigrateFishEvalCmd(t *testing.T) {
	legacy := "# Iris Autocomplete\niris init fish | source\n\nset -gx EDITOR nvim\n"

	got, ok := migrateFishEvalCmd(legacy)
	if !ok {
		t.Fatal("legacy fish integration line was not migrated")
	}
	want := "# Iris Autocomplete\neval (iris init fish | string collect)\n\nset -gx EDITOR nvim\n"
	if got != want {
		t.Fatalf("migrated config = %q, want %q", got, want)
	}

	if _, ok := migrateFishEvalCmd(want); ok {
		t.Fatal("current fish integration line should not be migrated again")
	}
}

func TestInheritedIrisFD(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = reader.Close()
		_ = writer.Close()
	})
	shells := []struct{ name, args, body string }{
		{"bash", "--noprofile --norc -c", "export IRIS_PID=99999 IRIS_FD=13 IRIS_IS_CHILD=1 IRIS_TTY=$(tty 2>/dev/null); eval \"$IRIS_INIT\"; if declare -F _iris_precmd >/dev/null; then echo HOOK; fi; if [ -n \"${IRIS_IS_CHILD-}\" ]; then echo CHILD; fi; ${PROMPT_COMMAND-}"},
		{"zsh", "-f -c", "export IRIS_PID=99999 IRIS_FD=13 IRIS_IS_CHILD=1 IRIS_TTY=${TTY:-$(tty 2>/dev/null)}; eval \"$IRIS_INIT\"; if whence -w _iris_precmd >/dev/null 2>&1; then echo HOOK; fi; if [ -n \"${IRIS_IS_CHILD-}\" ]; then echo CHILD; fi"},
		{"fish", "--no-config -c", "set -gx IRIS_PID 99999; set -gx IRIS_FD 13; set -gx IRIS_IS_CHILD 1; set -gx IRIS_TTY (tty 2>/dev/null); eval \"$IRIS_INIT\"; if functions -q _iris_fish_precmd; echo HOOK; end; if set -q IRIS_IS_CHILD; echo CHILD; end; emit fish_prompt"},
	}
	for _, sh := range shells {
		bin, lookErr := exec.LookPath(sh.name)
		if lookErr != nil {
			t.Run(sh.name, func(t *testing.T) { t.Skip(sh.name + " not installed") })
			continue
		}
		init := captureInitScript(t, sh.name)
		for _, open := range []bool{true, false} {
			label := "stale"
			if open {
				label = "open"
			}
			t.Run(sh.name+"/"+label, func(t *testing.T) {
				cmd := exec.CommandContext(t.Context(), bin, append(strings.Fields(sh.args), sh.body)...)
				cmd.Env = append(os.Environ(), "IRIS_INIT="+init)
				if open {
					cmd.ExtraFiles = make([]*os.File, 11)
					cmd.ExtraFiles[10] = writer // fd 13, same slot as root/wrapper.go
				}
				out, runErr := cmd.CombinedOutput()
				text := string(out)
				hook, child := strings.Contains(text, "HOOK"), strings.Contains(text, "CHILD")
				bad := strings.Contains(text, "Bad file descriptor")
				if bad || runErr != nil || hook != open || child != open {
					t.Fatalf("err=%v\n%s", runErr, text)
				}
			})
		}
	}
}
