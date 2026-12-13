package integration

import (
	"bufio"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/versenilvis/iris/internal/config"
	"github.com/versenilvis/iris/internal/scoring"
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
		expected := []scoring.HistoryEntry{{Cmd: tc.cmd, RanAtNS: 1700000000000000000}, {Cmd: "echo next"}}
		if !slices.Equal(got, expected) {
			t.Errorf("%s: got %v, want %v", tc.shell, got, expected)
		}
	}
}

func TestHistorySurvivesShellDeletionAndSyncsTerminals(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "history.db")
	file := filepath.Join(dir, "shell-history")
	t.Setenv("HISTFILE", file)
	original := config.Get()
	config.Init(config.DefaultConfig())
	t.Cleanup(func() { config.Init(original) })
	if err := os.WriteFile(file, []byte("echo first\necho imported\n"), 0600); err != nil {
		t.Fatal(err)
	}
	open := func() *scoring.FrecencyStore {
		t.Helper()
		store, err := scoring.NewFrecencyStore(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.Close() })
		return store
	}
	first := open()
	SetHistoryStore(first)
	oldSession := sessionHistory
	sessionHistory = nil
	t.Cleanup(func() {
		SetHistoryStore(nil)
		sessionHistory = oldSession
	})
	check := func(want ...string) []HistResult {
		t.Helper()
		results, err := SearchHistory("", nil)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range results {
			got = append(got, r.Cmd)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("got %q, want %q", got, want)
		}
		return results
	}
	initial := check("echo imported", "echo first")
	if initial[0].LastUsedUnix != 0 {
		t.Fatal("undated import received a timestamp")
	}
	start := time.Now().Unix()
	RecordSessionCommand("echo first")
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	sessionHistory = nil
	SetHistoryStore(open())
	reopened := check("echo first", "echo imported")
	if reopened[0].LastUsedUnix < start || reopened[1].LastUsedUnix != 0 {
		t.Fatalf("wrong times after reopen: %+v", reopened)
	}
	RecordSessionCommand("echo local")
	check("echo local", "echo first", "echo imported")
	if err := first.RecordHistory(t.Context(), "echo imported"); err != nil {
		t.Fatal(err)
	}
	synced := check("echo imported", "echo local", "echo first")
	if synced[0].LastUsedUnix < start {
		t.Fatal("missing execution time from another terminal")
	}
	matches, err := SearchHistory("imported", nil)
	if err != nil || len(matches) == 0 || matches[0].LastUsedUnix != synced[0].LastUsedUnix {
		t.Fatalf("search lost execution time: %+v, %v", matches, err)
	}
	if err := os.WriteFile(file, []byte("echo new\necho first\n"), 0600); err != nil {
		t.Fatal(err)
	}
	check("echo imported", "echo local", "echo first", "echo new")
}

func TestHistoryWhileAnotherTerminalHoldsWriteLock(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HISTFILE", filepath.Join(dir, "file"))
	path := filepath.Join(dir, "history.db")
	store, err := scoring.NewFrecencyStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	SetHistoryStore(store)
	defer SetHistoryStore(nil)
	oldSession := sessionHistory
	sessionHistory = nil
	defer func() { sessionHistory = oldSession }()
	if _, err = SearchHistory("", nil); err != nil {
		t.Fatal(err)
	}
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
	if _, err = tx.ExecContext(t.Context(), "INSERT INTO history_events(cmd,ran_at_ns) VALUES ('other',1)"); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "file"), []byte("echo from shell\n"), 0600); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	if _, err = SearchHistory("", nil); err != nil {
		t.Fatal(err)
	}
	RecordSessionCommand("echo pending")
	got, err := SearchHistory("", nil)
	if err != nil || len(got) == 0 || got[0].Cmd != "echo pending" {
		t.Fatalf("missing pending command: %v, %v", got, err)
	}
	if elapsed := time.Since(started); elapsed > 500*time.Millisecond {
		t.Errorf("blocked on SQLite for %v", elapsed)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		entries, readErr := store.History(t.Context())
		if readErr == nil && len(entries) == 1 && entries[0].Cmd == "echo pending" {
			break
		}
		if readErr != nil || time.Now().After(deadline) {
			t.Fatalf("write did not finish: %v, %v", entries, readErr)
		}
		time.Sleep(5 * time.Millisecond)
	}
	got, err = SearchHistory("", nil)
	if err != nil || len(got) != 2 || got[1].Cmd != "echo from shell" {
		t.Fatalf("import was not retried: %v %v", got, err)
	}
}

