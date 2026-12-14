package root

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPredictionWindowIdentity(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux unavailable")
	}
	socket := filepath.Join(t.TempDir(), "tmux")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	run := func(args ...string) string {
		out, err := exec.CommandContext(ctx, "tmux", append([]string{"-S", socket, "-f", "/dev/null"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	t.Setenv("TMUX", "")
	t.Setenv("SHELL", "/bin/sh")
	a := run("new-session", "-d", "-P", "-F", "#{pane_id}", "sleep 20")
	defer exec.CommandContext(ctx, "tmux", "-S", socket, "kill-server").Run()
	b := run("split-window", "-d", "-P", "-F", "#{pane_id}", "sleep 20")
	c := run("new-window", "-d", "-P", "-F", "#{pane_id}", "sleep 20")
	t.Setenv("TMUX", socket+",1,0")
	lookup := func(pane string) string {
		t.Setenv("TMUX_PANE", pane)
		return newPredictionSession().execution("/tmp").Session
	}
	first, second := lookup(a), lookup(c)
	if first == second || first != lookup(b) || !strings.HasPrefix(first, "tmux:") {
		t.Fatalf("window keys %q %q", first, second)
	}
	run("join-pane", "-d", "-s", b, "-t", c)
	if lookup(b) != second {
		t.Fatal("moved pane kept the old window")
	}
}
