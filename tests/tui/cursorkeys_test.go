package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Gaurav-Gosain/tuitest"
)

func TestMovingToTheStartOfTheLineKeepsTheMenu(t *testing.T) {
	home := wordKeyHome(t)
	histPath := filepath.Join(home, ".zsh_history")
	if err := os.WriteFile(histPath, []byte(": 1700000000:0;git commit --amend\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	term := startIn(t, home, "HISTFILE="+histPath, "IRIS_CORE_MODE=history", "IRIS_UI_GHOST_TEXT=0")

	input := "git com"
	if err := term.Type(input); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitForText("Accept", 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := term.SendKeys(tuitest.Key(strings.Repeat(string(tuitest.Left), len(input)))); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitStable(time.Second); err != nil {
		t.Fatal(err)
	}
	if got := screen(term); !strings.Contains(got, "Accept") {
		t.Fatalf("menu gone after moving to the start:\n%s", got)
	}
	if err := term.Type("X"); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitForText("> X"+input, 5*time.Second); err != nil {
		t.Fatalf("cursor did not reach the beginning: %v", err)
	}
}