func BenchmarkHistory(b *testing.B) {
	dir := b.TempDir()
	file := filepath.Join(dir, "shell-history")
	b.Setenv("HISTFILE", file)
	var data strings.Builder
	for i := range 10000 {
		fmt.Fprintf(&data, "git checkout feature/project-%d -- src/file-%d.go\n", i, i)
	}
	if err := os.WriteFile(file, []byte(data.String()), 0600); err != nil {
		b.Fatal(err)
	}
	store, err := scoring.NewFrecencyStore(filepath.Join(dir, "history.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer store.Close()
	SetHistoryStore(store)
	defer SetHistoryStore(nil)
	oldSession := sessionHistory
	sessionHistory = nil
	defer func() { sessionHistory = oldSession }()
	search := func(b *testing.B, query string) {
		if results, err := SearchHistory(query, nil); err != nil || len(results) == 0 {
			b.Fatalf("search returned %d results, err %v", len(results), err)
		}
	}
	search(b, "")
	b.Run("Reload", func(b *testing.B) {
		for b.Loop() {
			SetHistoryStore(store)
			search(b, "")
		}
	})
	b.Run("PrepareSearch", func(b *testing.B) {
		for b.Loop() {
			SetHistoryStore(store)
			search(b, "")
			WarmHistorySearch()
		}
	})
	b.Run("Typing", func(b *testing.B) {
		search(b, "git ch")
		for b.Loop() {
			search(b, "git ch")
		}
	})
	b.Run("OtherTerminal", func(b *testing.B) {
		other, openErr := scoring.NewFrecencyStore(filepath.Join(dir, "history.db"))
		if openErr != nil {
			b.Fatal(openErr)
		}
		defer other.Close()
		search(b, "git ch")
		i := 0
		for b.Loop() {
			if writeErr := other.RecordHistory(b.Context(), fmt.Sprintf("echo remote-%d", i)); writeErr != nil {
				b.Fatal(writeErr)
			}
			search(b, "")
			i++
		}
	})
	b.Run("RecordAndOpen", func(b *testing.B) {
		i := 0
		for b.Loop() {
			RecordSessionCommand(fmt.Sprintf("echo test-%d", i))
			search(b, "")
			i++
		}
	})
}

func TestShellDelta(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history")
	var cursor shellCursor
	padding := strings.Repeat("x", 5000)
	for _, tc := range []struct {
		content string
		want    []string
	}{
		{"one\ntw", []string{"one"}},
		{"one\ntwo\\\n", []string{"one"}},
		{"one\ntwo\\\nthree\n", []string{"one", "two\nthree"}},
		{"one\ntwo\\\nthree\nfour\n", []string{"four"}},
		{"rewritten\nwith more text\n", []string{"rewritten", "with more text"}},
		{"short\n", []string{"short"}},
		{"first\n" + padding + "\n", []string{"first", padding}},
		{"other\n" + padding + "\nlast\n", []string{"other", padding, "last"}},
	} {
		if err := os.WriteFile(path, []byte(tc.content), 0600); err != nil {
			t.Fatal(err)
		}
		entries, next, err := shellDelta(path, "zsh", cursor)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, entry := range entries {
			got = append(got, entry.Cmd)
		}
		if !slices.Equal(got, tc.want) {
			t.Fatalf("got %q want %q", got, tc.want)
		}
		cursor = next
	}
}

func TestLazyHistorySearch(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "shell")
	t.Setenv("HISTFILE", path)
	var data strings.Builder
	for i := range 150 {
		fmt.Fprintf(&data, "echo item-%03d\n", i)
	}
	if err := os.WriteFile(path, []byte(data.String()), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := scoring.NewFrecencyStore(filepath.Join(dir, "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	defer SetHistoryStore(nil)
	old := sessionHistory
	sessionHistory = nil
	defer func() { sessionHistory = old }()
	for _, warm := range []bool{false, true} {
		SetHistoryStore(store)
		menu, e := SearchHistory("", nil)
		if e != nil || len(menu) != 100 || menu[0].Cmd != "echo item-149" || len(historyCache.commands) != 100 || historyCache.searcher != nil {
			t.Fatalf("unexpected recent history: %d entries, %v", len(menu), e)
		}
		if warm {
			WarmHistorySearch()
			if historyPartial || historyCache.searcher == nil {
				t.Fatal("history index was not prepared")
			}
		}
		got, e := SearchHistory("item-000", nil)
		if e != nil || len(got) == 0 || got[0].Cmd != "echo item-000" {
			t.Fatalf("missing older command: %v %v", got, e)
		}
	}
}

func TestHistorySwitchDuringWarmup(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HISTFILE", filepath.Join(dir, "empty"))
	previous := sessionHistory
	sessionHistory = nil
	defer func() { sessionHistory = previous }()
	defer SetHistoryStore(nil)
	open := func(label string) *scoring.FrecencyStore {
		t.Helper()
		store, err := scoring.NewFrecencyStore(filepath.Join(dir, label+".db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.Close() })
		entries := make([]scoring.HistoryEntry, 150)
		for i := range entries {
			entries[i].Cmd = fmt.Sprintf("echo %s-%03d", label, i)
		}
		if err = store.ImportHistory(t.Context(), entries); err != nil {
			t.Fatal(err)
		}
		return store
	}
	// Equal event cursors must not let a previous store publish its cache.
	first, second := open("first"), open("second")
	SetHistoryStore(first)
	if _, err := SearchHistory("", nil); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Go(WarmHistorySearch)
	wg.Go(func() {
		if _, err := SearchHistory("000", nil); err != nil {
			t.Error(err)
		}
	})
	SetHistoryStore(second)
	menu, err := SearchHistory("", nil)
	wg.Wait()
	if err != nil || len(menu) == 0 || menu[0].Cmd != "echo second-149" {
		t.Fatalf("stale menu: %v", err)
	}
	got, err := SearchHistory("000", nil)
	if err != nil || len(got) == 0 || got[0].Cmd != "echo second-000" {
		t.Fatalf("stale index: %v, %v", got, err)
	}
}
