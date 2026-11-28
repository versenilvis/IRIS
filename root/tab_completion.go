package root

import (
	"strings"

	"github.com/versenilvis/iris/spec"
)

func applyTabCompletion(naiveBuffer string, cursorOffset int, selected spec.Suggestion, mode string) (string, int, string) {
	if mode != "spec" {
		return selected.Cmd, 0, ""
	}

	var tail string
	var bufBefore string
	runes := []rune(naiveBuffer)
	if cursorOffset > 0 && cursorOffset <= len(runes) {
		split := len(runes) - cursorOffset
		tail = string(runes[split:])
		bufBefore = string(runes[:split])
	} else {
		bufBefore = naiveBuffer
	}

	pctx := spec.ParseContext(bufBefore, -1)
	inBracedVar := pctx.Var.Active && pctx.Var.Braced

	var body string
	if tail != "" && strings.HasSuffix(selected.Cmd, tail) {
		body = strings.TrimRight(strings.TrimSuffix(selected.Cmd, tail), " \t")
	} else {
		body = strings.TrimRight(selected.Cmd, " \t")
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

	if tail != "" {
		return newBuffer, len([]rune(tail)), tail
	}
	return newBuffer, 0, ""
}
