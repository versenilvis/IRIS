package spec

import (
	"testing"

	"github.com/versenilvis/iris/integration/shell"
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
		{"echo $(echo $(ls -", segSubshell, "ls -", "echo $(echo $("},
		{`echo $(echo "a)b" ls -`, segSubshell, `echo "a)b" ls -`, "echo $("},
		{"echo $((1+2)) -", segRoot, "echo $((1+2)) -", ""},
		{"cat <<EOF | grep -", segPipeRHS, "grep -", "cat <<EOF | "},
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
		input             string
		cursorPos         int
		wantCommand       string
		wantArgIndex      int
		wantInQuote       bool
		wantInHeredoc     bool
		wantLeadingText   string
		wantSubshellDepth int
	}{
		// quotes & unclosed quotes
		{"echo \"abc", -1, "echo", 1, true, false, "", 0},
		{`echo "a\"b"`, -1, "echo", 1, false, false, "", 0},
		{`echo "a\"b`, -1, "echo", 1, true, false, "", 0},
		{`echo 'it'\''s'`, -1, "echo", 1, false, false, "", 0},
		{`echo 'it'\''s`, -1, "echo", 1, true, false, "", 0},
		{`echo "it's"`, -1, "echo", 1, false, false, "", 0},
		{`echo 'it"s'`, -1, "echo", 1, false, false, "", 0},
		{`echo "it's`, -1, "echo", 1, true, false, "", 0},

		// mid-line cursor in quotes: "echo \"abc\"" with cursor at index 8 (between b and c)
		{`echo "abc"`, 8, "echo", 1, true, false, "", 0},

		// env prefix
		{"FOO=bar cmd -", -1, "cmd", 1, false, false, "FOO=bar ", 0},
		{"A=1 B=2 cmd foo bar", -1, "cmd", 2, false, false, "A=1 B=2 ", 0},
		{"git commit -m a=b", -1, "git", 3, false, false, "", 0},

		// env prefix after pipe / &&
		{"cat f | A=1 grep -", -1, "grep", 1, false, false, "cat f | A=1 ", 0},
		{"a && B=2 cmd -", -1, "cmd", 1, false, false, "a && B=2 ", 0},

		// wrappers
		{"sudo git commit", -1, "git", 1, false, false, "sudo ", 0},
		{"sudo -u root git commit", -1, "git", 1, false, false, "sudo -u root ", 0},
		{"sudo -E git ", -1, "git", 1, false, false, "sudo -E ", 0},
		{"sudo -", -1, "sudo", 1, false, false, "", 0},
		{"sudo ", -1, "", 0, false, false, "sudo ", 0},
		{"sudo -u ", -1, "sudo", 2, false, false, "", 0},
		{"sudo FOO=bar git -", -1, "git", 1, false, false, "sudo FOO=bar ", 0},
		{"sudo -- git -", -1, "git", 1, false, false, "sudo -- ", 0},
		{"env -u NAME git -", -1, "git", 1, false, false, "env -u NAME ", 0},
		{"env -i FOO=bar git status", -1, "git", 1, false, false, "env -i FOO=bar ", 0},
		{"xargs -I {} git checkout", -1, "git", 1, false, false, "xargs -I {} ", 0},
		{"mywrapper -v git -", -1, "git", 1, false, false, "mywrapper -v ", 0},

		// heredoc & here-strings
		{"cat -n <<EOF", -1, "cat", 2, false, true, "", 0},
		{"cat << EOF", -1, "cat", 2, false, true, "", 0},
		{"cat <<", -1, "cat", 1, false, true, "", 0},
		{"cat << ", -1, "cat", 2, false, true, "", 0},
		{`cat <<< "str"`, -1, "cat", 2, false, false, "", 0},
		{`git commit -m "<< draft" --a`, -1, "git", 4, false, false, "", 0},
		{`echo \<<EOF`, -1, "echo", 1, false, false, "", 0},
		{"cat <<EOF | grep -", -1, "grep", 1, false, false, "cat <<EOF | ", 0},

		// subshells & backticks
		{"kill -9 $(lsof -", -1, "lsof", 1, false, false, "kill -9 $(", 1},
		{"kill -9 $(lsof -t -i:8081)", -1, "kill", 2, false, false, "", 0},
		{"kill -9 `lsof -", -1, "lsof", 1, false, false, "kill -9 `", 1},
		{"diff <(ls a) <(ls b", -1, "ls", 1, false, false, "diff <(ls a) <(", 1},
		{"echo $(echo $(ls -", -1, "ls", 1, false, false, "echo $(echo $(", 2},
		{`echo $(echo "a)b" ls -`, -1, "echo", 3, false, false, "echo $(", 1},
		{"echo $((1+2)) -", -1, "echo", 2, false, false, "", 0},
		{"echo `ls` -", -1, "echo", 2, false, false, "", 0},

		// mid-line cursor in subshell: "echo $(ls -) foo" with cursor at index 11 (after -)
		{"echo $(ls -) foo", 11, "ls", 1, false, false, "echo $(", 1},

		// pipe & chaining
		{"cat file.txt | grep ", -1, "grep", 1, false, false, "cat file.txt | ", 0},
		{"cat file.txt | ", -1, "", 0, false, false, "cat file.txt | ", 0},
		{"git add . && git checkout ", -1, "git", 2, false, false, "git add . && ", 0},

		// cursor in middle of command: "git commit -m foo" with cursorPos 3 (on "git")
		{"git commit -m foo", 3, "git", 0, false, false, "", 0},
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
			if got.InHeredoc != tt.wantInHeredoc {
				t.Errorf("InHeredoc = %v, want %v", got.InHeredoc, tt.wantInHeredoc)
			}
			if got.LeadingText != tt.wantLeadingText {
				t.Errorf("LeadingText = %q, want %q", got.LeadingText, tt.wantLeadingText)
			}
			if got.SubshellDepth != tt.wantSubshellDepth {
				t.Errorf("SubshellDepth = %d, want %d", got.SubshellDepth, tt.wantSubshellDepth)
			}
		})
	}
}

