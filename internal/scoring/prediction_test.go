package scoring

import (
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
	expect := func(cmd string) {
		t.Helper()
		got := f.PredictionSteps(ctx, scope)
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
