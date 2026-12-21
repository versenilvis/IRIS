package tui

import (
	"database/sql"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/Gaurav-Gosain/tuitest"
	_ "modernc.org/sqlite"
)

func TestHistoryRecordsOnlyCommands(t *testing.T) {
	for _, sh := range []string{"bash", "zsh"} {
		t.Run(sh, func(t *testing.T) {
			home := t.TempDir()
			term := startInShell(t, sh, home, "HISTFILE="+filepath.Join(home, "history"), "LANG=C.UTF-8", "IRIS_TEST_VALUE=IRIS_DUMMY_VALUE")
			db, err := sql.Open("sqlite", filepath.Join(home, ".local/share/iris/history.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			send := func(input string) {
				t.Helper()
				if sendErr := term.SendKeys(tuitest.Key(input)); sendErr != nil {
					t.Fatal(sendErr)
				}
			}
			waitFor := func(cmd string) {
				t.Helper()
				deadline := time.Now().Add(3 * time.Second)
				for {
					var n int
					e := db.QueryRowContext(t.Context(), "SELECT count(*) FROM history_events WHERE cmd=?", cmd).Scan(&n)
					if e == nil && n == 1 {
						return
					}
					if time.Now().After(deadline) {
						t.Fatalf("expected %q once, got %d (%v)", cmd, n, e)
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			send("read -s token\r")
			waitFor("read -s token")
			send("IRIS_DUMMY_INPUT\r")
			if err = term.WaitFor(func(s tuitest.Screen) bool { col, _, _ := s.Cursor(); return col == 2 }, time.Second); err != nil {
				t.Fatal(err)
			}
			const literal = `echo "chào thế giới $IRIS_TEST_VALUE"; false`
			send(literal + "\r")
			waitFor(literal)
			var leaks int
			err = db.QueryRowContext(t.Context(), `SELECT count(*) FROM (
    SELECT cmd FROM history_events UNION ALL SELECT cmd FROM history_entries
   ) WHERE cmd LIKE '%IRIS_DUMMY_%'`).Scan(&leaks)
			if err != nil || leaks != 0 {
				t.Fatalf("hidden input persisted: %d, %v", leaks, err)
			}
		})
	}
}

func TestInterruptedExecutionStatus(t *testing.T) {
	for _, sh := range []string{"bash", "zsh", "fish"} {
		t.Run(sh, func(t *testing.T) {
			home := wordKeyHome(t)
			term := startInShell(t, sh, home)
			db, err := sql.Open("sqlite", filepath.Join(home, ".local/share/iris/history.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			for _, tc := range []struct {
				cmd, key string
				code     int
			}{
				{"false", "", 1}, {"sleep 4", "\x03", 130}, {"sleep 5", "\x1a", 128 + int(syscall.SIGTSTP)},
			} {
				if err = term.SendKeys(tuitest.Key(tc.cmd + "\r")); err != nil {
					t.Fatal(err)
				}
				deadline := time.Now().Add(3 * time.Second)
				sent := false
				for {
					var status sql.NullInt64
					err = db.QueryRowContext(t.Context(), "SELECT exit_code FROM history_events WHERE cmd=? AND session_id IS NOT NULL", tc.cmd).Scan(&status)
					if err == nil && status.Valid {
						suspended := sh == "fish" && tc.key == "\x1a" && status.Int64 == -1
						if int(status.Int64) != tc.code && !suspended {
							t.Fatalf("%s status %d", tc.cmd, status.Int64)
						}
						break
					}
					if err == nil && !sent && tc.key != "" {
						if err = term.SendKeys(tuitest.Key(tc.key)); err != nil {
							t.Fatal(err)
						}
						sent = true
					}
					if time.Now().After(deadline) {
						t.Fatalf("no result for %s: %v\n%s", tc.cmd, err, screen(term))
					}
					time.Sleep(15 * time.Millisecond)
				}
			}
		})
	}
}
