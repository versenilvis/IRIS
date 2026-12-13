package integration

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/versenilvis/iris/internal/scoring"
)

func TestOverlappingCommandsFinishBeforeHistoryInsert(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	store, err := scoring.NewFrecencyStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	SetHistoryStore(store)
	defer SetHistoryStore(nil)
	old := sessionHistory
	sessionHistory = nil
	defer func() { sessionHistory = old }()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(t.Context(), "UPDATE history_events SET cmd=cmd"); err != nil {
		t.Fatal(err)
	}
	a := StartCommand("echo $PATH", func() scoring.Execution { return scoring.Execution{Session: "w", Pane: "a", CWD: "/a"} })
	b := StartCommand("echo $PATH", func() scoring.Execution { return scoring.Execution{Session: "w", Pane: "b", CWD: "/b"} })
	b.Finish(1, nil)
	a.Finish(0, nil)
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		var count int
		err = db.QueryRowContext(t.Context(), `SELECT count(*) FROM history_events WHERE cmd='echo $PATH' AND duration_ns>=0 AND session_id='w'
 AND ((pane_id='a' AND cwd='/a' AND exit_code=0) OR (pane_id='b' AND cwd='/b' AND exit_code=1))`).Scan(&count)
		if err != nil {
			t.Fatal(err)
		}
		if count == 2 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("matched %d events", count)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
