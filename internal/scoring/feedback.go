package scoring

import (
	"context"
	"math"
	"time"
)

func (f *FrecencyStore) RecordPredictionFeedback(ctx context.Context, cwd, cmd string, delta float64) error {
	_, err := f.db.ExecContext(ctx, `INSERT INTO prediction_feedback(cwd,cmd,score,updated) VALUES(?,?,?,unixepoch())
 ON CONFLICT(cwd,cmd) DO UPDATE SET
 score=max(-3,min(3,excluded.score+CASE WHEN updated>unixepoch()-604800 THEN score*0.8 ELSE 0 END)),
 updated=excluded.updated`, cwd, cmd, delta)
	return err
}

func (f *FrecencyStore) PredictionFeedback(ctx context.Context, cwd string) map[string]float64 {
	rows, err := f.db.QueryContext(ctx, `SELECT cmd,score,unixepoch()-updated FROM prediction_feedback WHERE cwd=? AND updated>unixepoch()-604800`, cwd)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var scores map[string]float64
	for rows.Next() {
		var cmd string
		var score, age float64
		if rows.Scan(&cmd, &score, &age) != nil {
			return nil
		}
		if scores == nil {
			scores = make(map[string]float64)
		}
		scores[cmd] = score * math.Exp2(-age/(7*24*time.Hour).Seconds())
	}
	if rows.Err() != nil {
		return nil
	}
	return scores
}
