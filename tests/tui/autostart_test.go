package tui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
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

func TestAutostartSkippedInHerdrPane(t *testing.T) {
	for _, shell := range []string{"bash", "zsh"} {
		shellPath, err := exec.LookPath(shell)
		if err != nil {
			t.Skipf("%s not installed", shell)
		}
		for _, herdr := range []bool{false, true} {
			name, want := shell+"/plain", "FAKE_IRIS_EXEC"
			if herdr {
				name, want = shell+"/herdr", "AUTOSTART_SKIPPED"
			}
			t.Run(name, func(t *testing.T) {
				home := t.TempDir()
				fake := t.TempDir()
				if err := os.WriteFile(filepath.Join(fake, "iris"),
					[]byte("#!/bin/sh\nprintf '%s\\n' FAKE_IRIS_EXEC\n"), 0o755); err != nil {
					t.Fatal(err)
				}

				env := []string{"HOME=" + home, "ZDOTDIR=" + home, "IRIS_UPDATER_CHECK_ON_STARTUP=false"}
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, binary(t), "init", shell)
				cmd.Env = append(cmd.Environ(), env...)
				initScript, err := cmd.Output()
				if err != nil {
					t.Fatalf("iris init %s: %v", shell, err)
				}

				// no -c: it sets BASH/ZSH_EXECUTION_STRING, so the autostart
				// would skip for the wrong reason
				rc := "unset IRIS_PID IRIS_FD IRIS_TTY IRIS_IS_CHILD IRIS_RESCUE\n" + string(initScript) +
					"\nprintf '%s\\n' AUTOSTART_SKIPPED\nexit 0\n"
				rcPath := filepath.Join(home, "."+shell+"rc")
				if err := os.WriteFile(rcPath, []byte(rc), 0o644); err != nil {
					t.Fatal(err)
				}

				var argv []string
				if shell == "bash" {
					argv = []string{shellPath, "--noprofile", "--rcfile", rcPath, "-i"}
				} else {
					isolateZshConfig(t, home)
					argv = []string{shellPath, "-i"}
				}

				env = append(env, "PATH="+fake+":"+os.Getenv("PATH"), "TERM=xterm-256color")
				if herdr {
					env = append(env, "HERDR_ENV=1")
				} else {
					env = append(env, "HERDR_ENV=")
				}

				term := tuitest.StartT(t, argv, tuitest.WithEnv(env...), tuitest.WithDir(home))
				if err := term.WaitFor(func(s tuitest.Screen) bool {
					code, exited := s.ExitCode()
					return exited && code == 0 && strings.Contains(s.Text(), want)
				}, 5*time.Second); err != nil {
					t.Fatalf("%s: want %q: %v\n%s", shell, want, err, term.Snapshot())
				}
				if herdr && strings.Contains(term.Snapshot(), "FAKE_IRIS_EXEC") {
					t.Fatalf("iris ran inside a herdr pane\n%s", term.Snapshot())
				}
			})
		}
	}
}
