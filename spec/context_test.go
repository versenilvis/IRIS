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

func TestParseContext(t *testing.T) {
	tests := []struct {
		input        string
		cursorPos    int
		wantCommand  string
		wantArgIndex int
		wantInQuote  bool
	}{
		// Quotes & unclosed quotes
		{"echo \"abc", -1, "echo", 1, true},
		{`echo "a\"b"`, -1, "echo", 1, false},
		{`echo "a\"b`, -1, "echo", 1, true},
		{`echo 'it'\''s'`, -1, "echo", 1, false},
		{`echo 'it'\''s`, -1, "echo", 1, true},
		{`echo "it's"`, -1, "echo", 1, false},
		{`echo 'it"s'`, -1, "echo", 1, false},
		{`echo "it's`, -1, "echo", 1, true},

		// Env prefix
		{"FOO=bar cmd -", -1, "cmd", 1, false},
		{"A=1 B=2 cmd foo bar", -1, "cmd", 2, false},
		{"git commit -m a=b", -1, "git", 3, false},

		// Wrappers
		{"sudo git commit", -1, "git", 1, false},
		{"sudo -u root git commit", -1, "git", 1, false},
		{"sudo -E git ", -1, "git", 1, false},
		{"sudo -", -1, "sudo", 1, false},
		{"env -i FOO=bar git status", -1, "git", 1, false},
		{"xargs -I {} git checkout", -1, "git", 1, false},

		// Heredoc
		{"cat -n <<EOF", -1, "cat", 2, false},
		{"cat << EOF", -1, "cat", 1, false},

		// Subshell & Backtick
		{"kill -9 $(lsof -", -1, "lsof", 1, false},
		{"kill -9 `lsof -", -1, "lsof", 1, false},
		{"diff <(ls a) <(ls b", -1, "ls", 1, false},

		// Pipe & Chaining
		{"cat file.txt | grep ", -1, "grep", 1, false},
		{"cat file.txt | ", -1, "", 0, false},
		{"git add . && git checkout ", -1, "git", 2, false},

		// Cursor in middle of command
		{"git commit -m foo", 3, "git", 0, false},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := ParseContext(tt.input, tt.cursorPos)
			if got.Command != tt.wantCommand {
				t.Errorf("Command = %q, want %q", got.Command, tt.wantCommand)
			}
			if got.ArgIndex != tt.wantArgIndex {
				t.Errorf("ArgIndex = %d, want %d", got.ArgIndex, tt.wantArgIndex)
			}
			if got.InQuote != tt.wantInQuote {
				t.Errorf("InQuote = %v, want %v", got.InQuote, tt.wantInQuote)
			}
		})
	}
}