func TestParseContext_VarExpansion(t *testing.T) {
	prevShell := shell.Current
	shell.Init("zsh")
	defer func() { shell.Current = prevShell }()

	tests := []struct {
		input         string
		wantActive    bool
		wantBraced    bool
		wantPartial   string
		wantInQuote   bool
		wantSubshell  int
	}{
		{`echo "Token: $TOK`, true, false, "TOK", true, 0},
		{`echo "val=${TOK`, true, true, "TOK", true, 0},
		{`echo 'Token: $TOK`, false, false, "", true, 0},
		{`echo \$TOK`, false, false, "", false, 0},
		{`echo $1`, false, false, "", false, 0},
		{`echo $?`, false, false, "", false, 0},
		{`echo $$`, false, false, "", false, 0},
		{`echo $`, true, false, "", false, 0},
		{`echo $(ls $HO`, true, false, "HO", false, 1},
		{`echo "$(ls $HO`, true, false, "HO", true, 1},
		{`echo "${TOKEN:-$DE`, true, false, "DE", true, 0},
		{`PATH="$HOME/bin:$PA`, true, false, "PA", true, 0},
		{`echo "Token: $TOKEN"`, false, false, "", false, 0},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := ParseContext(tt.input, -1)
			if got.Var.Active != tt.wantActive {
				t.Errorf("Var.Active = %v, want %v", got.Var.Active, tt.wantActive)
			}
			if got.Var.Braced != tt.wantBraced {
				t.Errorf("Var.Braced = %v, want %v", got.Var.Braced, tt.wantBraced)
			}
			if got.Var.Partial != tt.wantPartial {
				t.Errorf("Var.Partial = %q, want %q", got.Var.Partial, tt.wantPartial)
			}
			if got.InQuote != tt.wantInQuote {
				t.Errorf("InQuote = %v, want %v", got.InQuote, tt.wantInQuote)
			}
			if got.SubshellDepth != tt.wantSubshell {
				t.Errorf("SubshellDepth = %d, want %d", got.SubshellDepth, tt.wantSubshell)
			}
			if tt.wantActive {
				if got.Var.DollarPos < 0 || got.Var.DollarPos >= len(tt.input) || tt.input[got.Var.DollarPos] != '$' {
					t.Errorf("Var.DollarPos = %d invalid for %q", got.Var.DollarPos, tt.input)
				}
			}
		})
	}

	t.Run("fish skips bash braced syntax but expands $VAR in double quote", func(t *testing.T) {
		shell.Init("fish")
		gotBraced := ParseContext(`echo "val=${TOK`, -1)
		if gotBraced.Var.Active {
			t.Errorf("fish should not treat ${TOK as braced env var, got %+v", gotBraced.Var)
		}
		gotPlain := ParseContext(`echo "Token: $TOK`, -1)
		if !gotPlain.Var.Active || gotPlain.Var.Partial != "TOK" {
			t.Errorf("fish should expand $TOK in double quote, got %+v", gotPlain.Var)
		}
	})
}
