package scoring

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strings"
	"syscall"
	"time"
)

type commandEvent struct {
	id, prior, start, end   int64
	session, pane, cmd, cwd string
	code                    int
	arrived                 bool
}

func (e commandEvent) completed() bool {
	if e.end < e.start || e.code < 0 {
		return false
	}
	switch syscall.Signal(e.code - 128) {
	case syscall.SIGINT, syscall.SIGTSTP, syscall.SIGSTOP:
		return false
	}
	return true
}

type workflow struct {
	last  commandEvent
	panes map[string]commandEvent
}

func (w workflow) previous(pane string, at int64) commandEvent {
	last := w.last
	own := w.panes[pane]
	if last.pane != pane && (last.end > at || last.end == 0 || own.end > last.start) {
		return own
	}
	return last
}

type step struct {
	cmd    string
	failed bool
}

type chain [3]step

func firstWord(s string) string {
	word, _, _ := strings.Cut(strings.TrimSpace(s), " ")
	return word
}

// Prefer literal matches. Only generalize arguments of recognized subcommands.
func (c chain) match(other chain, shapes map[string]string) int {
	shape := func(cmd string) string {
		if s, ok := shapes[cmd]; ok {
			return s
		}
		s := ExtractSkeleton(cmd)
		if !strings.Contains(s, " ") {
			s = ""
		}
		shapes[cmd] = s
		return s
	}
	depth := 0
	for i, a := range c {
		b := other[i]
		if a.cmd == "" || b.cmd == "" || a.failed != b.failed {
			break
		}
		if a.cmd != b.cmd {
			if firstWord(a.cmd) != firstWord(b.cmd) || shape(a.cmd) == "" || shape(a.cmd) != shape(b.cmd) {
				break
			}
		}
		depth++
	}
	return depth
}

func learn(events []commandEvent, scope Execution, arrived bool) []Candidate {
	if len(events) == 0 {
		return nil
	}
	flows := map[string]workflow{}
	before := make([]chain, len(events))
	after := make(map[int64]chain, len(events))
	for i, e := range events {
		w := flows[e.session]
		if w.panes == nil || w.last.id != e.prior {
			w = workflow{panes: make(map[string]commandEvent)}
		}
		prev := w.previous(e.pane, e.start)
		if prev.end <= e.start {
			before[i] = after[prev.id]
		}
		if e.completed() {
			after[e.id] = chain{{e.cmd, e.code != 0}, before[i][0], before[i][1]}
		}
		w.last = e
		w.panes[e.pane] = e
		flows[e.session] = w
	}
	current := flows[scope.Session]
	prev := current.previous(scope.Pane, 1<<63-1)
	if !arrived && current.last.id != 0 && (prev.id == 0 || !prev.completed()) {
		return nil
	}
	contextChain := after[prev.id]
	shapes := map[string]string{}
	var groups [4][]int
	local := false
	for i, e := range events {
		depth := 0
		switch {
		case arrived:
			// Entering an interactive app counts before it returns.
			if !e.arrived || e.cwd != scope.CWD || e.code == 128+int(syscall.SIGINT) {
				continue
			}
		case !e.completed():
			continue
		case prev.id == 0:
			if e.prior != 0 {
				continue
			}
		default:
			depth = contextChain.match(before[i], shapes)
			if depth == 0 || e.cmd == prev.cmd && IsNavCommand(e.cmd) {
				continue
			}
		}
		if !local && e.cwd == scope.CWD {
			local = true
			groups = [4][]int{}
		}
		if local && e.cwd != scope.CWD {
			continue
		}
		groups[depth] = append(groups[depth], i)
	}
	// Back off to shorter suffixes when the longer sequence was only seen once.
	depth := 3
	for support := len(groups[depth]); depth > 1 && support < 2; support += len(groups[depth]) {
		depth--
	}
	if arrived || prev.id == 0 {
		depth = 0
	}
	counts := map[string]Candidate{}
	newest := events[len(events)-1].start
	tiers := map[string]int{scope.CWD: 4}
	indices := groups[depth]
	for _, group := range groups[depth+1:] {
		indices = append(indices, group...)
	}
	slices.Sort(indices)
	for pos, idx := range indices {
		e := events[idx]
		tier, ok := tiers[e.cwd]
		if !ok {
			tier = tierOf(e.cwd, scope.Project, scope.CWD, scope.Project)
			tiers[e.cwd] = tier
		}
		c := counts[e.cmd]
		c.Cmd = e.cmd
		c.Tier = max(c.Tier, tier)
		c.Count++
		c.Weight += math.Exp2(-float64(newest-e.start)/float64(7*24*time.Hour) - float64(len(indices)-1-pos)/8)
		counts[e.cmd] = c
	}
	out := make([]Candidate, 0, len(counts))
	for _, c := range counts {
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b Candidate) int {
		return cmp.Or(cmp.Compare(b.Weight, a.Weight), strings.Compare(a.Cmd, b.Cmd))
	})
	return out
}

