package spec

import (
	"reflect"
	"testing"
)

func TestTokenize(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected []string
	}{
		{"Empty input", "", []string{""}},
		{"Trailing space", "git ", []string{"git", ""}},
		{"Multi-space", "git  add", []string{"git", "add"}},
		{"Quoted string", "git commit -m \"hello world\"", []string{"git", "commit", "-m", "hello world"}},
		{"Quote not closed", "git commit -m \"hello", []string{"git", "commit", "-m", "hello"}},
		{"Single quote", "git commit -m 'hello world'", []string{"git", "commit", "-m", "hello world"}},
		{"Backslash escape", "git commit -m \"hello\\ world\"", []string{"git", "commit", "-m", "hello world"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Tokenize(tt.input)
			if !reflect.DeepEqual(got, tt.expected) {
				t.Errorf("Tokenize(%q) = %v; want %v", tt.input, got, tt.expected)
			}
		})
	}
}

func TestTokenizeWithSpans(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantVal []string
		wantRaw []string
	}{
		{
			name:    "complex unicode and quotes",
			input:   `abc --x "1 câu gì đó" --jkl`,
			wantVal: []string{"abc", "--x", "1 câu gì đó", "--jkl"},
			wantRaw: []string{"abc", "--x", `"1 câu gì đó"`, "--jkl"},
		},
		{
			name:    "single quotes preserved in raw",
			input:   `cmd -m 'hello world'`,
			wantVal: []string{"cmd", "-m", "hello world"},
			wantRaw: []string{"cmd", "-m", `'hello world'`},
		},
		{
			name:    "trailing space",
			input:   `git `,
			wantVal: []string{"git", ""},
			wantRaw: []string{"git", ""},
		},
		{
			name:    "escaped quote inside string",
			input:   `echo "hello \"world\""`,
			wantVal: []string{"echo", `hello "world"`},
			wantRaw: []string{"echo", `"hello \"world\""`},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tokens := TokenizeWithSpans(tt.input)
			if len(tokens) != len(tt.wantVal) {
				t.Fatalf("got %d tokens, want %d", len(tokens), len(tt.wantVal))
			}
			for i, tok := range tokens {
				if tok.Value != tt.wantVal[i] {
					t.Errorf("token[%d].Value = %q, want %q", i, tok.Value, tt.wantVal[i])
				}
				if tok.Raw != tt.wantRaw[i] {
					t.Errorf("token[%d].Raw = %q, want %q", i, tok.Raw, tt.wantRaw[i])
				}
			}
		})
	}
}

func TestHasPrefix(t *testing.T) {
	tests := []struct {
		name   string
		s      string
		prefix string
		want   bool
	}{
		{"Case insensitive", "Hello", "hel", true},
		{"Unicode support", "Thử nghiệm", "thử", true},
		{"Prefix longer", "Iris", "Iris-Longer", false},
		{"Empty prefix", "Iris", "", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := HasPrefix(tt.s, tt.prefix); got != tt.want {
				t.Errorf("HasPrefix(%q, %q) = %v; want %v", tt.s, tt.prefix, got, tt.want)
			}
		})
	}
}
