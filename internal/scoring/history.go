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

func (f *FrecencyStore) RecordHistory(ctx context.Context, cmd string) error {
	_, err := f.db.ExecContext(ctx, "INSERT INTO history_events(cmd, ran_at_ns) VALUES (?, ?)", cmd, time.Now().UnixNano())
	return err
}

func (f *FrecencyStore) ImportHistory(ctx context.Context, entries []HistoryEntry) error {
	if len(entries) == 0 {
		return nil
	}
	tx, err := f.db.BeginTx(ctx, nil)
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
SELECT cmd,ts FROM incoming AS i WHERE NOT EXISTS (SELECT 1 FROM history_events h WHERE h.cmd=i.cmd)`
		if _, err = tx.ExecContext(ctx, query, args...); err != nil {
			return err
		}
		args = args[:0]
	}
	return tx.Commit()
}

func (f *FrecencyStore) History(ctx context.Context) ([]HistoryEntry, error) {
	rows, err := f.db.QueryContext(ctx, `SELECT cmd, MAX(ran_at_ns) AS latest
FROM history_events GROUP BY cmd ORDER BY latest DESC, MAX(id) DESC`)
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

func (f *FrecencyStore) HistoryVersion(ctx context.Context) (int64, error) {
	var version int64
	err := f.db.QueryRowContext(ctx, "PRAGMA data_version").Scan(&version)
	return version, err
}
