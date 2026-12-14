package scoring

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"syscall"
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

func learn(events []commandEvent, scope Execution) []Candidate {
	flows := map[string]workflow{}
	counts := map[step]map[string]Candidate{}
	for _, e := range events {
		w := flows[e.session]
		if w.panes == nil || w.last.id != e.prior {
			w = workflow{panes: make(map[string]commandEvent)}
		}
		prev := w.previous(e.pane, e.start)
		if e.completed() && (e.prior == 0 || prev.completed() && prev.id != 0 && prev.end <= e.start) {
			key := step{prev.cmd, prev.code != 0}
			if counts[key] == nil {
				counts[key] = map[string]Candidate{}
			}
			c := counts[key][e.cmd]
			c.Cmd = e.cmd
			c.Count++
			c.Tier = max(c.Tier, tierOf(e.cwd, scope.Project, scope.CWD, scope.Project))
			counts[key][e.cmd] = c
		}
		w.last = e
		w.panes[e.pane] = e
		flows[e.session] = w
	}
	current := flows[scope.Session]
	prev := current.previous(scope.Pane, 1<<63-1)
	if current.last.id != 0 && (prev.id == 0 || !prev.completed()) {
		return nil
	}
	var out []Candidate
	for _, c := range counts[step{prev.cmd, prev.code != 0}] {
		if c.Cmd == prev.cmd && IsNavCommand(c.Cmd) {
			continue
		}
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b Candidate) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(b.Tier, a.Tier), strings.Compare(a.Cmd, b.Cmd))
	})
	return out
}

func directoryStarts(events []commandEvent, cwd string) []Candidate {
	counts := make(map[string]int)
	for _, e := range events {
		// Entering an interactive app is a useful choice even before it returns.
		if e.cwd == cwd && e.arrived && e.code != 128+int(syscall.SIGINT) {
			counts[e.cmd]++
		}
	}
	var out []Candidate
	for cmd, n := range counts {
		out = append(out, Candidate{Cmd: cmd, Count: n, Tier: 4})
	}
	slices.SortFunc(out, func(a, b Candidate) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), strings.Compare(a.Cmd, b.Cmd))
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
	scope  Execution
	events []commandEvent
	cursor int64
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
	err = f.db.QueryRowContext(ctx, `SELECT COALESCE((SELECT cwd<>? AND exit_code=0 FROM history_events
 WHERE session_id=? AND pane_id=? ORDER BY ran_at_ns DESC LIMIT 1),0)`, scope.CWD, scope.Session, scope.Pane).Scan(&arrived)
	if err != nil {
		return nil, err
	}
	if arrived {
		return directoryStarts(h.events, scope.CWD), nil
	}
	return learn(h.events, scope), nil
}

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
