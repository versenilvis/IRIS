package scoring

import "testing"

func TestIsNavCommand(t *testing.T) {
	for _, cmd := range []string{"z po", "cd /tmp", "pushd dir", "popd", "j proj", "zi"} {
		if !IsNavCommand(cmd) {
			t.Errorf("expected IsNavCommand true for %q", cmd)
		}
	}
	for _, cmd := range []string{"air", "just test", "git status", "ls", "echo cd"} {
		if IsNavCommand(cmd) {
			t.Errorf("expected IsNavCommand false for %q", cmd)
		}
	}
}

func TestFrecencyStore_NavSelfLoopIgnored(t *testing.T) {
	cands := learn([]commandEvent{
		{id: 1, session: "s", cmd: "z po", start: 1, end: 2},
		{id: 2, prior: 1, session: "s", cmd: "z po", start: 3, end: 4},
		{id: 3, prior: 2, session: "s", cmd: "air", start: 5, end: 6},
		{id: 4, prior: 3, session: "s", cmd: "z po", start: 7, end: 8},
	}, Execution{Session: "s"}, false)
	if len(cands) == 0 {
		t.Fatalf("expected candidate, got 0")
	}
	if cands[0].Cmd != "air" {
		t.Fatalf("expected 'air' to be top candidate, got %q", cands[0].Cmd)
	}
	for _, c := range cands {
		if c.Cmd == "z po" {
			t.Fatalf("unexpected nav self-loop 'z po' in candidates")
		}
	}
}
