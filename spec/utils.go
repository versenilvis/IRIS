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

type Statement struct {
	Tokens     []Token
	InPipeline bool
}

// TokenizeWithSpans parses the input string into tokens while preserving raw quote bounds.
// Subshells ($(), ``, <(), >()) are treated as single opaque tokens at top-level.
func TokenizeWithSpans(s string) []Token {
	toks, _ := TokenizeWithVarState(s, true)
	return toks
}

// TokenizeWithVarState tokenizes s and tracks whether cursor sits inside a $VAR or ${VAR} expansion
func TokenizeWithVarState(s string, allowBraced bool) ([]Token, VarContext) {
	stmts, vc, _ := tokenizeCore(s, allowBraced, false)
	if len(stmts) == 0 {
		return []Token{{Value: "", Raw: "", Start: 0, End: 0}}, vc
	}
	return stmts[0].Tokens, vc
}

func SplitStatements(s string) []Statement {
	stmts, _, _ := tokenizeCore(s, true, true)
	return stmts
}

func NeedsLineContinuation(s string) bool {
	_, _, needsCont := tokenizeCore(s, true, true)
	return needsCont
}

func tokenizeCore(s string, allowBraced bool, splitStmts bool) ([]Statement, VarContext, bool) {
	if s == "" {
		return []Statement{{Tokens: []Token{{Value: "", Raw: "", Start: 0, End: 0}}}}, VarContext{}, false
	}

	var stmts []Statement
	var tokens []Token
	var current strings.Builder
	inSingleQuote := false
	inDoubleQuote := false
	singleQuoteDepth := -1
	doubleQuoteDepth := -1
	escaped := false
	arithDepth := 0
	var subshellStack []byte
	tokenStart := -1
	hasTrailingSpace := false
	curInPipe := false
	trailingLogicalOp := false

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

	flushToken := func(endPos int) {
		if tokenStart != -1 {
			tokens = append(tokens, Token{
				Value: current.String(),
				Raw:   s[tokenStart:endPos],
				Start: tokenStart,
				End:   endPos,
			})
			current.Reset()
			tokenStart = -1
		}
	}

	flushStmt := func(endPos int, markPipe bool) {
		flushToken(endPos)
		stmts = append(stmts, Statement{
			Tokens:     tokens,
			InPipeline: curInPipe || markPipe,
		})
		tokens = nil
		hasTrailingSpace = false
	}

	n := len(s)
	for i := 0; i < n; {
		c := s[i]

		if escaped {
			// backslash immediately before newline continues the shell line without ending statement
			if c == '\n' {
				escaped = false
				i++
				continue
			}
			if c == '\r' && i+1 < n && s[i+1] == '\n' {
				escaped = false
				i += 2
				continue
			}
			if tokenStart == -1 {
				tokenStart = i
			}
			trailingLogicalOp = false
			current.WriteByte(c)
			resetVar()
			escaped = false
			i++
			continue
		}

		if c == '\\' && !inSingleQuote {
			isLineCont := i+1 < n && (s[i+1] == '\n' || (s[i+1] == '\r' && i+2 < n && s[i+2] == '\n'))
			if !isLineCont {
				if tokenStart == -1 {
					tokenStart = i
				}
				trailingLogicalOp = false
			}
			resetVar()
			escaped = true
			i++
			continue
		}

		// track single-quote toggles respecting enclosing subshell depth
		if c == '\'' && !inDoubleQuote && (!inSingleQuote || len(subshellStack) <= singleQuoteDepth) {
			if tokenStart == -1 {
				tokenStart = i
			}
			trailingLogicalOp = false
			resetVar()
			if inSingleQuote {
				inSingleQuote = false
				singleQuoteDepth = -1
			} else {
				inSingleQuote = true
				singleQuoteDepth = len(subshellStack)
			}
			if len(subshellStack) > 0 {
				current.WriteByte(c)
			}
			i++
			continue
		}

		if inSingleQuote {
			if tokenStart == -1 {
				tokenStart = i
			}
			trailingLogicalOp = false
			resetVar()
			current.WriteByte(c)
			i++
			continue
		}

		if c == '"' && (!inDoubleQuote || len(subshellStack) <= doubleQuoteDepth) {
			if tokenStart == -1 {
				tokenStart = i
			}
			trailingLogicalOp = false
			resetVar()
			if inDoubleQuote {
				inDoubleQuote = false
				doubleQuoteDepth = -1
			} else {
				inDoubleQuote = true
				doubleQuoteDepth = len(subshellStack)
			}
			if len(subshellStack) > 0 {
				current.WriteByte(c)
			}
			i++
			continue
		}

		if c == '`' {
			if tokenStart == -1 {
				tokenStart = i
			}
			trailingLogicalOp = false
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
		if c == '$' && i+2 < n && s[i+1] == '(' && s[i+2] == '(' {
			if tokenStart == -1 {
				tokenStart = i
			}
			trailingLogicalOp = false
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

		// $(, <(, >( subshell (and standalone '(' subshell group when splitting statements)
		if ((c == '$' || c == '<' || c == '>') && i+1 < n && s[i+1] == '(') || (splitStmts && !inDoubleQuote && c == '(') {
			if tokenStart == -1 {
				tokenStart = i
			}
			trailingLogicalOp = false
			resetVar()
			subshellStack = append(subshellStack, '(')
			if c == '(' {
				current.WriteByte('(')
				i++
			} else {
				current.WriteByte(c)
				current.WriteByte('(')
				i += 2
			}
			continue
		}

		if c == ')' && len(subshellStack) > 0 && subshellStack[len(subshellStack)-1] == '(' {
			resetVar()
			subshellStack = subshellStack[:len(subshellStack)-1]
			current.WriteByte(c)
			i++
			continue
		}

		if splitStmts && !inDoubleQuote && len(subshellStack) == 0 && arithDepth == 0 {
			if c == '#' && tokenStart == -1 {
				resetVar()
				for i < n && s[i] != '\n' {
					i++
				}
				continue
			}
			if c == ';' || c == '\n' {
				resetVar()
				trailingLogicalOp = false
				flushStmt(i, false)
				curInPipe = false
				i++
				continue
			}
			if c == '|' {
				resetVar()
				trailingLogicalOp = true
				if i+1 < n && s[i+1] == '|' {
					flushStmt(i, false)
					curInPipe = false
					i += 2
				} else {
					flushStmt(i, true)
					curInPipe = true
					i++
				}
				continue
			}
			if c == '&' {
				if i+1 < n && s[i+1] == '&' {
					resetVar()
					trailingLogicalOp = true
					flushStmt(i, false)
					curInPipe = false
					i += 2
					continue
				}
				// standalone '&' runs a background subshell, whereas >& / <& / &> are redirections
				prevRedir := tokenStart != -1 && (strings.HasSuffix(current.String(), ">") || strings.HasSuffix(current.String(), "<"))
				nextRedir := i+1 < n && s[i+1] == '>'
				if !prevRedir && !nextRedir {
					resetVar()
					trailingLogicalOp = false
					flushStmt(i, true)
					curInPipe = false
					i++
					continue
				}
			}
		}

		// space or tab splits tokens only at top level
		if (c == ' ' || c == '\t' || (!splitStmts && c == '\n')) && !inSingleQuote && !inDoubleQuote && len(subshellStack) == 0 {
			resetVar()
			if tokenStart != -1 {
				flushToken(i)
				hasTrailingSpace = true
			} else if !splitStmts {
				hasTrailingSpace = true
			}
			i++
			continue
		}

		hasTrailingSpace = false
		trailingLogicalOp = false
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
		flushToken(len(s))
	} else if !splitStmts && hasTrailingSpace {
		tokens = append(tokens, Token{
			Value: "",
			Raw:   "",
			Start: len(s),
			End:   len(s),
		})
	}

	if !splitStmts && len(tokens) == 0 {
		tokens = append(tokens, Token{
			Value: "",
			Raw:   "",
			Start: len(s),
			End:   len(s),
		})
	}

	if splitStmts {
		if len(tokens) > 0 || len(stmts) == 0 {
			stmts = append(stmts, Statement{
				Tokens:     tokens,
				InPipeline: curInPipe,
			})
		}
	} else {
		stmts = []Statement{{Tokens: tokens}}
	}

	if inVar {
		vc.Partial = varPartial.String()
	} else {
		vc = VarContext{}
	}

	needsCont := escaped || inSingleQuote || inDoubleQuote || arithDepth > 0 || len(subshellStack) > 0 || trailingLogicalOp
	return stmts, vc, needsCont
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
