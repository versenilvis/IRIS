package spec

import (
	"strings"

	"github.com/versenilvis/iris/integration/shell"
)

type segmentKind int

const (
	segRoot segmentKind = iota
	segPipeRHS
	segChainRHS // && or || or ;
	segSubshell // cursor inside open $(, ``, <(, >(
)

type activeContext struct {
	kind          segmentKind
	segment       string
	outerPrefix   string
	subshellDepth int
}

type ParsedContext struct {
	Command       string
	Args          []string
	ArgIndex      int
	InQuote       bool
	QuoteChar     byte
	InSubshell    bool
	SubshellDepth int
	InHeredoc     bool
	Var           VarContext
	LeadingText   string
	RestSegment   string
}

type wrapperRule struct {
	flagsWithArg    map[string]bool
	allowsEnvAssign bool
}

var knownWrappers = map[string]wrapperRule{
	"sudo": {
		flagsWithArg: map[string]bool{
			"-u": true, "--user": true,
			"-g": true, "--group": true,
			"-p": true, "--prompt": true,
			"-C": true, "--close-from": true,
			"-h": true, "--host": true,
			"-r": true, "--role": true,
			"-t": true, "--type": true,
			"-U": true, "--other-user": true,
			"-D": true, "--chdir": true,
		},
		allowsEnvAssign: true,
	},
	"doas": {
		flagsWithArg: map[string]bool{
			"-u": true,
			"-C": true,
		},
	},
	"env": {
		flagsWithArg: map[string]bool{
			"-u": true, "--unset": true,
			"-C": true, "--chdir": true,
			"-S": true, "--split-string": true,
		},
		allowsEnvAssign: true,
	},
	"xargs": {
		flagsWithArg: map[string]bool{
			"-I": true, "-n": true, "--max-args": true,
			"-s": true, "--max-chars": true,
			"-L": true, "--max-lines": true,
			"-d": true, "--delimiter": true,
			"-E": true, "-eof": true,
			"-a": true, "--arg-file": true,
			"-P": true, "--max-procs": true,
		},
	},
	"time": {
		flagsWithArg: map[string]bool{
			"-o": true, "--output": true,
			"-f": true, "--format": true,
		},
	},
	"watch": {
		flagsWithArg: map[string]bool{
			"-n": true, "--interval": true,
			"-d": true, "--differences": true,
		},
	},
	"nohup": {
		flagsWithArg: map[string]bool{},
	},
	"nice": {
		flagsWithArg: map[string]bool{
			"-n": true, "--adjustment": true,
		},
	},
	"ionice": {
		flagsWithArg: map[string]bool{
			"-c": true, "--class": true,
			"-n": true, "--classdata": true,
			"-p": true, "--pid": true,
		},
	},
}

var genericWrappers = map[string]bool{
	"chroot":      true,
	"exec":        true,
	"strace":      true,
	"valgrind":    true,
	"ltrace":      true,
	"systemd-run": true,
	"mywrapper":   true,
}

func isIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}

func isEnvAssign(s string) bool {
	idx := strings.IndexByte(s, '=')
	if idx <= 0 {
		return false
	}
	name := s[:idx]
	for i := 0; i < len(name); i++ {
		c := name[i]
		if i == 0 {
			if !isIdentStart(c) {
				return false
			}
		} else if !isIdentPart(c) {
			return false
		}
	}
	return true
}

func isHeredocOp(s string) bool {
	return strings.HasPrefix(s, "<<-") || (strings.HasPrefix(s, "<<") && !strings.HasPrefix(s, "<<<"))
}

