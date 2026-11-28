package spec

import (
	"strings"
)

// Token represents a parsed command token with its raw text and boundary spans
type Token struct {
	Value string
	Raw   string
	Start int
	End   int
}

type VarContext struct {
	Active    bool
	Braced    bool
	Partial   string
	DollarPos int
}

// TokenizeWithSpans parses the input string into tokens while preserving raw quote bounds.
// Subshells ($(), ``, <(), >()) are treated as single opaque tokens at top-level.
func TokenizeWithSpans(s string) []Token {
	toks, _ := TokenizeWithVarState(s, true)
	return toks
}

// TokenizeWithVarState tokenizes s and tracks whether cursor sits inside a $VAR or ${VAR} expansion
func TokenizeWithVarState(s string, allowBraced bool) ([]Token, VarContext) {
	if s == "" {
		return []Token{{Value: "", Raw: "", Start: 0, End: 0}}, VarContext{}
	}

	var tokens []Token
	var current strings.Builder
	inSingleQuote := false
	inDoubleQuote := false
	escaped := false
	arithDepth := 0
	var subshellStack []byte
	tokenStart := -1
	hasTrailingSpace := false

	var vc VarContext
	inVar := false
	expectVarStart := false
	var varPartial strings.Builder

	resetVar := func() {
		inVar = false
		expectVarStart = false
		vc = VarContext{}
		varPartial.Reset()
	}

	n := len(s)
	for i := 0; i < n; {
		c := s[i]

		if escaped {
			if tokenStart == -1 {
				tokenStart = i
			}
			current.WriteByte(c)
			resetVar()
			escaped = false
			i++
			continue
		}

		if c == '\\' && !inSingleQuote {
			if tokenStart == -1 {
				tokenStart = i
			}
			resetVar()
			escaped = true
			i++
			continue
		}

		// single-quote toggle
		if c == '\'' && !inDoubleQuote && len(subshellStack) == 0 {
			if tokenStart == -1 {
				tokenStart = i
			}
			resetVar()
			inSingleQuote = !inSingleQuote
			i++
			continue
		}

		if inSingleQuote {
			if tokenStart == -1 {
				tokenStart = i
			}
			resetVar()
			current.WriteByte(c)
			i++
			continue
		}

		// double-quote toggle
		if c == '"' && len(subshellStack) == 0 {
			if tokenStart == -1 {
				tokenStart = i
			}
			resetVar()
			inDoubleQuote = !inDoubleQuote
			i++
			continue
		}

		// backtick subshell
		if c == '`' && !inSingleQuote {
			if tokenStart == -1 {
				tokenStart = i
			}
			resetVar()
			if len(subshellStack) > 0 && subshellStack[len(subshellStack)-1] == '`' {
				subshellStack = subshellStack[:len(subshellStack)-1]
			} else {
				subshellStack = append(subshellStack, '`')
			}
			current.WriteByte('`')
			i++
			continue
		}

		// arithmetic expansion $((...))
		if c == '$' && i+2 < n && s[i+1] == '(' && s[i+2] == '(' && !inSingleQuote {
			if tokenStart == -1 {
				tokenStart = i
			}
			resetVar()
			arithDepth++
			current.WriteString("$((")
			i += 3
			continue
		}
		if c == ')' && i+1 < n && s[i+1] == ')' && arithDepth > 0 {
			resetVar()
			arithDepth--
			current.WriteString("))")
			i += 2
			continue
		}
		if arithDepth > 0 {
			resetVar()
			current.WriteByte(c)
			i++
			continue
		}

		// $(, <(, >( subshell
		if (c == '$' || c == '<' || c == '>') && i+1 < n && s[i+1] == '(' && !inSingleQuote {
			if tokenStart == -1 {
				tokenStart = i
			}
			resetVar()
			subshellStack = append(subshellStack, '(')
			current.WriteByte(c)
			current.WriteByte('(')
			i += 2
			continue
		}

		// ) closes innermost subshell
		if c == ')' && len(subshellStack) > 0 && subshellStack[len(subshellStack)-1] == '(' {
			resetVar()
			subshellStack = subshellStack[:len(subshellStack)-1]
			current.WriteByte(c)
			i++
			continue
		}

		// space splits tokens only at top level
		if c == ' ' && !inSingleQuote && !inDoubleQuote && len(subshellStack) == 0 {
			resetVar()
			if tokenStart != -1 {
				tokens = append(tokens, Token{
					Value: current.String(),
					Raw:   s[tokenStart:i],
					Start: tokenStart,
					End:   i,
				})
				current.Reset()
				tokenStart = -1
			}
			hasTrailingSpace = true
			i++
			continue
		}

		hasTrailingSpace = false
		if tokenStart == -1 {
			tokenStart = i
		}
		current.WriteByte(c)

		if len(subshellStack) == 0 {
			wasExpectVarStart := expectVarStart
			if expectVarStart {
				if c == '{' && allowBraced && !vc.Braced {
					vc.Braced = true
				} else if isIdentStart(c) {
					expectVarStart = false
					varPartial.WriteByte(c)
				} else {
					resetVar()
				}
			} else if inVar {
				if isIdentPart(c) {
					varPartial.WriteByte(c)
				} else {
					resetVar()
				}
			}

			// track the latest valid $var / ${var candidate before cursor
			if !inVar && c == '$' && !wasExpectVarStart {
				inVar = true
				expectVarStart = true
				vc = VarContext{
					Active:    true,
					DollarPos: i,
				}
				varPartial.Reset()
			}
		} else {
			resetVar()
		}

		i++
	}

	if tokenStart != -1 {
		tokens = append(tokens, Token{
			Value: current.String(),
			Raw:   s[tokenStart:],
			Start: tokenStart,
			End:   len(s),
		})
	} else if hasTrailingSpace {
		tokens = append(tokens, Token{
			Value: "",
			Raw:   "",
			Start: len(s),
			End:   len(s),
		})
	}

	if len(tokens) == 0 {
		tokens = append(tokens, Token{
			Value: "",
			Raw:   "",
			Start: len(s),
			End:   len(s),
		})
	}

	if inVar {
		vc.Partial = varPartial.String()
	} else {
		vc = VarContext{}
	}

	return tokens, vc
}

// Tokenize parses the input string into shell-like tokens handling quotes
func Tokenize(s string) []string {
	toks := TokenizeWithSpans(s)
	res := make([]string, len(toks))
	for i, t := range toks {
		res[i] = t.Value
	}
	return res
}

// HasPrefix checks if s starts with prefix using case-insensitive matching
func HasPrefix(s, prefix string) bool {
	if len(prefix) > len(s) {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		a, b := s[i], prefix[i]
		if a >= 'A' && a <= 'Z' {
			a += 32
		}
		if b >= 'A' && b <= 'Z' {
			b += 32
		}
		if a != b {
			return false
		}
	}
	return true
}

// CI = case insensitive
func HasPrefixCI(s, prefix string) bool {
	return HasPrefix(s, prefix)
}
