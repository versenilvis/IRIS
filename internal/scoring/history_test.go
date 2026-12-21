package scoring

import (
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

func TestIndependentHistory(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "history.db")
	open := func() *FrecencyStore {
		t.Helper()
		store, err := NewFrecencyStore(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.Close() })
		return store
	}
	old := open()
	if _, err := old.db.ExecContext(ctx, `DROP TABLE history_events;
INSERT INTO history_entries(cmd,cwd,last_used) VALUES
("git status","/a","2025-01-02 00:00:00"),
("git status","/b","2025-01-01 00:00:00"),
("git push","/a","2025-01-01 06:00:00")`); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	store := open()
	shell := []HistoryEntry{{"git push", 1750000000000000000}, {"echo b", 0}, {"echo a", 0}, {"echo b", 0}}
	for range 2 {
		if err := store.ImportHistory(ctx, shell); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want ...string) {
		t.Helper()
		got, err := store.History(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != len(want) {
			t.Fatalf("got %v, want %v", got, want)
		}
		for i, cmd := range want {
			if got[i].Cmd != cmd {
				t.Fatalf("got %v, want %v", got, want)
			}
		}
	}
	check("git status", "git push", "echo b", "echo a")
	other := open()
	for _, cmd := range []string{"git push", "git status", "git push"} {
		if err := other.RecordHistory(ctx, cmd); err != nil {
			t.Fatal(err)
		}
	}
	check("git push", "git status", "echo b", "echo a")
	var count int
	if err := store.db.QueryRowContext(ctx, "SELECT count(*) FROM history_events").Scan(&count); err != nil || count != 7 {
		t.Fatalf("expected four unique seeds and three executions, got %d: %v", count, err)
	}
}

func TestImportHistoryAcrossBatches(t *testing.T) {
	store, err := NewFrecencyStore(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	entries := []HistoryEntry{{Cmd: "0", RanAtNS: 1}}
	for i := range 513 {
		entries = append(entries, HistoryEntry{Cmd: strconv.Itoa(i + 1)})
	}
	entries = append(entries, HistoryEntry{Cmd: "0"})
	if err = store.ImportHistory(t.Context(), entries); err != nil {
		t.Fatal(err)
	}
	got, err := store.History(t.Context())
	if err != nil || len(got) != 514 || got[0] != (HistoryEntry{Cmd: "0"}) || got[1].Cmd != "513" {
		t.Fatalf("unexpected batch result: %d entries, first two %v, err %v", len(got), got[:min(2, len(got))], err)
	}
}

func TestHistoryBackfill(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	store, err := NewFrecencyStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	_, err = store.db.ExecContext(ctx, `DROP TRIGGER history_track_insert;
DROP TABLE history_latest;
INSERT INTO history_events(cmd, ran_at_ns) VALUES ('a', 10), ('b', 10), ('a', 5), ('c', 0);`)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = NewFrecencyStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	got, err := store.History(ctx)
	want := []HistoryEntry{{"a", 10}, {"b", 10}, {"c", 0}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("backfill got %v, want %v, err %v", got, want, err)
	}
}

func TestHistoryChangesBoundRepeatedCommands(t *testing.T) {
	store, err := NewFrecencyStore(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := t.Context()
	_, err = store.db.ExecContext(ctx, `WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<500)
	INSERT INTO history_events(cmd,ran_at_ns) SELECT 'same',i FROM n`)
	if err != nil {
		t.Fatal(err)
	}
	events, cursor, err := store.HistoryChanges(ctx, 0)
	if err != nil || len(events) != 101 || cursor != 101 {
		t.Fatalf("expected bounded batch, got %d events at %d (%v)", len(events), cursor, err)
	}
}

func TestConcurrentExecutionMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	db, err := openRawLegacyDB(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(t.Context(), `PRAGMA journal_mode=WAL;
 CREATE TABLE history_events(id INTEGER PRIMARY KEY,cmd TEXT NOT NULL,ran_at_ns INTEGER NOT NULL);
 INSERT INTO history_events VALUES(1,'echo old',1)`)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	done := make(chan error, 3)
	for range cap(done) {
		go func() {
			f, e := NewFrecencyStore(path)
			if e == nil {
				e = f.Close()
			}
			done <- e
		}()
	}
	for range cap(done) {
		if e := <-done; e != nil {
			t.Error(e)
		}
	}
	var count int
	if err = db.QueryRowContext(t.Context(), "SELECT count(*) FROM history_events WHERE session_id IS NULL AND exit_code IS NULL AND cmd='echo old'").Scan(&count); err != nil || count != 1 {
		t.Fatalf("legacy metadata: %d, %v", count, err)
	}
}
