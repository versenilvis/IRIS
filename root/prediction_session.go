package root

import (
	"context"
	"crypto/rand"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/versenilvis/iris/internal/scoring"
	"github.com/versenilvis/iris/internal/workspace"
)

type predictionSession struct {
	shell, pane string
}

func newPredictionSession() predictionSession {
	s := predictionSession{shell: rand.Text()}
	if os.Getenv("TMUX") != "" {
		s.pane = os.Getenv("TMUX_PANE")
	}
	return s
}

func (s predictionSession) execution(cwd string) scoring.Execution {
	e := scoring.Execution{Session: s.shell, Pane: s.shell, CWD: cwd, Project: workspace.DetectProjectIDCached(cwd)}
	if s.pane == "" {
		return e
	}
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Millisecond)
	defer cancel()
	// Window numbers can be reused and a pane can move between windows.
	out, err := exec.CommandContext(ctx, "tmux", "display-message", "-p", "-t", s.pane, "#{pid}:#{start_time}:#{window_id}:#{pane_id}").Output()
	if err != nil {
		return e
	}
	parts := strings.Split(strings.TrimSpace(string(out)), ":")
	if len(parts) == 4 && parts[0] != "" && parts[1] != "" && strings.HasPrefix(parts[2], "@") && parts[3] == s.pane {
		e.Session = "tmux:" + strings.Join(parts[:3], ":")
		e.Pane = s.pane
	}
	return e
}
