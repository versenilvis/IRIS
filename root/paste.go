package root

import (
	"bytes"
	"strings"

	"github.com/versenilvis/iris/integration/shell"
)

const (
	pasteStart = "\x1b[200~"
	pasteEnd   = "\x1b[201~"
)

func pasteMode(carry, chunk []byte) (bool, bool) {
	if on, found := lastPasteMode(chunk); found {
		return on, true
	}
	var boundary [2 * altScreenCarryLen]byte
	n := copy(boundary[:], carry)
	n += copy(boundary[n:], chunk[:min(len(chunk), altScreenCarryLen)])
	return lastPasteMode(boundary[:n])
}

func lastPasteMode(chunk []byte) (bool, bool) {
	on := bytes.LastIndex(chunk, []byte("\x1b[?2004h"))
	off := bytes.LastIndex(chunk, []byte("\x1b[?2004l"))
	return on > off, on >= 0 || off >= 0
}

func historyText(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x20 && s[i] != 0x7f {
			continue
		}
		// Keep layout, but never let a history entry end the paste or send editor shortcuts.
		return strings.Map(func(r rune) rune {
			switch r {
			case '\r':
				return '\n'
			case '\n', '\t':
				return r
			}
			if r < 0x20 || r == 0x7f {
				return -1
			}
			return r
		}, strings.ReplaceAll(s, "\r\n", "\n"))
	}
	return s
}

func replaceInput(name, previous, text string, offset int, pasteEnabled bool) []byte {
	multiline := strings.ContainsAny(text, "\n\t")
	// Without bracketed paste a newline would execute a preview.
	if multiline && !pasteEnabled {
		return nil
	}
	out := shell.ReplaceLine(nil, offset)
	// Readline kills the whole paste. Fish kills the line and its separator separately.
	kills := strings.Count(previous, "\n")
	switch name {
	case "bash":
		kills = 0
	case "fish":
		kills *= 2
	}
	for range kills {
		out = append(out, 0x15)
	}
	if multiline {
		out = append(out, pasteStart...)
		out = append(out, text...)
		return append(out, pasteEnd...)
	}
	return append(out, text...)
}
