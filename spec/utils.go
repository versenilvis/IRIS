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

// TokenizeWithSpans parses the input string into tokens while preserving raw quote bounds.
// $(…) and backtick blocks are treated as a single opaque token (not split on spaces inside).
func TokenizeWithSpans(s string) []Token {
	if s == "" {
		return []Token{{Value: "", Raw: "", Start: 0, End: 0}}
	}

	var tokens []Token
	var current strings.Builder // unquoted value (quotes stripped, like original)
	inSingleQuote := false
	inDoubleQuote := false
	escaped := false
	subshellDepth := 0
	inBacktick := false
	tokenStart := -1
	hasTrailingSpace := false

	n := len(s)
	for i := 0; i < n; {
		c := s[i]

		if escaped {
			if tokenStart == -1 {
				tokenStart = i
			}
			current.WriteByte(c)
			escaped = false
			i++
			continue
		}

		if c == '\\' && !inSingleQuote {
			if tokenStart == -1 {
				tokenStart = i
			}
			escaped = true
			i++
			continue
		}

		// single-quote toggle — chars inside go to value as-is; quote char itself is stripped from Value
		if c == '\'' && !inDoubleQuote && subshellDepth == 0 && !inBacktick {
			if tokenStart == -1 {
				tokenStart = i
			}
			inSingleQuote = !inSingleQuote
			// don't write quote char to current (Value strips quotes)
			i++
			continue
		}

		if inSingleQuote {
			if tokenStart == -1 {
				tokenStart = i
			}
			current.WriteByte(c)
			i++
			continue
		}

		// double-quote toggle — strip the quote char from Value
		if c == '"' && subshellDepth == 0 && !inBacktick {
			if tokenStart == -1 {
				tokenStart = i
			}
			inDoubleQuote = !inDoubleQuote
			// don't write to current
			i++
			continue
		}

		// backtick: opaque block, include the backtick in Value (it's a subshell marker not a quote)
		if c == '`' && subshellDepth == 0 {
			if tokenStart == -1 {
				tokenStart = i
			}
			inBacktick = !inBacktick
			current.WriteByte(c)
			i++
			continue
		}

		if inBacktick {
			if tokenStart == -1 {
				tokenStart = i
			}
			current.WriteByte(c)
			i++
			continue
		}

		// $( opens a subshell — not inside single-quote
		if c == '$' && i+1 < n && s[i+1] == '(' && !inSingleQuote {
			if tokenStart == -1 {
				tokenStart = i
			}
			subshellDepth++
			current.WriteByte('$')
			current.WriteByte('(')
			i += 2
			continue
		}

		// ) closes innermost subshell
		if c == ')' && subshellDepth > 0 {
			subshellDepth--
			current.WriteByte(c)
			i++
			continue
		}

		// space splits tokens only at top level
		if c == ' ' && !inSingleQuote && !inDoubleQuote && subshellDepth == 0 {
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

	return tokens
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
