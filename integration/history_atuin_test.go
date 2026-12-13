package integration

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/versenilvis/iris/internal/config"
	"github.com/versenilvis/iris/internal/scoring"
)

func TestSearchHistory_AtuinSourceMapping(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HISTFILE", filepath.Join(dir, "history"))
	cfg := config.DefaultConfig()
	cfg.Core.Atuin = 2
	cfg.Core.AtuinDBPath = filepath.Join(dir, "atuin.db")
	original := config.Get()
	t.Cleanup(func() { config.Init(original) })
	config.Init(cfg)
	db, err := sql.Open("sqlite", cfg.Core.AtuinDBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.ExecContext(t.Context(), `CREATE TABLE history(command TEXT, timestamp INTEGER, deleted_at INTEGER);
		INSERT INTO history VALUES ('git push',1700000000000000000,NULL), ('ls -l',200000000000,NULL);`); err != nil {
		t.Fatal(err)
	}

	sessionHistoryMu.Lock()
	origSessionHistory := sessionHistory
	sessionHistory = []scoring.HistoryEntry{{Cmd: "npm run build", RanAtNS: 100e9}, {Cmd: "ls -l", RanAtNS: 300e9}}
	sessionHistoryMu.Unlock()

	mu.Lock()
	origHistoryCache := historyCache
	origAtuinCmds := atuinCmds
	historyCache = nil
	atuinCmds = nil
	mu.Unlock()

	t.Cleanup(func() {
		sessionHistoryMu.Lock()
		sessionHistory = origSessionHistory
		sessionHistoryMu.Unlock()

		mu.Lock()
		historyCache = origHistoryCache
		atuinCmds = origAtuinCmds
		mu.Unlock()
	})

	results, err := SearchHistory("", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(results) < 3 {
		t.Fatalf("expected at least 3 results, got %d", len(results))
	}

	sourceMap := make(map[string]string)
	for _, r := range results {
		sourceMap[r.Cmd] = r.Source
		if r.Cmd == "git push" && r.LastUsedUnix != 1700000000 {
			t.Errorf("unexpected Atuin timestamp %d", r.LastUsedUnix)
		}
		if r.Cmd == "ls -l" && r.LastUsedUnix != 300 {
			t.Errorf("lost newer session timestamp: %d", r.LastUsedUnix)
		}
	}

	if source := sourceMap["ls -l"]; source != "atuin" {
		t.Errorf("expected 'ls -l' to have source 'atuin', got %q", source)
	}
	if source := sourceMap["npm run build"]; source != "session" {
		t.Errorf("expected 'npm run build' to have source 'session', got %q", source)
	}
	if source := sourceMap["git push"]; source != "atuin" {
		t.Errorf("expected 'git push' to have source 'atuin', got %q", source)
	}
}
