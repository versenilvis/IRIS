package root

import (
	"testing"

	"github.com/versenilvis/iris/internal/scoring"
)

func TestPromptPredictionConfidence(t *testing.T) {
	s := predictionSnapshot{cwd: t.TempDir(), steps: []scoring.Candidate{{Cmd: "echo dev", Count: 3, Tier: 4}}, history: []scoring.Candidate{{Cmd: "echo status", Count: 20, Tier: 4}}}
	check := func(query, want string) {
		t.Helper()
		if got := s.choose(query, "zsh"); got != want {
			t.Fatalf("query %q: got %q, want %q", query, got, want)
		}
	}
	check("", "echo dev")
	check("echo s", "echo status")
	s.steps[0].Count = 1
	check("", "echo status")
	s.history = append(s.history, scoring.Candidate{Cmd: "echo other", Count: 20, Tier: 4})
	check("", "")
	s.history = nil
	check("", "")
}

func TestEmptyPromptSkipsLegacyDirectoryJumps(t *testing.T) {
	jump := scoring.Candidate{Cmd: "z am", Count: 14, Tier: 4}
	status := scoring.Candidate{Cmd: "git status", Count: 3, Tier: 4}
	s := predictionSnapshot{cwd: t.TempDir(), history: []scoring.Candidate{jump, status}}
	if got := s.choose("", "zsh"); got != "git status" {
		t.Fatalf("at destination got %q", got)
	}
	if got := s.choose("z ", "zsh"); got != "z am" {
		t.Fatalf("typed prefix got %q", got)
	}
	s.steps = []scoring.Candidate{jump}
	if got := s.choose("", "zsh"); got != "git status" {
		t.Fatalf("shared project got %q", got)
	}
	s.navigation = map[string]int{"z am": 2}
	if got := s.choose("", "zsh"); got != "z am" {
		t.Fatalf("at origin got %q", got)
	}
}