const eventLimit = 1024

func (f *FrecencyStore) predictionEvents(ctx context.Context, scope Execution, after int64) ([]commandEvent, error) {
	filter, arg := "cwd=?", scope.CWD
	if scope.Project != "" {
		filter, arg = "project_id=?", scope.Project
	}
	rows, err := f.db.QueryContext(ctx, `SELECT id,session_id,pane_id,cmd,cwd,ran_at_ns,
 COALESCE(ran_at_ns+duration_ns,0),COALESCE(exit_code,-1),
 COALESCE((SELECT p.id FROM history_events p WHERE p.session_id=e.session_id AND p.ran_at_ns<e.ran_at_ns ORDER BY p.ran_at_ns DESC LIMIT 1),0),
 COALESCE((SELECT p.cwd<>e.cwd AND p.exit_code=0 FROM history_events p
 WHERE p.session_id=e.session_id AND p.pane_id=e.pane_id AND p.ran_at_ns<e.ran_at_ns
 ORDER BY p.ran_at_ns DESC LIMIT 1),0)
 FROM history_events e WHERE `+filter+` AND session_id IS NOT NULL AND id>? ORDER BY id DESC LIMIT ?`, arg, after, eventLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []commandEvent
	for rows.Next() {
		var e commandEvent
		if err = rows.Scan(&e.id, &e.session, &e.pane, &e.cmd, &e.cwd, &e.start, &e.end, &e.code, &e.prior, &e.arrived); err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, rows.Err()
}

// One worker owns this window of events. Re-read unfinished rows because STOP
// updates the original event without allocating a new ID.
type PredictionHistory struct {
	scope      Execution
	events     []commandEvent
	cursor     int64
	continuing bool
}

func (h *PredictionHistory) Refresh(ctx context.Context, f *FrecencyStore, scope Execution) ([]Candidate, error) {
	if h.scope != scope {
		*h = PredictionHistory{scope: scope}
	}
	fresh, err := f.predictionEvents(ctx, scope, h.cursor)
	if err != nil {
		return nil, err
	}
	// A delayed INSERT can change the predecessor of a previously cached event.
	if len(fresh) > 0 && len(h.events) > 0 && h.cursor > 0 {
		newest := h.events[len(h.events)-1]
		for _, e := range fresh {
			if e.id > newest.id && e.start < newest.start {
				*h = PredictionHistory{}
				return h.Refresh(ctx, f, scope)
			}
		}
	}
	if len(fresh) > 0 {
		h.events = slices.DeleteFunc(h.events, func(e commandEvent) bool { return e.id > h.cursor })
		h.events = append(h.events, fresh...)
		slices.SortFunc(h.events, func(a, b commandEvent) int { return cmp.Compare(a.id, b.id) })
		if len(h.events) > eventLimit {
			h.events = slices.Clone(h.events[len(h.events)-eventLimit:])
		}
		h.cursor = h.events[len(h.events)-1].id
		for _, e := range h.events {
			if e.end == 0 {
				h.cursor = e.id - 1
				break
			}
		}
		slices.SortFunc(h.events, func(a, b commandEvent) int { return cmp.Compare(a.start, b.start) })
	}
	// The jump itself belongs to the source project and may be absent from this snapshot.
	var arrived bool
	err = f.db.QueryRowContext(ctx, `SELECT COUNT(*)>0,COALESCE(MAX(cwd<>? AND exit_code=0),0)
 FROM (SELECT cwd,exit_code FROM history_events WHERE session_id=? AND pane_id=? ORDER BY ran_at_ns DESC LIMIT 1)`, scope.CWD, scope.Session, scope.Pane).Scan(&h.continuing, &arrived)
	if err != nil {
		return nil, err
	}
	return learn(h.events, scope, arrived), nil
}

func (h *PredictionHistory) Continuing() bool { return h.continuing }

func (h *PredictionHistory) NavigationCounts() map[string]int {
	// Older frequency records can associate a jump with its destination.
	counts := make(map[string]int)
	for _, e := range h.events {
		if e.cwd == h.scope.CWD && e.completed() && e.code == 0 && IsNavCommand(e.cmd) {
			counts[e.cmd]++
		}
	}
	return counts
}