func extractActiveContext(input string) activeContext {
	type sepInfo struct {
		kind        segmentKind
		afterIndex  int
		outerPrefix string
	}

	var lastSep *sepInfo
	inSingleQuote := false
	inDoubleQuote := false
	singleQuoteDepth := -1
	doubleQuoteDepth := -1
	escaped := false
	arithDepth := 0

	var subshellStack []byte
	var subshellPosStack []int

	n := len(input)
	for i := 0; i < n; {
		c := input[i]

		if escaped {
			escaped = false
			i++
			continue
		}

		if c == '\\' && !inSingleQuote {
			escaped = true
			i++
			continue
		}

		if c == '\'' && !inDoubleQuote {
			if inSingleQuote {
				inSingleQuote = false
				singleQuoteDepth = -1
			} else {
				inSingleQuote = true
				singleQuoteDepth = len(subshellStack)
			}
			i++
			continue
		}

		if inSingleQuote {
			i++
			continue
		}

		if c == '"' {
			if inDoubleQuote {
				inDoubleQuote = false
				doubleQuoteDepth = -1
			} else {
				inDoubleQuote = true
				doubleQuoteDepth = len(subshellStack)
			}
			i++
			continue
		}

		// arithmetic expansion $((...)) is not a subshell command
		if c == '$' && i+2 < n && input[i+1] == '(' && input[i+2] == '(' {
			arithDepth++
			i += 3
			continue
		}
		if c == ')' && i+1 < n && input[i+1] == ')' && arithDepth > 0 {
			arithDepth--
			i += 2
			continue
		}
		if arithDepth > 0 {
			i++
			continue
		}

		if c == '`' && !inSingleQuote {
			if len(subshellStack) > 0 && subshellStack[len(subshellStack)-1] == '`' {
				subshellStack = subshellStack[:len(subshellStack)-1]
				subshellPosStack = subshellPosStack[:len(subshellPosStack)-1]
			} else {
				subshellStack = append(subshellStack, '`')
				subshellPosStack = append(subshellPosStack, i+1)
			}
			i++
			continue
		}

		if (c == '$' || c == '<' || c == '>') && i+1 < n && input[i+1] == '(' {
			subshellStack = append(subshellStack, '(')
			subshellPosStack = append(subshellPosStack, i+2)
			i += 2
			continue
		}

		if c == ')' && len(subshellStack) > 0 && subshellStack[len(subshellStack)-1] == '(' {
			quoteProtects := (inSingleQuote && len(subshellStack) <= singleQuoteDepth) ||
				(inDoubleQuote && len(subshellStack) <= doubleQuoteDepth)
			if !quoteProtects {
				subshellStack = subshellStack[:len(subshellStack)-1]
				subshellPosStack = subshellPosStack[:len(subshellPosStack)-1]
				i++
				continue
			}
		}

		if !inSingleQuote && !inDoubleQuote && len(subshellStack) == 0 {
			if c == '|' {
				if i+1 < n && input[i+1] == '|' {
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

	if len(subshellStack) > 0 {
		openMarkerEnd := subshellPosStack[len(subshellPosStack)-1]
		return activeContext{
			kind:          segSubshell,
			segment:       input[openMarkerEnd:],
			outerPrefix:   input[:openMarkerEnd],
			subshellDepth: len(subshellStack),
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

// ParseContext parses input up to cursorPos into an actionable command context
func ParseContext(input string, cursorPos int) ParsedContext {
	if cursorPos < 0 || cursorPos > len(input) {
		cursorPos = len(input)
	}

	inSingleQuote := false
	inDoubleQuote := false
	escaped := false
	var quoteChar byte

	for i := 0; i < cursorPos; i++ {
		c := input[i]
		if escaped {
			escaped = false
			continue
		}
		if c == '\\' && !inSingleQuote {
			escaped = true
			continue
		}
		if c == '\'' && !inDoubleQuote {
			inSingleQuote = !inSingleQuote
			continue
		}
		if inSingleQuote {
			continue
		}
		if c == '"' {
			inDoubleQuote = !inDoubleQuote
			continue
		}
	}

	inQuote := inSingleQuote || inDoubleQuote
	if inSingleQuote {
		quoteChar = '\''
	} else if inDoubleQuote {
		quoteChar = '"'
	}

	activeCtx := extractActiveContext(input[:cursorPos])
	inSubshell := activeCtx.kind == segSubshell
	subshellDepth := activeCtx.subshellDepth
	segment := activeCtx.segment
	outerPrefix := activeCtx.outerPrefix

	curShell := shell.GetCurrent()
	allowBraced := curShell == nil || curShell.GetName() != "fish"
	tokens, varCtx := TokenizeWithVarState(segment, allowBraced)
	if varCtx.Active {
		varCtx.DollarPos += len(outerPrefix)
	}

	heredocIdx := -1
	for i, tok := range tokens {
		if isHeredocOp(tok.Value) {
			heredocIdx = i
			break
		}
	}

	inHeredoc := heredocIdx != -1
	if inHeredoc {
		cmd := ""
		if heredocIdx > 0 {
			cmd = tokens[0].Value
		}
		argIndex := 0
		if len(tokens) > 0 {
			argIndex = len(tokens) - 1
		}
		return ParsedContext{
			Command:       cmd,
			ArgIndex:      argIndex,
			InQuote:       inQuote,
			QuoteChar:     quoteChar,
			InSubshell:    inSubshell,
			SubshellDepth: subshellDepth,
			InHeredoc:     true,
			LeadingText:   outerPrefix,
			RestSegment:   segment,
		}
	}

	cmdIdx := 0
	for cmdIdx < len(tokens) && isEnvAssign(tokens[cmdIdx].Value) {
		cmdIdx++
	}

	if cmdIdx < len(tokens) {
		cmdName := tokens[cmdIdx].Value
		if rule, ok := knownWrappers[cmdName]; ok {
			wrapIdx := cmdIdx + 1
			hasMoreArgs := false
			for wrapIdx < len(tokens) {
				tok := tokens[wrapIdx].Value
				if rule.allowsEnvAssign && isEnvAssign(tok) {
					wrapIdx++
					continue
				}
				if tok == "--" {
					wrapIdx++
					hasMoreArgs = true
					break
				}
				if strings.HasPrefix(tok, "-") {
					if strings.Contains(tok, "=") {
						wrapIdx++
					} else if rule.flagsWithArg[tok] {
						wrapIdx += 2
					} else {
						wrapIdx++
					}
					continue
				}
				hasMoreArgs = true
				break
			}

			if hasMoreArgs && wrapIdx < len(tokens) {
				cmdIdx = wrapIdx
			}
		} else if genericWrappers[cmdName] {
			wrapIdx := cmdIdx + 1
			hasMoreArgs := false
			for wrapIdx < len(tokens) {
				tok := tokens[wrapIdx].Value
				if tok == "--" {
					wrapIdx++
					hasMoreArgs = true
					break
				}
				if strings.HasPrefix(tok, "-") {
					wrapIdx++
					continue
				}
				hasMoreArgs = true
				break
			}
			if hasMoreArgs && wrapIdx < len(tokens) {
				cmdIdx = wrapIdx
			}
		}
	}

	var cmd string
	var realTokens []Token
	if cmdIdx < len(tokens) {
		cmd = tokens[cmdIdx].Value
		realTokens = tokens[cmdIdx:]
	}

	argIndex := 0
	if len(realTokens) > 0 {
		argIndex = len(realTokens) - 1
	}

	leadingText := outerPrefix
	restSegment := segment
	if len(realTokens) > 0 && cmdIdx > 0 {
		startByte := realTokens[0].Start
		if startByte <= len(segment) {
			leadingText += segment[:startByte]
			restSegment = segment[startByte:]
		}
	}

	var args []string
	if len(realTokens) > 1 {
		args = make([]string, len(realTokens)-1)
		for i, rt := range realTokens[1:] {
			args[i] = rt.Value
		}
	}

	return ParsedContext{
		Command:       cmd,
		Args:          args,
		ArgIndex:      argIndex,
		InQuote:       inQuote,
		QuoteChar:     quoteChar,
		InSubshell:    inSubshell,
		SubshellDepth: subshellDepth,
		InHeredoc:     inHeredoc,
		Var:           varCtx,
		LeadingText:   leadingText,
		RestSegment:   restSegment,
	}
}
