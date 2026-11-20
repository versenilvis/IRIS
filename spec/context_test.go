package spec

import (
	"testing"
)

func TestExtractActiveContext(t *testing.T) {
	tests := []struct {
		input      string
		wantKind   segmentKind
		wantSeg    string
		wantOuter  string
	}{
		{"git commit -m", segRoot, "git commit -m", ""},
		{"cat file.txt | grep ", segPipeRHS, "grep ", "cat file.txt | "},
		{"git add . && git c", segChainRHS, "git c", "git add . && "},
		{"cmd1 ; cmd2 ", segChainRHS, "cmd2 ", "cmd1 ; "},
		{"cmd1 || fallback ", segChainRHS, "fallback ", "cmd1 || "},
		{`echo "a | b" | grep `, segPipeRHS, "grep ", `echo "a | b" | `},
		{"kill -9 $(lsof -", segSubshell, "lsof -", "kill -9 $("},
		{"kill -9 `lsof -", segSubshell, "lsof -", "kill -9 `"},
		{"kill -9 $(lsof -t -i:8081) ", segRoot, "kill -9 $(lsof -t -i:8081) ", ""},
		{"kill $(cmd) | grep ", segPipeRHS, "grep ", "kill $(cmd) | "},
		{"ps aux | kill $(lsof -", segSubshell, "lsof -", "ps aux | kill $("},
		{"VAR=$(cmd) && git ", segChainRHS, "git ", "VAR=$(cmd) && "},
		{"echo 'a | b' | grep ", segPipeRHS, "grep ", "echo 'a | b' | "},
		{`echo "$(date)" | grep `, segPipeRHS, "grep ", `echo "$(date)" | `},
		{"ps aux | grep node | awk ", segPipeRHS, "awk ", "ps aux | grep node | "},
		{"a && b && c ", segChainRHS, "c ", "a && b && "},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := extractActiveContext(tt.input)
			if got.kind != tt.wantKind {
				t.Errorf("kind = %v, want %v", got.kind, tt.wantKind)
			}
			if got.segment != tt.wantSeg {
				t.Errorf("segment = %q, want %q", got.segment, tt.wantSeg)
			}
			if got.outerPrefix != tt.wantOuter {
				t.Errorf("outerPrefix = %q, want %q", got.outerPrefix, tt.wantOuter)
			}
		})
	}
}
