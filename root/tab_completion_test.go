package root

import (
	"testing"

	"github.com/versenilvis/iris/spec"
)

func TestApplyTabCompletion_NoSpaceAndTails(t *testing.T) {
	tests := []struct {
		name       string
		buf        string
		offset     int
		selected   spec.Suggestion
		wantBuf    string
		wantOffset int
	}{
		{
			name:       "normal command adds trailing space",
			buf:        "lsof ",
			offset:     0,
			selected:   spec.Suggestion{Cmd: "lsof -t"},
			wantBuf:    "lsof -t ",
			wantOffset: 0,
		},
		{
			name:       "inline var with closing quote tail adds no space",
			buf:        `echo "Token: $TOK"`,
			offset:     1,
			selected:   spec.Suggestion{Cmd: `echo "Token: $TOKEN"`, NoSpace: true},
			wantBuf:    `echo "Token: $TOKEN"`,
			wantOffset: 1,
		},
		{
			name:       "braced var with closing brace tail adds no space",
			buf:        `echo ${TOK}`,
			offset:     1,
			selected:   spec.Suggestion{Cmd: `echo ${TOKEN}`, NoSpace: true},
			wantBuf:    `echo ${TOKEN}`,
			wantOffset: 1,
		},
		{
			name:       "braced var inside quotes with brace+quote tail adds no space",
			buf:        `echo "val=${TOK}"`,
			offset:     2,
			selected:   spec.Suggestion{Cmd: `echo "val=${TOKEN}"`, NoSpace: true},
			wantBuf:    `echo "val=${TOKEN}"`,
			wantOffset: 2,
		},
		{
			name:       "braced var without tail adds no space",
			buf:        `echo ${TOK`,
			offset:     0,
			selected:   spec.Suggestion{Cmd: `echo ${TOKEN`, NoSpace: true},
			wantBuf:    `echo ${TOKEN`,
			wantOffset: 0,
		},
		{
			name:       "inline var inside quote without tail adds no space",
			buf:        `PATH="$HOME/bin:$PA`,
			offset:     0,
			selected:   spec.Suggestion{Cmd: `PATH="$HOME/bin:$PATH`, NoSpace: true},
			wantBuf:    `PATH="$HOME/bin:$PATH`,
			wantOffset: 0,
		},
		{
			name:       "directory suggestion adds no space",
			buf:        `cd sr`,
			offset:     0,
			selected:   spec.Suggestion{Cmd: `cd src/`, NoSpace: true},
			wantBuf:    `cd src/`,
			wantOffset: 0,
		},
		{
			name:       "attached protocol prefix adds no space",
			buf:        `lsof -iT`,
			offset:     0,
			selected:   spec.Suggestion{Cmd: `lsof -iTCP:`, NoSpace: true},
			wantBuf:    `lsof -iTCP:`,
			wantOffset: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotBuf, gotOffset, _ := applyTabCompletion(tt.buf, tt.offset, tt.selected, "spec")
			if gotBuf != tt.wantBuf {
				t.Errorf("buf = %q, want %q", gotBuf, tt.wantBuf)
			}
			if gotOffset != tt.wantOffset {
				t.Errorf("offset = %d, want %d", gotOffset, tt.wantOffset)
			}
		})
	}
}

func TestSanitizePTYText(t *testing.T) {
	got := sanitizePTYText("echo hello\r\n\x1b[31mpwn\x00\x7f")
	if got != "echo hello[31mpwn" {
		t.Errorf("sanitizePTYText = %q, want %q", got, "echo hello[31mpwn")
	}

	gotBuf, _, _ := applyTabCompletion("echo ", 0, spec.Suggestion{Cmd: "echo safe\rrm -rf ~"}, "spec")
	if gotBuf != "echo saferm -rf ~ " {
		t.Errorf("applyTabCompletion must strip CR/LF controls, got %q", gotBuf)
	}
}

func TestHistoryPreviewRequiresBracketedPaste(t *testing.T) {
	selected := spec.Suggestion{Cmd: "echo first\r\n\tsecond\x1b[201~\x03"}
	got, _, _ := applyTabCompletion("", 0, selected, "history")
	if got != "echo first\n\tsecond[201~" {
		t.Fatalf("unexpected history text %q", got)
	}
	if seq := replaceInput("zsh", "", got, 0, false); seq != nil {
		t.Fatalf("sent multiline preview without paste support: %q", seq)
	}
	if seq := replaceInput("zsh", "", got, 0, true); string(seq) != "\x15"+pasteStart+got+pasteEnd {
		t.Fatalf("unexpected history paste %q", seq)
	}
}
