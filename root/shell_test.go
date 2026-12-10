package root

import (
	"os"
	"strconv"
	"testing"
)

func TestParseShellSwitch(t *testing.T) {
	pid := os.Getpid()
	name, pgid, ok := parseShellSwitch("bash:" + strconv.Itoa(pid))
	if !ok || name != "bash" || pgid <= 0 {
		t.Fatalf("expected valid bash switch with positive pgid, got name=%q pgid=%d ok=%v", name, pgid, ok)
	}

	name, pgid, ok = parseShellSwitch("zsh")
	if !ok || name != "zsh" || pgid != 0 {
		t.Fatalf("expected valid zsh switch without pid, got name=%q pgid=%d ok=%v", name, pgid, ok)
	}

	if _, _, ok := parseShellSwitch("powershell:123"); ok {
		t.Fatal("expected unsupported shell to be rejected")
	}
}

func TestIsInteractiveShellArgs(t *testing.T) {
	cases := []struct {
		args []string
		want bool
	}{
		{[]string{"fish"}, true},
		{[]string{"-zsh", "-i"}, true},
		{[]string{"bash", "--login"}, true},
		{[]string{"bash", "-c", "sleep 5"}, false},
		{[]string{"zsh", "script.sh"}, false},
	}
	for _, tc := range cases {
		if got := isInteractiveShellArgs(tc.args); got != tc.want {
			t.Errorf("isInteractiveShellArgs(%v) = %v, want %v", tc.args, got, tc.want)
		}
	}
}
