package tui

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Gaurav-Gosain/tuitest"
)

func TestAutostartDoesNotSwallowCommand(t *testing.T) {
	for _, tc := range []struct {
		shell string
		flag  string
	}{
		{"bash", "--norc"},
		{"zsh", "-f"},
	} {
		t.Run(tc.shell, func(t *testing.T) {
			shell, err := exec.LookPath(tc.shell)
			if err != nil {
				t.Skipf("%s not installed", tc.shell)
			}
			home := t.TempDir()
			env := []string{"HOME=" + home, "ZDOTDIR=" + home, "IRIS_UPDATER_CHECK_ON_STARTUP=false"}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary(t), "init", tc.shell)
			cmd.Env = append(cmd.Environ(), env...)
			initScript, err := cmd.Output()
			if err != nil {
				t.Fatalf("iris init %s: %v", tc.shell, err)
			}

			script := string(initScript) + "\nprintf \"%s\\n\" RAN_SHELL_COMMAND"
			term := tuitest.StartT(t, []string{shell, tc.flag, "-i", "-c", script},
				tuitest.WithEnv(env...), tuitest.WithDir(home))
			if err := term.WaitFor(func(s tuitest.Screen) bool {
				code, exited := s.ExitCode()
				return exited && code == 0 && strings.Contains(s.Text(), "RAN_SHELL_COMMAND")
			}, 5*time.Second); err != nil {
				t.Fatalf("shell did not run the command and exit normally: %v", err)
			}
		})
	}
}
