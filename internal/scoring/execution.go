package scoring

import (
	"context"
	"time"
)

type Execution struct {
	Session, Pane, CWD, Project string
}

func (f *FrecencyStore) initExecutions(ctx context.Context) error {
	for _, col := range []struct{ name, kind string }{
		{"session_id", "TEXT"}, {"pane_id", "TEXT"}, {"cwd", "TEXT"}, {"project_id", "TEXT"}, {"duration_ns", "INTEGER"}, {"exit_code", "INTEGER"},
	} {
		if _, err := f.addColumnIfNotExists(ctx, "history_events", col.name, col.kind); err != nil {
			return err
		}
	}
	_, err := f.db.ExecContext(ctx, `
 CREATE TABLE IF NOT EXISTS prediction_feedback (cwd TEXT,cmd TEXT,score REAL,updated INTEGER,PRIMARY KEY(cwd,cmd)) WITHOUT ROWID;
 CREATE INDEX IF NOT EXISTS event_session ON history_events(session_id, ran_at_ns) WHERE session_id IS NOT NULL;
 CREATE INDEX IF NOT EXISTS event_project ON history_events(project_id,id) WHERE project_id IS NOT NULL;
 CREATE INDEX IF NOT EXISTS event_dir ON history_events(cwd,id) WHERE cwd IS NOT NULL;`)
	return err
}

func (f *FrecencyStore) StartExecution(ctx context.Context, entry HistoryEntry, run Execution) (int64, error) {
	res, err := f.db.ExecContext(ctx, `INSERT INTO history_events(cmd, ran_at_ns, session_id, pane_id, cwd, project_id)
 VALUES(?,?,?,?,?,?)`, entry.Cmd, entry.RanAtNS, run.Session, run.Pane, run.CWD, run.Project)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (f *FrecencyStore) FinishExecution(ctx context.Context, id int64, elapsed time.Duration, code int) error {
	_, err := f.db.ExecContext(ctx, `UPDATE history_events SET duration_ns=?,exit_code=? WHERE id=? AND duration_ns IS NULL`, elapsed.Nanoseconds(), code, id)
	return err
}
