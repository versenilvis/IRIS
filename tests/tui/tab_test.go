package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Gaurav-Gosain/tuitest"
)

func TestTabOnGitSwitchShowsBranches(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish"} {
		t.Run(shell, func(t *testing.T) { checkTabOnGitSwitch(t, shell) })
	}
}

func checkTabOnGitSwitch(t *testing.T, shell string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	for _, args := range [][]string{
		{"init", "--initial-branch=main"},
		{"-c", "user.name=Iris Test", "-c", "user.email=iris@example.com", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", "initial"},
		{"branch", "tab-test-branch"},
	} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = home
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	var term *tuitest.Terminal
	env := []string{"IRIS_CORE_MODE=spec", "IRIS_UI_GHOST_TEXT=0"}
	if shell == "fish" {
		term = startInFish(t, home, env...)
	} else {
		term = startInShell(t, shell, home, env...)
	}
	if err := term.Type("git swi"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitForText("git switch", 5*time.Second); err != nil {
		t.Fatalf("switch suggestion did not appear: %v\n%s", err, screen(term))
	}
	if err := term.SendKeys(tuitest.Tab); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitForText("> git switch", 5*time.Second); err != nil {
		t.Fatalf("Tab did not insert the subcommand: %v\n%s", err, screen(term))
	}
	if err := term.WaitForText("git switch tab-test-branch", 3*time.Second); err != nil {
		t.Fatalf("branch suggestion did not appear after Tab: %v\n%s", err, screen(term))
	}
}

func TestTabRefreshesDirectoryAndClosesOnFile(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "tab-folder")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "first.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	term := startIn(t, home, "IRIS_CORE_MODE=spec", "IRIS_UI_GHOST_TEXT=0")
	if err := term.Type("cat tab-f"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitForText("cat tab-folder/", 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := term.SendKeys(tuitest.Tab); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitForText("cat tab-folder/first.txt", 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "another.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := term.SendKeys(tuitest.Tab); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitForText("> cat tab-folder/first.txt", 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	if got := screen(term); strings.Contains(got, "Accept") || strings.Contains(got, "another.txt") {
		t.Fatalf("menu remained open after accepting a file:\n%s", got)
	}
}
