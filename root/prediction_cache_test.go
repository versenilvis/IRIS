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
