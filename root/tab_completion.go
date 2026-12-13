package root

import (
	"strings"

	"github.com/versenilvis/iris/spec"
)

// sanitizePTYText strips CR/LF, ESC, C0 controls, and DEL so completion text cannot inject keystrokes
func sanitizePTYText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c == 0x7f {
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func joinMultilineCommand(pending, line string) string {
	if pending == "" {
		return line
	}
	if line == "" {
		return pending
	}
	// zsh ZLE multi-line $BUFFER already contains earlier lines on redraw
	if strings.HasPrefix(line, pending+"\n") || line == pending {
		return line
	}
	return pending + "\n" + line
}

func applyTabCompletion(naiveBuffer string, cursorOffset int, selected spec.Suggestion, mode string) (string, int, string) {
	if mode == "history" {
		return historyText(selected.Cmd), 0, ""
	}
	safeCmd := sanitizePTYText(selected.Cmd)
	if mode != "spec" {
		return safeCmd, 0, ""
	}

	var tail string
	var bufBefore string
	runes := []rune(naiveBuffer)
	if cursorOffset > 0 && cursorOffset <= len(runes) {
		split := len(runes) - cursorOffset
		tail = sanitizePTYText(string(runes[split:]))
		bufBefore = string(runes[:split])
	} else {
		bufBefore = naiveBuffer
	}

	pctx := spec.ParseContext(bufBefore, -1)
	inBracedVar := pctx.Var.Active && pctx.Var.Braced

	var body string
	if tail != "" && strings.HasSuffix(safeCmd, tail) {
		body = strings.TrimRight(strings.TrimSuffix(safeCmd, tail), " \t")
	} else {
		body = strings.TrimRight(safeCmd, " \t")
	}

	noSpace := selected.NoSpace ||
		strings.HasSuffix(body, "/") ||
		strings.HasSuffix(body, "\\") ||
		tail != "" ||
		pctx.InQuote ||
		inBracedVar

	var newBuffer string
	if tail != "" {
		newBuffer = body + tail
	} else if noSpace {
		newBuffer = body
	} else {
		newBuffer = body + " "
	}

	newBuffer = sanitizePTYText(newBuffer)
	if tail != "" {
		return newBuffer, len([]rune(tail)), tail
	}
	return newBuffer, 0, ""
}
