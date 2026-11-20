package spec

type segmentKind int

const (
	segRoot     segmentKind = iota
	segPipeRHS
	segChainRHS // && or || or ;
	segSubshell // cursor inside open $( or backtick
)

type activeContext struct {
	kind        segmentKind
	segment     string
	outerPrefix string
}

// extractActiveContext scans input left-to-right tracking quote/subshell depth
// and returns the rightmost active command segment for completion
func extractActiveContext(input string) activeContext {
	type sepInfo struct {
		kind        segmentKind
		afterIndex  int // index in input right after the separator
		outerPrefix string
	}

	var lastSep *sepInfo

	inSingleQuote := false
	inDoubleQuote := false
	subshellDepth := 0
	inBacktick := false

	// track the opening position of the innermost open subshell/backtick at depth 0
	openMarkerEnd := -1 // index right after $( or `

	n := len(input)
	for i := 0; i < n; {
		c := input[i]

		// single-quote: nothing special inside
		if c == '\'' && !inDoubleQuote && subshellDepth == 0 && !inBacktick {
			if inSingleQuote {
				inSingleQuote = false
				i++
				continue
			}
			inSingleQuote = true
			i++
			continue
		}

		if inSingleQuote {
			i++
			continue
		}

		// double-quote toggle (not inside single-quote)
		if c == '"' && !inDoubleQuote && subshellDepth == 0 && !inBacktick {
			inDoubleQuote = true
			i++
			continue
		}
		if c == '"' && inDoubleQuote && subshellDepth == 0 {
			inDoubleQuote = false
			i++
			continue
		}

		// backtick: only at depth 0, not in quotes
		if c == '`' && !inDoubleQuote && subshellDepth == 0 {
			if inBacktick {
				inBacktick = false
				openMarkerEnd = -1
			} else {
				inBacktick = true
				openMarkerEnd = i + 1
			}
			i++
			continue
		}

		// $( subshell open — works inside double-quotes too
		if c == '$' && i+1 < n && input[i+1] == '(' && !inSingleQuote {
			if subshellDepth == 0 && !inBacktick {
				openMarkerEnd = i + 2
			}
			subshellDepth++
			i += 2
			continue
		}

		// ) closes innermost subshell
		if c == ')' && subshellDepth > 0 {
			subshellDepth--
			if subshellDepth == 0 {
				openMarkerEnd = -1
			}
			i++
			continue
		}

		// separators only count at top level
		if !inSingleQuote && !inDoubleQuote && subshellDepth == 0 && !inBacktick {
			if c == '|' {
				if i+1 < n && input[i+1] == '|' {
					// || chain
					after := i + 2
					// skip leading space
					for after < n && input[after] == ' ' {
						after++
					}
					lastSep = &sepInfo{
						kind:        segChainRHS,
						afterIndex:  after,
						outerPrefix: input[:i+2] + " ",
					}
					i += 2
					continue
				}
				// single pipe
				after := i + 1
				for after < n && input[after] == ' ' {
					after++
				}
				lastSep = &sepInfo{
					kind:        segPipeRHS,
					afterIndex:  after,
					outerPrefix: input[:i+1] + " ",
				}
				i++
				continue
			}

			if c == '&' && i+1 < n && input[i+1] == '&' {
				after := i + 2
				for after < n && input[after] == ' ' {
					after++
				}
				lastSep = &sepInfo{
					kind:        segChainRHS,
					afterIndex:  after,
					outerPrefix: input[:i+2] + " ",
				}
				i += 2
				continue
			}

			if c == ';' {
				after := i + 1
				for after < n && input[after] == ' ' {
					after++
				}
				lastSep = &sepInfo{
					kind:        segChainRHS,
					afterIndex:  after,
					outerPrefix: input[:i+1] + " ",
				}
				i++
				continue
			}
		}

		i++
	}

	// cursor is inside an open subshell or backtick
	if subshellDepth > 0 || inBacktick {
		if openMarkerEnd == -1 {
			return activeContext{kind: segRoot, segment: input}
		}
		return activeContext{
			kind:        segSubshell,
			segment:     input[openMarkerEnd:],
			outerPrefix: input[:openMarkerEnd],
		}
	}

	if lastSep != nil {
		return activeContext{
			kind:        lastSep.kind,
			segment:     input[lastSep.afterIndex:],
			outerPrefix: lastSep.outerPrefix,
		}
	}

	return activeContext{kind: segRoot, segment: input}
}
