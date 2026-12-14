package root

import (
	"context"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/versenilvis/iris/internal/config"
	"github.com/versenilvis/iris/internal/ctxcheck"
	"github.com/versenilvis/iris/internal/scoring"
	"github.com/versenilvis/iris/spec"
)

type predictionSnapshot struct {
	cwd            string
	steps, history []scoring.Candidate
	navigation     map[string]int
	version        uint64
}

type predictionCache struct {
	current atomic.Pointer[predictionSnapshot]
	refresh chan struct{}
	last    atomic.Int64
	version atomic.Uint64
}

func (p *predictionCache) request() {
	if !config.Get().Core.Prediction {
		return
	}
	select {
	case p.refresh <- struct{}{}:
	default:
	}
}

func (p *predictionCache) reset() {
	p.version.Add(1)
	p.current.Store(nil)
}

func (p *predictionCache) run(ctx context.Context, session predictionSession, redraw func()) {
	var history scoring.PredictionHistory
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.refresh:
		}
		if !config.Get().Core.Prediction {
			continue
		}
		version := p.version.Load()
		cwd := spec.GetCWD()
		scope := session.execution(cwd)
		store, err := scoring.GetFrecencyStore()
		if err != nil || store == nil {
			continue
		}
		wait, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		steps, err := history.Refresh(wait, store, scope)
		candidates := store.QueryHistoryCandidates(wait, "", cwd, scope.Project)
		snap := &predictionSnapshot{cwd: cwd, steps: steps, history: candidates, navigation: history.NavigationCounts(), version: version}
		cancel()
		if err != nil || cwd != spec.GetCWD() || !config.Get().Core.Prediction || version != p.version.Load() {
			continue
		}
		p.last.Store(time.Now().UnixNano())
		p.current.Store(snap)
		redraw()
	}
}

func (p *predictionCache) find(query, shellName string) string {
	if !config.Get().Core.Prediction {
		return ""
	}
	snapshot := p.current.Load()
	if snapshot == nil || snapshot.version != p.version.Load() || snapshot.cwd != spec.GetCWD() {
		return ""
	}
	return snapshot.choose(query, shellName)
}

func (s *predictionSnapshot) choose(query, shellName string) string {
	dialect, _ := ctxcheck.DialectFromShell(shellName)
	for _, list := range [][]scoring.Candidate{s.steps, s.history} {
		if query == "" {
			var best scoring.Candidate
			for _, c := range list {
				if c.Tier == 0 || scoring.IsNavCommand(c.Cmd) && s.navigation[c.Cmd] < 2 {
					continue
				}
				if best.Cmd == "" {
					best = c
					continue
				}
				if best.Count >= 2 && best.Count <= c.Count {
					return ""
				}
				break
			}
			if best.Count < 2 {
				continue
			}
			list = []scoring.Candidate{best}
		}
		for _, c := range list {
			if c.Cmd == "fg" || c.Cmd == "bg" || strings.HasPrefix(c.Cmd, "fg ") || strings.HasPrefix(c.Cmd, "bg ") {
				continue
			}
			if len(c.Cmd) > 100 || len(c.Cmd) <= len(query) || strings.ContainsAny(c.Cmd, "\r\n\t") || !strings.EqualFold(c.Cmd[:len(query)], query) {
				continue
			}
			verdict := ctxcheck.ValidateWithTimeout(c.Cmd, s.cwd, dialect, 15*time.Millisecond)
			if ctxcheck.Allow(c, verdict, func() int { return c.Scopes }) {
				if os.Getenv("IRIS_DEBUG_PREDICT") == "1" {
					logPredictionDebug("cwd=" + s.cwd + " chosen=" + c.Cmd)
				}
				return c.Cmd
			}
		}
	}
	return ""
}
