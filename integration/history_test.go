package integration

import (
	"bufio"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRecordSessionCommand_MergeAndDeduplicate(t *testing.T) {
	sessionHistoryMu.Lock()
	origSessionHistory := sessionHistory
	sessionHistory = nil
	sessionHistoryMu.Unlock()

	mu.Lock()
	origHistoryCache := historyCache
	historyCache = nil
	mu.Unlock()

	t.Cleanup(func() {
		sessionHistoryMu.Lock()
		sessionHistory = origSessionHistory
		sessionHistoryMu.Unlock()

		mu.Lock()
		historyCache = origHistoryCache
		mu.Unlock()
	})

	RecordSessionCommand("git status")
	RecordSessionCommand("npm run dev")
	RecordSessionCommand("npm run dev\r\n \t\n")
	RecordSessionCommand("git push origin fix/scoring")

	results, err := SearchHistory("", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(results) < 3 {
		t.Fatalf("expected at least 3 session commands in search results, got %d", len(results))
	}

	// newest session command must be results[0]
	if results[0].Cmd != "git push origin fix/scoring" {
		t.Errorf("expected results[0] to be 'git push origin fix/scoring', got %q", results[0].Cmd)
	}
	if results[1].Cmd != "npm run dev" {
		t.Errorf("expected results[1] to be 'npm run dev', got %q", results[1].Cmd)
	}
	if results[2].Cmd != "git status" {
		t.Errorf("expected results[2] to be 'git status', got %q", results[2].Cmd)
	}
}

func TestSearchHistory_PrefixRankedAboveSubstringAndAlias(t *testing.T) {
	sessionHistoryMu.Lock()
	origSessionHistory := sessionHistory
	sessionHistory = nil
	sessionHistoryMu.Unlock()

	mu.Lock()
	origHistoryCache := historyCache
	historyCache = nil
	mu.Unlock()

	t.Cleanup(func() {
		sessionHistoryMu.Lock()
		sessionHistory = origSessionHistory
		sessionHistoryMu.Unlock()

		mu.Lock()
		historyCache = origHistoryCache
		mu.Unlock()
	})

	RecordSessionCommand("git branch -M main")
	RecordSessionCommand("go mod init github.com/versenilvis/payments")
	RecordSessionCommand("go get -u github.com/gin-gonic/gin@latest")
	RecordSessionCommand("go get github.com/jackc/pgx/v5")
	RecordSessionCommand("z git")
	RecordSessionCommand("go get github.com/joho/godotenv")

	aliases := map[string]string{
		"g": "git",
	}

	results, err := SearchHistory("git", aliases)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(results) == 0 {
		t.Fatalf("expected results, got 0")
	}

	idxGitBranch, idxZGit, idxGoGet := -1, -1, -1
	for idx, r := range results {
		if r.Cmd == "git branch -M main" && idxGitBranch == -1 {
			idxGitBranch = idx
		}
		if r.Cmd == "z git" && idxZGit == -1 {
			idxZGit = idx
		}
		if strings.HasPrefix(r.Cmd, "go get github.com") && idxGoGet == -1 {
			idxGoGet = idx
		}
	}

	if idxGitBranch == -1 {
		t.Fatalf("expected 'git branch -M main' in results")
	}
	if idxZGit == -1 {
		t.Fatalf("expected 'z git' in results")
	}
	if idxGoGet == -1 {
		t.Fatalf("expected 'go get github.com...' in results")
	}

	if idxGitBranch >= idxZGit {
		t.Errorf("expected 'git branch -M main' (index %d) before 'z git' (index %d)", idxGitBranch, idxZGit)
	}
	if idxZGit >= idxGoGet {
		t.Errorf("expected 'z git' (index %d) before 'go get github.com' (index %d)", idxZGit, idxGoGet)
	}
}

func TestSearchHistory_FuzzyMatchPreserved(t *testing.T) {
	t.Setenv("HISTFILE", filepath.Join(t.TempDir(), "history"))

	sessionHistoryMu.Lock()
	origSessionHistory := sessionHistory
	sessionHistory = nil
	sessionHistoryMu.Unlock()

	mu.Lock()
	origHistoryCache := historyCache
	historyCache = nil
	mu.Unlock()

	t.Cleanup(func() {
		sessionHistoryMu.Lock()
		sessionHistory = origSessionHistory
		sessionHistoryMu.Unlock()

		mu.Lock()
		historyCache = origHistoryCache
		mu.Unlock()
	})

	RecordSessionCommand("git commit -m \"initial commit\"")
	RecordSessionCommand("cargo build --release")

	results, err := SearchHistory("gcm", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(results) == 0 {
		t.Fatalf("expected fuzzy results for 'gcm', got 0")
	}

	if results[0].Cmd != "git commit -m \"initial commit\"" {
		t.Errorf("expected 'git commit -m \"initial commit\"' at index 0, got %q", results[0].Cmd)
	}
}

func TestShellHistoryTimestampsAndMultilineCommands(t *testing.T) {
	const want = "echo first\n  echo second \\\n  third; echo last"
	zsh := ": 1700000000:0;" + strings.ReplaceAll(want, "\n", "\\\n") + "\necho next\n"
	for _, tc := range []struct {
		shell, history, cmd string
	}{
		{"zsh", zsh, want},
		{"fish", "- cmd: echo first\\n  echo second \\\\\\n  third; echo last\n  when: 1700000000\n- cmd: echo next\n", want},
		{"bash", "#1700000000\necho first\necho next\n", "echo first"},
	} {
		got := readShellHistory(bufio.NewScanner(strings.NewReader(tc.history)), tc.shell)
		expected := []historyEntry{{tc.cmd, 1700000000}, {"echo next", 0}}
		if !slices.Equal(got, expected) {
			t.Errorf("%s: got %v, want %v", tc.shell, got, expected)
		}
	}
}

func TestHistoryWithoutShellTimestamps(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dir)
	t.Setenv("HISTFILE", filepath.Join(dir, "history"))
	if err := os.WriteFile(os.Getenv("HISTFILE"), []byte("just up\njust down\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "iris"), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "iris", "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.ExecContext(t.Context(), `CREATE TABLE history_entries (cmd TEXT, cwd TEXT, last_used TIMESTAMP);
		INSERT INTO history_entries VALUES
		('just up','/a','2025-01-02 00:00:00'),
		('just up','/b','2025-01-01 00:00:00'),
		('just other','/b','2025-01-03 00:00:00');`); err != nil {
		t.Fatal(err)
	}
	results, err := SearchHistory("just", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 || results[0].Cmd != "just down" || results[0].LastUsedUnix != 0 ||
		results[1].Cmd != "just up" || results[1].LastUsedUnix != 1735776000 {
		t.Fatalf("unexpected history results: %+v", results)
	}
}
