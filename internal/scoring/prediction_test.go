package scoring

import (
	"syscall"
	"testing"
	"time"
)

func TestPredictionUsesOutcomeAndPane(t *testing.T) {
	f := newTestStore(t)
	ctx := t.Context()
	scope := Execution{Project: "repo", CWD: "repo", Pane: "b", Session: "now"}
	add := func(session, pane, cmd string, start, end int64, code int) {
		run := scope
		run.Session = session
		run.Pane = pane
		id, err := f.StartExecution(ctx, HistoryEntry{Cmd: cmd, RanAtNS: start}, run)
		if err != nil {
			t.Fatal(err)
		}
		if err = f.FinishExecution(ctx, id, time.Duration(end-start), code); err != nil {
			t.Fatal(err)
		}
	}
	var cache PredictionHistory
	expect := func(cmd string) {
		t.Helper()
		got, err := cache.Refresh(ctx, f, scope)
		if err != nil {
			t.Fatal(err)
		}
		if cmd == "" && len(got) == 0 {
			return
		}
		if len(got) != 1 || got[0].Cmd != cmd {
			t.Fatalf("want %q, got %+v", cmd, got)
		}
	}
	add("a", "a", "test", 1, 2, 0)
	add("a", "a", "commit", 3, 4, 0)
	add("b", "a", "test", 5, 6, 1)
	add("b", "a", "edit", 7, 8, 0)
	expect("test")
	add("now", "b", "test", 12, 13, 1)
	add("now", "a", "build", 10, 18, 0)
	expect("edit")
	scope.Pane = "a"
	expect("")
	add("now", "a", "test", 19, 20, 0)
	scope.Pane = "b"
	expect("commit")
	add("now", "b", "test", 21, 22, 130)
	expect("")
}

func TestRefreshPendingExecution(t *testing.T) {
	f := newTestStore(t)
	ctx := t.Context()
	run := Execution{Session: "other", Pane: "p", CWD: "dir"}
	id, err := f.StartExecution(ctx, HistoryEntry{Cmd: "just dev", RanAtNS: 10}, run)
	if err != nil {
		t.Fatal(err)
	}
	run.Session = "current"
	var cache PredictionHistory
	check := func(n int) {
		t.Helper()
		got, e := cache.Refresh(ctx, f, run)
		if e != nil || len(got) != n || n == 1 && got[0].Count != 1 {
			t.Fatalf("got %v, %v", got, e)
		}
	}
	check(0)
	if err = f.FinishExecution(ctx, id, time.Second, 0); err != nil {
		t.Fatal(err)
	}
	check(1)
	check(1)
}

func TestNavigationCountsUseStartDirectory(t *testing.T) {
	h := PredictionHistory{scope: Execution{CWD: "home"}, events: []commandEvent{
		{cwd: "home", cmd: "z am", start: 1, end: 2},
		{cwd: "home", cmd: "z am", start: 3, end: 4},
		{cwd: "home", cmd: "z am", start: 5, end: 6, code: 1},
		{cwd: "Ambxst", cmd: "z am", start: 7, end: 8, code: 130},
	}}
	if got := h.NavigationCounts()["z am"]; got != 2 {
		t.Fatalf("at home got %d", got)
	}
	h.scope.CWD = "Ambxst"
	if got := h.NavigationCounts()["z am"]; got != 0 {
		t.Fatalf("at destination got %d", got)
	}
}

func TestDirectoryArrivalIsNotSessionStartup(t *testing.T) {
	f := newTestStore(t)
	ctx := t.Context()
	var at int64
	add := func(session, cwd, cmd string, code int) {
		t.Helper()
		at += 10
		run := Execution{Session: session, Pane: "pane", CWD: cwd, Project: cwd}
		id, err := f.StartExecution(ctx, HistoryEntry{Cmd: cmd, RanAtNS: at}, run)
		if err != nil {
			t.Fatal(err)
		}
		if code >= 0 {
			if err = f.FinishExecution(ctx, id, time.Nanosecond, code); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, session := range []string{"a", "b", "c"} {
		add(session, "repo", "z ir", 0)
	}
	for session, code := range map[string]int{"d": -1, "e": 128 + int(syscall.SIGTSTP), "f": 130, "g": 0} {
		add(session, "home", "z am", 0)
		add(session, "repo", "pi", code)
	}
	var h PredictionHistory
	scope := Execution{Session: "now", Pane: "pane", CWD: "repo", Project: "repo"}
	check := func(cmd string, count int) {
		t.Helper()
		got, err := h.Refresh(ctx, f, scope)
		if err != nil || len(got) == 0 || got[0].Cmd != cmd || got[0].Count != count {
			t.Fatalf("want %q x%d, got %v, %v", cmd, count, got, err)
		}
	}
	check("z ir", 3)
	add("now", "home", "z am", 0)
	check("pi", 3)
	scope.Pane = "other"
	check("z ir", 3)
}
