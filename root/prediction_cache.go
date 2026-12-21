package root

import (
	"cmp"
	"context"
	"math"
	"os"
	"slices"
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
	continuing     bool
	feedback       map[string]float64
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
		snap.continuing = history.Continuing()
		snap.feedback = store.PredictionFeedback(wait, cwd)
		if len(snap.feedback) > 0 {
			for _, list := range [][]scoring.Candidate{steps, candidates} {
				slices.SortStableFunc(list, func(a, b scoring.Candidate) int {
					return cmp.Or(cmp.Compare(b.Tier, a.Tier), cmp.Compare(snap.weight(b), snap.weight(a)))
				})
			}
		}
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

func (s *predictionSnapshot) weight(c scoring.Candidate) float64 {
	w := c.Weight
	if w == 0 {
		w = float64(c.Count)
	}
	return w * math.Exp2(s.feedback[c.Cmd])
}

func (s *predictionSnapshot) promptChoice(list []scoring.Candidate) string {
	var best scoring.Candidate
	var top, second, total float64
	tier := 0
	for _, c := range list {
		if c.Tier == 0 || c.Tier < tier || !displayable(c.Cmd) {
			continue
		}
		if c.Tier > tier {
			tier = c.Tier
			top, second, total = 0, 0, 0
		}
		w := s.weight(c)
		if scoring.IsNavCommand(c.Cmd) && s.navigation[c.Cmd] < 2 {
			if c.Weight > 0 {
				total += w
			}
			continue
		}
		total += w
		if w > top {
			best, top, second = c, w, top
		} else if w > second {
			second = w
		}
	}
	if best.Count < 2 || s.feedback[best.Cmd] <= -1 {
		return ""
	}
	// A narrow lead in a noisy context isn't enough to interrupt an empty prompt.
	if top <= total/2 || top < second*1.25 {
		return ""
	}
	return best.Cmd
}

func displayable(cmd string) bool {
	return cmd != "" && len(cmd) <= 100 && !strings.ContainsAny(cmd, "\r\n\t") && cmd != "fg" && cmd != "bg" && !strings.HasPrefix(cmd, "fg ") && !strings.HasPrefix(cmd, "bg ")
}

func (s *predictionSnapshot) choose(query, shellName string) string {
	dialect, _ := ctxcheck.DialectFromShell(shellName)
	for _, local := range []bool{true, false} {
		for source, list := range [][]scoring.Candidate{s.steps, s.history} {
			choice := ""
			if query == "" {
				if source == 1 && (s.continuing || len(s.steps) > 1) {
					continue
				}
				choice = s.promptChoice(list)
				if choice == "" {
					continue
				}
			}
			for _, c := range list {
				if (c.Tier == 4) != local || choice != "" && choice != c.Cmd || !displayable(c.Cmd) || len(c.Cmd) <= len(query) || !strings.EqualFold(c.Cmd[:len(query)], query) {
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
	}
	return ""
}

type promptFeedback struct {
	shown               string
	accepted, dismissed bool
}

func (p *promptFeedback) observe(cmd string) {
	if cmd != "" && !p.accepted && !p.dismissed {
		p.shown = cmd
	}
}

func (p promptFeedback) record(cwd, executed string) {
	if p.shown == "" || !config.Get().Core.Prediction {
		return
	}
	delta := -0.5
	switch {
	case p.accepted && executed == p.shown:
		delta = 1
	case executed == p.shown:
		delta = 0.5
	case p.accepted:
		delta = 0.25
	case executed == "":
		delta = -1
	}
	store, err := scoring.GetFrecencyStore()
	if err != nil || store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = store.RecordPredictionFeedback(ctx, cwd, p.shown, delta)
}
