package scoring

import (
	"context"
	"strings"
	"time"
)

type HistoryEntry struct {
	Cmd     string
	RanAtNS int64
}

func (f *FrecencyStore) initHistory(ctx context.Context) error {
	// The trigger and its initial snapshot must become visible together.
	var ready bool
	if err := f.db.QueryRowContext(ctx, `SELECT EXISTS (
    SELECT 1 FROM sqlite_master WHERE type='trigger' AND name='history_track_insert'
)`).Scan(&ready); err != nil || ready {
		return err
	}
	tx, err := f.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS history_latest (
    cmd TEXT PRIMARY KEY,
    ran_at_ns INTEGER NOT NULL,
    event_id INTEGER NOT NULL
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS idx_history_latest_time ON history_latest(ran_at_ns, event_id);

CREATE TRIGGER IF NOT EXISTS history_track_insert AFTER INSERT ON history_events
BEGIN
    INSERT INTO history_latest(cmd, ran_at_ns, event_id) VALUES (NEW.cmd, NEW.ran_at_ns, NEW.id)
    ON CONFLICT(cmd) DO UPDATE SET
        ran_at_ns = MAX(ran_at_ns, excluded.ran_at_ns),
        event_id = MAX(event_id, excluded.event_id);
END;

INSERT OR IGNORE INTO history_latest(cmd, ran_at_ns, event_id)
SELECT cmd, MAX(ran_at_ns), MAX(id) FROM history_events GROUP BY cmd;

INSERT INTO history_events(cmd, ran_at_ns)
SELECT cmd, COALESCE(MAX(unixepoch(last_used)), 0) * 1000000000
FROM history_entries WHERE NOT EXISTS (SELECT 1 FROM history_events)
GROUP BY cmd ORDER BY MAX(id);
`)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (f *FrecencyStore) RecordHistory(ctx context.Context, cmd string) error {
	_, err := f.db.ExecContext(ctx, "INSERT INTO history_events(cmd, ran_at_ns) VALUES (?, ?)", cmd, time.Now().UnixNano())
	return err
}

func (f *FrecencyStore) ImportHistory(ctx context.Context, entries []HistoryEntry) error {
	return f.ImportShellHistory(ctx, entries, "", "", nil)
}

func (f *FrecencyStore) ImportShellHistory(ctx context.Context, entries []HistoryEntry, path, shell string, off *ShellOffset) error {
	if len(entries) == 0 && off == nil {
		return nil
	}
	// Import runs on the interactive search path. Retry on the next search
	// instead of waiting behind a writer in SQLite's busy handler.
	wait, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
	conn, err := f.db.Conn(wait)
	cancel()
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err = conn.ExecContext(ctx, "PRAGMA busy_timeout = 0"); err != nil {
		return err
	}
	defer func() { _, _ = conn.ExecContext(context.Background(), "PRAGMA busy_timeout = 5000") }()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Keep the last occurrence in the shell file without refreshing previously imported commands.
	last := make(map[string]int, len(entries))
	for i, e := range entries {
		last[e.Cmd] = i
	}
	// Batch the initial import while keeping the existence check inside the transaction.
	const batchSize = 256
	args := make([]any, 0, 2*batchSize)
	for i, e := range entries {
		if last[e.Cmd] != i {
			continue
		}
		args = append(args, e.Cmd, e.RanAtNS)
		if len(args) < cap(args) && i+1 < len(entries) {
			continue
		}
		values := strings.Repeat("(?,?),", len(args)/2)
		query := `WITH incoming(cmd, ts) AS (VALUES ` + strings.TrimSuffix(values, ",") + `)
INSERT INTO history_events(cmd, ran_at_ns)
SELECT cmd,ts FROM incoming AS i WHERE NOT EXISTS (SELECT 1 FROM history_latest h WHERE h.cmd=i.cmd)`
		if _, err = tx.ExecContext(ctx, query, args...); err != nil {
			return err
		}
		args = args[:0]
	}
	if off != nil {
		_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO shell_offsets(path,shell,file_id,size,modified,tail) VALUES (?,?,?,?,?,?)`, path, shell, off.FileID, off.Size, off.Modified, off.Digest)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (f *FrecencyStore) History(ctx context.Context) ([]HistoryEntry, error) {
	return f.RecentHistory(ctx, -1)
}

func (f *FrecencyStore) RecentHistory(ctx context.Context, limit int) ([]HistoryEntry, error) {
	rows, err := f.db.QueryContext(ctx, `SELECT cmd, ran_at_ns FROM history_latest ORDER BY ran_at_ns DESC, event_id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []HistoryEntry
	for rows.Next() {
		var e HistoryEntry
		if err = rows.Scan(&e.Cmd, &e.RanAtNS); err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

func (f *FrecencyStore) HistoryCursor(ctx context.Context) (int64, error) {
	var id int64
	err := f.db.QueryRowContext(ctx, "SELECT COALESCE(MAX(id),0) FROM history_events").Scan(&id)
	return id, err
}

func (f *FrecencyStore) HistoryChanges(ctx context.Context, after int64) ([]HistoryEntry, int64, error) {
	// Bound raw events before deduplication so a long run of the same command cannot starve the cursor.
	rows, err := f.db.QueryContext(ctx, `SELECT e.id, e.cmd, h.ran_at_ns
FROM history_events e JOIN history_latest h ON e.cmd=h.cmd
WHERE e.id > ? ORDER BY e.id LIMIT 101`, after)
	if err != nil {
		return nil, after, err
	}
	defer rows.Close()
	var entries []HistoryEntry
	last := after
	for rows.Next() {
		var e HistoryEntry
		if err = rows.Scan(&last, &e.Cmd, &e.RanAtNS); err != nil {
			return nil, after, err
		}
		entries = append(entries, e)
	}
	return entries, last, rows.Err()
}

type ShellOffset struct {
	FileID         string
	Size, Modified int64
	Digest         []byte
}

func (f *FrecencyStore) ShellOffset(ctx context.Context, path, shell string) ShellOffset {
	var off ShellOffset
	err := f.db.QueryRowContext(ctx, `SELECT file_id,size,modified,tail FROM shell_offsets WHERE path=? AND shell=?`, path, shell).Scan(&off.FileID, &off.Size, &off.Modified, &off.Digest)
	if err != nil {
		return ShellOffset{}
	}
	return off
}
