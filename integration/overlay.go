package integration

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/versenilvis/iris/internal/config"
	"github.com/versenilvis/iris/internal/logger"
	"github.com/versenilvis/iris/spec"
	"golang.org/x/term"
)

const (
	// defaultMaxItems is the fallback row count when ui.max-height is unset or
	// out of range.
	defaultMaxItems = 6
	// borderLines is the top and bottom border the box draws around its items.
	borderLines = 2
	// maxMenuItems is the largest ui.max-height accepted, mirroring the bound
	// config validation enforces.
	maxMenuItems = 50
)

// lastDrawnLines records the total height of the most recently drawn box, so a
// box that shrinks -- ui.max-height is hot-reloaded, and the terminal can get
// shorter -- is still fully erased. Clearing only the new, smaller height would
// leave the surplus rows on screen.
var lastDrawnLines atomic.Int32

// lastDrawnInputRows records how many rows the prompt plus the typed text
// wrapped onto when the box was last drawn. The box hangs off the cursor, so
// when that count changes the whole box moves with it and the terminal keeps
// whatever the new one no longer covers.
var lastDrawnInputRows atomic.Int32

// inputRows is how many rows past the first the prompt and typed text occupy.
func inputRows(totalCol int) int {
	w := termWidth()
	if w <= 0 {
		return 0
	}
	return totalCol / w
}

// menuItemRows is how many suggestion rows the overlay may show.
//
// ui.max-height counts suggestions, not the lines the box occupies: it is the
// number people compare against what they can see, and counting the border
// into it meant max-height = 6 drew 4 rows.
// It is still clamped to the terminal, since a box taller than the window
// can't be scrolled back into view and would push the prompt off screen.
func menuItemRows() int {
	rows := config.Get().UI.MaxHeight
	if rows < 1 || rows > maxMenuItems {
		rows = defaultMaxItems
	}

	if h := termHeight(); h > 0 {
		// Leave room for the border, the prompt itself, and one row of
		// breathing room.
		if avail := h - borderLines - 2; rows > avail {
			rows = avail
		}
	}

	if rows < 1 {
		rows = 1
	}
	return rows
}

// clearRows is the number of lines a clear must erase: whatever is on screen
// now, which may be taller than what the next draw will produce, plus the rows
// a box drawn against a wrapped input reached further down than the cursor
// sits today.
func clearRows() int {
	n := int(lastDrawnLines.Load())
	if want := menuItemRows() + borderLines; want > n {
		n = want
	}
	return n + int(lastDrawnInputRows.Load())
}

func ComputeCursorCol(data []byte) int {
	col := 0
	i := 0
	n := len(data)
	for i < n {
		b := data[i]
		if b == '\r' {
			col = 0
			i++
			continue
		}
		if b == '\b' || b == 0x7f {
			col--
			if col < 0 {
				col = 0
			}
			i++
			continue
		}
		if b == '\t' {
			col = (col + 8) &^ 7
			i++
			continue
		}
		if b == '\033' {
			if i+1 < n && data[i+1] == '[' {
				j := i + 2
				for j < n && data[j] >= 0x20 && data[j] <= 0x3F {
					j++
				}
				if j < n {
					cmd := data[j]
					paramsStr := string(data[i+2 : j])
					paramsStr = strings.TrimLeft(paramsStr, "?>=")
					parts := strings.Split(paramsStr, ";")
					getParam := func(idx, def int) int {
						if idx < len(parts) && parts[idx] != "" {
							if v, err := strconv.Atoi(parts[idx]); err == nil && v > 0 {
								return v
							}
						}
						return def
					}
					switch cmd {
					case 'C':
						col += getParam(0, 1)
					case 'D':
						col -= getParam(0, 1)
						if col < 0 {
							col = 0
						}
					case 'G':
						col = max(getParam(0, 1)-1, 0)
					}
					i = j + 1
					continue
				}
				break
			} else if i+1 < n && data[i+1] == ']' {
				j := i + 2
				for j < n {
					if data[j] == '\007' {
						j++
						break
					}
					if data[j] == '\033' && j+1 < n && data[j+1] == '\\' {
						j += 2
						break
					}
					j++
				}
				i = j
				continue
			} else if i+1 < n && (data[i+1] == 'P' || data[i+1] == 'X' || data[i+1] == '^' || data[i+1] == '_') {
				j := i + 2
				for j < n {
					if data[j] == '\033' && j+1 < n && data[j+1] == '\\' {
						j += 2
						break
					}
					j++
				}
				i = j
				continue
			} else if i+1 < n {
				i += 2
				continue
			} else {
				break
			}
		}
		if b < 0x20 {
			i++
			continue
		}
		if b < 0x7f {
			col++
			i++
			continue
		}
		r, size := utf8.DecodeRune(data[i:])
		w := lipgloss.Width(string(r))
		col += w
		i += size
	}
	return col
}

type Overlay struct {
	mu            sync.Mutex
	Visible       bool
	Items         []spec.Suggestion
	Cursor        int
	StartIdx      int
	LastGhostLen  int
	TypedQuery    string
	UserNavigated bool
	PromptLen     int
	// CursorAtEnd gates the erase that follows the input onto a new wrapped
	// row: it walks to the end-of-text column, which is only where the cursor
	// really is when nothing has moved it left.
	CursorAtEnd  bool
	cursorOffset int
	// anchorCol pins the box's column for as long as the user is walking the
	// list. Selecting an entry rewrites the line, so following the cursor makes
	// the box jump left and right under the entry being read.
	anchorCol int
	hasAnchor bool
	// ScreenLine is what iris believes the shell is currently displaying. It
	// trails TypedQuery while a rewrite is held back during navigation, and the
	// box is placed against this, not against the entry being highlighted.
	ScreenLine      string
	PredictedCmd    string
	shownPrediction string
}

func (o *Overlay) SetPrediction(cmd string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.PredictedCmd = cmd
	o.shownPrediction = ""
}

func (o *Overlay) ShownPrediction() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.shownPrediction
}

func (o *Overlay) GetPrediction() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.PredictedCmd
}

// SetScreenLine records that the shell's line now holds q.
func (o *Overlay) SetScreenLine(q string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.ScreenLine = q
}

func (o *Overlay) SetCursorAtEnd(v bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.CursorAtEnd = v
	if v {
		o.cursorOffset = 0
	}
}

func (o *Overlay) SetCursorOffset(offset int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.cursorOffset = max(offset, 0)
	o.CursorAtEnd = offset == 0
}

// Count explicit line breaks as a move to column zero on the next terminal row.
func inputPosition(prompt int, line string) int {
	if !strings.Contains(line, "\n") {
		return prompt + lipgloss.Width(line)
	}
	width := termWidth()
	pos := prompt
	for {
		part, rest, more := strings.Cut(line, "\n")
		pos += lipgloss.Width(part)
		if !more {
			return pos
		}
		pos = (pos/width + 1) * width
		line = rest
	}
}

func (o *Overlay) rowsBelowCursor() int {
	if o.cursorOffset == 0 {
		return 0
	}
	runes := []rune(o.ScreenLine)
	end := len(runes) - min(o.cursorOffset, len(runes))
	return inputRows(inputPosition(o.PromptLen, o.ScreenLine)) -
		inputRows(inputPosition(o.PromptLen, string(runes[:end])))
}

func (o *Overlay) SetPromptLen(l int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.PromptLen != l {
		logger.Debugf("SetPromptLen: %d -> %d", o.PromptLen, l)
		o.PromptLen = l
	}
}

func NewOverlay() *Overlay {
	return &Overlay{Visible: false, Cursor: 0, StartIdx: 0, CursorAtEnd: true}
}

func (o *Overlay) UpdateItems(items []spec.Suggestion) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.Items = items
	o.Visible = len(o.Items) > 0
	o.Cursor = 0
	o.StartIdx = 0
}

func (o *Overlay) IsVisible() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.Visible
}

func (o *Overlay) GetUserNavigated() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.UserNavigated
}

func (o *Overlay) SetUserNavigated(v bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.UserNavigated = v
}

func (o *Overlay) GetTypedQuery() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.TypedQuery
}

func (o *Overlay) SetTypedQuery(q string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.TypedQuery = q
	o.ScreenLine = q
}

func (o *Overlay) GetCurrentCmd() string {
	return o.GetCurrentSuggestion().Cmd
}

func (o *Overlay) GetCurrentSuggestion() spec.Suggestion {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.Items) > 0 && o.Cursor >= 0 && o.Cursor < len(o.Items) {
		return o.Items[o.Cursor]
	}
	return spec.Suggestion{}
}

func (o *Overlay) GetTopCmd() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.Items) > 0 {
		return o.Items[0].Cmd
	}
	return ""
}

func (o *Overlay) Show() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.UserNavigated = false
	o.Visible = true
}

func (o *Overlay) ResetCursor() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.Cursor = 0
}

func (o *Overlay) SetQueryAndItems(query string, items []spec.Suggestion) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.TypedQuery = query
	o.ScreenLine = query
	o.UserNavigated = false
	o.Items = items
	o.Visible = len(o.Items) > 0
	o.Cursor = 0
	o.StartIdx = 0
	o.hasAnchor = false
}

func (o *Overlay) InjectAISuggestion(sugg spec.Suggestion) bool {
	o.mu.Lock()
	defer o.mu.Unlock()

	if o.TypedQuery == "" {
		return false
	}
	if o.UserNavigated {
		return false
	}

	var currentConf int
	if len(o.Items) > 0 {
		currentConf = o.Items[0].Confidence
		if currentConf == 0 {
			if o.Items[0].Source == "history" {
				currentConf = 70
			} else {
				currentConf = 50
			}
		}
	}

	if !strings.HasPrefix(strings.ToLower(sugg.Cmd), strings.ToLower(o.TypedQuery)) {
		return false
	}
	if sugg.Confidence <= currentConf && len(o.Items) > 0 {
		return false
	}

	if len(o.Items) == 0 {
		o.Items = []spec.Suggestion{sugg}
	} else if strings.EqualFold(o.Items[0].Cmd, sugg.Cmd) {
		if o.Visible && o.Items[0].Confidence == sugg.Confidence {
			return false
		}
		o.Items[0] = sugg
	} else {
		o.Items = append([]spec.Suggestion{sugg}, o.Items...)
		if len(o.Items) > 100 {
			o.Items = o.Items[:100]
		}
	}
	o.Visible = true
	o.Cursor = 0
	o.StartIdx = 0
	return true
}

func (o *Overlay) ClearGhostLen() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	l := o.LastGhostLen
	o.LastGhostLen = 0
	o.shownPrediction = ""
	return l
}

func (o *Overlay) MoveCursor(dir string) (moved bool, selectedCmd string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.Visible || len(o.Items) == 0 {
		return false, ""
	}
	o.UserNavigated = true
	oldCursor := o.Cursor
	if dir == "up" {
		o.Cursor--
		if o.Cursor < 0 {
			o.Cursor = 0
		}
	} else {
		o.Cursor++
		if o.Cursor >= len(o.Items) {
			o.Cursor = len(o.Items) - 1
		}
	}
	if o.Cursor == oldCursor {
		return false, ""
	}
	return true, o.Items[o.Cursor].Cmd
}

func (o *Overlay) SetHistoryList(items []spec.Suggestion, startAtBottom bool, typedQuery string) string {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.TypedQuery = typedQuery
	o.ScreenLine = typedQuery
	o.UserNavigated = true
	o.hasAnchor = false
	o.Items = items
	o.Visible = len(o.Items) > 0
	if startAtBottom && len(o.Items) > 0 {
		o.Cursor = len(o.Items) - 1
	} else {
		o.Cursor = 0
	}
	o.StartIdx = 0
	if len(o.Items) > 0 && o.Cursor >= 0 && o.Cursor < len(o.Items) {
		return o.Items[o.Cursor].Cmd
	}
	return ""
}

func fixedWidth(s string, width int) string {
	if width <= 0 {
		return ""
	}
	visualWidth := lipgloss.Width(s)
	if visualWidth == width {
		return s
	}
	if visualWidth > width {
		s = ansi.Truncate(s, width, "…")
	}
	if rem := width - lipgloss.Width(s); rem > 0 {
		s += strings.Repeat(" ", rem)
	}
	return s
}

func truncateToWidth(s string, maxW int) string {
	if maxW <= 0 {
		return ""
	}
	return ansi.Truncate(s, maxW, "…")
}

// titledEdge renders one horizontal box edge (top or bottom) with styled
// content embedded in the dash run. inner is the width between corners.
// leftPad positions the content that many dashes from the left corner;
// pass -1 to center the content (classic style).
func titledEdge(left, right string, inner int, content string, border lipgloss.Style, leftPad int) string {
	contentWidth := lipgloss.Width(content)
	if content == "" {
		return border.Render(left + strings.Repeat("─", inner) + right)
	}
	leftDash := leftPad
	if leftPad < 0 {
		leftDash = max((inner-contentWidth)/2, 0)
	}
	rightDash := inner - leftDash - contentWidth
	if rightDash < 0 {
		leftDash = max(leftDash+rightDash, 0)
		rightDash = 0
	}
	return border.Render(left+strings.Repeat("─", leftDash)) +
		content +
		border.Render(strings.Repeat("─", rightDash)+right)
}

func (o *Overlay) GetGhostText(buffer string, cursorAtEnd bool) string {
	o.mu.Lock()
	defer o.mu.Unlock()

	return o.ghostText(buffer, cursorAtEnd)
}

func (o *Overlay) ghostText(buffer string, cursorAtEnd bool) string {
	if !o.Visible || len(o.Items) == 0 || !cursorAtEnd || buffer == "" {
		return ""
	}

	var topCmd string
	if o.Cursor >= 0 && o.Cursor < len(o.Items) {
		topCmd = o.Items[o.Cursor].Cmd
	} else {
		topCmd = o.Items[0].Cmd
	}

	if len(topCmd) >= len(buffer) && !strings.ContainsAny(topCmd, "\r\n\t") && strings.EqualFold(topCmd[:len(buffer)], buffer) {
		return topCmd[len(buffer):]
	}
	return ""
}

func (o *Overlay) ClearGhostTextState() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.LastGhostLen = 0
	o.shownPrediction = ""
}

func (o *Overlay) clearGhostTextAtEnd(s *strings.Builder, padLen int) {
	s.WriteString(ansi.SaveCursor)
	if o.cursorOffset > 0 {
		if rows := o.rowsBelowCursor(); rows > 0 {
			s.WriteString(ansi.CursorDown(rows))
		}
		s.WriteString("\r")
		if col := inputPosition(o.PromptLen, o.ScreenLine) % termWidth(); col > 0 {
			s.WriteString(ansi.CursorForward(col))
		}
	}
	s.WriteString(strings.Repeat(" ", padLen))
	s.WriteString(ansi.RestoreCursor)
}

func (o *Overlay) HideGhostTextSync() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.LastGhostLen > 0 {
		var s strings.Builder
		o.clearGhostTextAtEnd(&s, o.LastGhostLen+4)
		o.LastGhostLen = 0
		o.shownPrediction = ""
		return s.String()
	}
	return ""
}

func (o *Overlay) RenderGhostText(buffer string, userNavigated bool, cursorAtEnd bool) string {
	o.mu.Lock()
	defer o.mu.Unlock()

	hasItems := o.Visible && len(o.Items) > 0
	hasPrediction := config.Get().Core.Prediction && o.PredictedCmd != "" && cursorAtEnd
	if !hasItems && !hasPrediction {
		if o.LastGhostLen > 0 {
			var s strings.Builder
			o.clearGhostTextAtEnd(&s, o.LastGhostLen+4)
			o.LastGhostLen = 0
			o.shownPrediction = ""
			return s.String()
		}
		return ""
	}

	var s strings.Builder
	ghostText := o.ghostText(buffer, cursorAtEnd)
	o.shownPrediction = ""
	if hasPrediction {
		pred := o.PredictedCmd
		if len(pred) > len(buffer) && strings.EqualFold(pred[:len(buffer)], buffer) && !strings.ContainsAny(pred, "\r\n\t") && !strings.EqualFold(strings.Join(strings.Fields(pred), " "), strings.Join(strings.Fields(buffer+ghostText), " ")) {
			hint := PredictionSymbol + " " + pred
			if buffer+ghostText != "" && !strings.HasSuffix(buffer+ghostText, " ") {
				hint = " " + hint
			}
			width := termWidth()
			if width > 0 {
				room := width - inputPosition(o.PromptLen, buffer)%width - lipgloss.Width(ghostText) - 1
				if room > lipgloss.Width(PredictionSymbol)+2 {
					if lipgloss.Width(hint) > room {
						hint = truncateToWidth(hint, room-1) + "…"
					}
					ghostText += hint
					o.shownPrediction = pred
				}
			}
		}
	}
	if ghostText != "" {
		width := termWidth()
		totalCol := inputPosition(o.PromptLen, buffer)
		cursorCol := totalCol
		if width > 0 {
			cursorCol = totalCol % width
		}
		availableCols := width - cursorCol
		if availableCols <= 0 {
			ghostText = ""
		} else if lipgloss.Width(ghostText) > availableCols {
			ghostText = truncateToWidth(ghostText, availableCols)
		}
	}

	if ghostText == "" && o.LastGhostLen == 0 {
		return ""
	}

	ghostWidth := lipgloss.Width(ghostText)
	padLen := max(o.LastGhostLen-ghostWidth, 0)
	if o.LastGhostLen > 0 {
		padLen += 4
	}

	s.WriteString(ansi.SaveCursor)
	if !cursorAtEnd && o.cursorOffset > 0 {
		// Ghost text belongs after the command, even after the cursor moves back.
		if rows := o.rowsBelowCursor(); rows > 0 {
			s.WriteString(ansi.CursorDown(rows))
		}
		s.WriteString("\r")
		if col := inputPosition(o.PromptLen, o.ScreenLine) % termWidth(); col > 0 {
			s.WriteString(ansi.CursorForward(col))
		}
	}
	if ghostText != "" {
		styled := lipgloss.NewStyle().Foreground(lipgloss.Color(config.Theme().GhostText)).Render(ghostText)
		s.WriteString(styled)
	}
	if padLen > 0 {
		s.WriteString(strings.Repeat(" ", padLen))
	}
	s.WriteString(ansi.RestoreCursor)
	o.LastGhostLen = ghostWidth

	return s.String()
}

// termWidth returns the terminal width, falling back to 120 when the size
// can't be determined (e.g. stdout isn't a TTY in tests).
func termWidth() int {
	w, _, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || w <= 0 {
		return 120
	}
	return w
}

func termHeight() int {
	_, h, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || h <= 0 {
		return 0
	}
	return h
}

var menuText = strings.NewReplacer("\r\n", " ↵ ", "\n", " ↵ ", "\r", " ↵ ", "\t", "    ")

func renderMatchedTitle(title, typed string, selected bool, w int) string {
	t := config.Theme()
	textColor := t.Text
	if selected {
		textColor = t.TextSel
	}

	base := lipgloss.NewStyle().Foreground(lipgloss.Color(textColor))
	match := lipgloss.NewStyle().Foreground(lipgloss.Color(t.Match)).Bold(true)
	if selected {
		base = base.Background(lipgloss.Color(t.SelBg))
		match = match.Background(lipgloss.Color(t.SelBg))
	}

	display := fixedWidth(menuText.Replace(title), w)

	if typed == "" || !strings.HasPrefix(strings.ToLower(display), strings.ToLower(typed)) {
		return base.Render(display)
	}

	// Split by display width, not rune count, so a typed prefix containing
	// wide runes (CJK, emoji) highlights exactly the matching cells.
	matchW := lipgloss.Width(typed)
	highlighted := ansi.Truncate(display, matchW, "")
	rest := strings.TrimPrefix(display, highlighted)
	return match.Render(highlighted) + base.Render(rest)
}

func historyAge(lastUsed, now int64) string {
	if lastUsed <= 0 || lastUsed > now {
		return ""
	}
	seconds := now - lastUsed
	switch {
	case seconds < 60:
		return "just now"
	case seconds < 3600:
		return fmt.Sprintf("%dm ago", seconds/60)
	case seconds < 86400:
		return fmt.Sprintf("%dh ago", seconds/3600)
	case seconds < 30*86400:
		return fmt.Sprintf("%dd ago", seconds/86400)
	default:
		return time.Unix(lastUsed, 0).Format("2006-01-02")
	}
}

func (o *Overlay) Render() string {
	return o.draw()
}

func (o *Overlay) draw() string {
	o.mu.Lock()
	defer o.mu.Unlock()

	if !o.Visible || len(o.Items) == 0 {
		return ""
	}

	t := config.Theme()
	border := lipgloss.NewStyle().Foreground(lipgloss.Color(t.Border))
	scrollStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(t.ScrollInfo))

	var s strings.Builder
	s.WriteString(ansi.ResetModeAutoWrap)

	totalCol := inputPosition(o.PromptLen, o.ScreenLine)
	width := termWidth()

	// ComputeCursorCol returns the total visual width, not the column on the
	// current line. When the prompt is wider than the terminal the cursor has
	// wrapped, so using PromptLen directly overflows the screen and the box
	// lands at the wrong horizontal position.
	boxWidth := config.Get().UI.MaxWidth.Resolve(width)
	if boxWidth <= 0 {
		boxWidth = 76 // Default if 0
	}
	if boxWidth > width {
		boxWidth = width // Responsive: don't overflow
	}
	if boxWidth < 40 {
		boxWidth = 40 // Minimum safe width
	}

	// ComputeCursorCol returns the total visual width, not the column on the
	// current line. When the prompt is wider than the terminal the cursor has
	// wrapped, so using PromptLen directly overflows the screen and the box
	// lands at the wrong horizontal position.
	runes := []rune(o.ScreenLine)
	cursorTotalCol := inputPosition(o.PromptLen, string(runes[:len(runes)-min(o.cursorOffset, len(runes))]))
	cursorCol := cursorTotalCol
	if width > 0 {
		cursorCol = cursorTotalCol % width
	}
	targetCol := cursorCol
	if targetCol+boxWidth > width {
		targetCol = width - boxWidth
	}
	if targetCol < 0 {
		targetCol = 0
	}
	// Hold the column still while the user walks the list. Each step rewrites
	// the shell's line to the selected entry, so the cursor -- and with it the
	// box -- would otherwise jump to a new column on every keypress.
	if o.UserNavigated && o.hasAnchor {
		targetCol = o.anchorCol
	} else {
		o.anchorCol = targetCol
		o.hasAnchor = true
	}
	logger.Debugf("Overlay draw: pLen=%d, totalCol=%d, cursorCol=%d, targetCol=%d, width=%d", o.PromptLen, totalCol, cursorCol, targetCol, width)

	// The box is placed relative to the cursor, so a change in how many rows the
	// input wraps onto moves it. Whatever the previous box covered and this one
	// will not has to be erased by hand; the shell only repaints the input.
	rowsNow := inputRows(totalCol)
	wrapShift := int(lastDrawnInputRows.Load()) - rowsNow
	lastDrawnInputRows.Store(int32(rowsNow))

	if wrapShift < 0 && o.CursorAtEnd && !strings.Contains(o.ScreenLine, "\n") {
		// the input grew onto the row the old top border was on, and the shell
		// redraw stops where the text stops. Start past the ghost text so the
		// hint written just before this survives.
		s.WriteString(ansi.SaveCursor)
		s.WriteString("\r")
		if from := cursorCol + o.LastGhostLen; from > 0 {
			s.WriteString(ansi.CursorForward(from))
		}
		s.WriteString(ansi.EraseLineRight)
		s.WriteString(ansi.RestoreCursor)
	}

	s.WriteString(ansi.SaveCursor)

	windowSize := min(len(o.Items), menuItemRows())

	// Keep a row of context on both sides of the highlight. Only the top had
	// one: moving up scrolled a row early and left a row visible above, while
	// moving down pinned the highlight to the very last row with nothing after
	// it. The list therefore appeared to jump by different amounts depending on
	// which way you were going.
	scrolloff := 1
	if windowSize <= 3 {
		scrolloff = 0
	}

	if o.Cursor < o.StartIdx+scrolloff {
		o.StartIdx = o.Cursor - scrolloff
	}
	if o.Cursor > o.StartIdx+windowSize-1-scrolloff {
		o.StartIdx = o.Cursor - windowSize + 1 + scrolloff
	}
	if o.StartIdx < 0 {
		o.StartIdx = 0
	}
	if o.StartIdx > len(o.Items)-windowSize {
		o.StartIdx = len(o.Items) - windowSize
	}
	if o.StartIdx < 0 {
		o.StartIdx = 0
	}

	start := o.StartIdx
	end := start + windowSize
	totalLines := windowSize + borderLines
	lastDrawnLines.Store(int32(totalLines))
	inputBelow := o.rowsBelowCursor()

	s.WriteString(strings.Repeat("\n", totalLines+inputBelow))
	s.WriteString(ansi.CursorUp(totalLines + inputBelow))

	s.WriteString(ansi.SaveCursor)

	moveToTarget := func() {
		s.WriteString("\r")
		if targetCol > 0 {
			s.WriteString(ansi.CursorForward(targetCol))
		}
	}

	inner := boxWidth - 2 // width between the two border pipes/corners

	style := strings.ToLower(config.Get().UI.Style)
	isClassic := style == "classic" || style == "minimal" || style == "minimalist"

	// top side border with scroll counter
	s.WriteString(ansi.RestoreCursor)
	s.WriteString(ansi.CursorDown(inputBelow + 1))
	s.WriteString(ansi.EraseEntireLine)
	moveToTarget()

	scrollInfo := ""
	if len(o.Items) > windowSize {
		scrollInfo = scrollStyle.Render(fmt.Sprintf(" %d/%d ", o.Cursor+1, len(o.Items)))
	}
	scrollPad := 3
	if isClassic {
		scrollPad = -1 // centered
	}
	s.WriteString(titledEdge("╭", "╮", inner, scrollInfo, border, scrollPad))

	// left and right side border with item rows
	descW := 24
	padGap := 2
	markerW := 1
	iconW := 2
	if isClassic || !config.Get().UI.NerdFonts {
		iconW = 0
	}
	sidePad := 1
	titleW := inner - sidePad*2 - markerW - 1 - iconW
	if iconW > 0 {
		titleW--
	}
	titleW = titleW - padGap - descW

	now := time.Now().Unix()
	for i := start; i < end; i++ {
		s.WriteString(ansi.RestoreCursor)
		s.WriteString(ansi.CursorDown(inputBelow + (i - start) + 2))
		s.WriteString(ansi.EraseEntireLine)
		moveToTarget()

		it := o.Items[i]
		selected := i == o.Cursor

		left := border.Render("│")
		right := border.Render("│")

		bg := lipgloss.NewStyle()
		if selected {
			bg = bg.Background(lipgloss.Color(t.SelBg))
		}

		marker := " "
		markerStyle := bg.Foreground(lipgloss.Color(t.Muted))
		if selected {
			marker = "▶"
			markerStyle = bg.Foreground(lipgloss.Color(t.Accent)).Bold(true)
		}

		iconGlyph := lookupIcon(it.Icon)
		iconColor := t.Muted
		if selected {
			iconColor = t.Accent
		}
		iconStr := bg.Foreground(lipgloss.Color(iconColor)).Render(fixedWidth(iconGlyph, iconW))

		title := renderMatchedTitle(it.Cmd, o.TypedQuery, selected, titleW)

		descColor := t.Desc
		if selected {
			descColor = t.DescSel
		}

		var desc string
		age := historyAge(it.LastUsedUnix, now)
		if isClassic {
			if age != "" {
				desc = bg.Foreground(lipgloss.Color(descColor)).Render(fixedWidth(it.Desc, descW-len(age)) + age)
			} else if it.Icon == "alias" {
				desc = bg.Foreground(lipgloss.Color(descColor)).Render(fixedWidth("alias: "+it.Desc, descW))
			} else {
				desc = bg.Foreground(lipgloss.Color(descColor)).Render(fixedWidth(it.Desc, descW))
			}
		} else {
			switch it.Icon {
			case "alias":
				boxStyle := lipgloss.NewStyle().Background(lipgloss.Color(t.Alias)).Foreground(lipgloss.Color(t.AliasSel))
				if selected {
					boxStyle = lipgloss.NewStyle().Background(lipgloss.Color(t.AliasSel)).Foreground(lipgloss.Color(t.SelText)).Bold(true)
				}
				tag := boxStyle.Render(" alias ")
				tw := lipgloss.Width(tag)
				rem := max(descW-tw-1, 0)
				desc = tag + bg.Render(" ") + bg.Foreground(lipgloss.Color(descColor)).Render(fixedWidth(it.Desc, rem))
			case "history", "atuin":
				tagBG, tagFG := t.History, t.HistorySel
				if it.Icon == "atuin" {
					tagBG, tagFG = t.Alias, t.AliasSel
					if age == "" {
						age = "atuin history"
					}
				}
				boxStyle := lipgloss.NewStyle().Background(lipgloss.Color(tagBG)).Foreground(lipgloss.Color(tagFG))
				if selected {
					boxStyle = lipgloss.NewStyle().Background(lipgloss.Color(tagFG)).Foreground(lipgloss.Color(t.SelText)).Bold(true)
				}
				tag := boxStyle.Render(" " + it.Icon + " ")
				remaining := descW - lipgloss.Width(tag)
				desc = tag + bg.Foreground(lipgloss.Color(descColor)).Render(fmt.Sprintf("%*s", remaining, age))
			case "system":
				boxStyle := lipgloss.NewStyle().Background(lipgloss.Color(t.Sys)).Foreground(lipgloss.Color(t.SysSel))
				if selected {
					boxStyle = lipgloss.NewStyle().Background(lipgloss.Color(t.SysSel)).Foreground(lipgloss.Color(t.SelText)).Bold(true)
				}
				tag := boxStyle.Render(" system ")
				tw := lipgloss.Width(tag)
				rem := max(descW-tw, 0)
				desc = tag + bg.Render(strings.Repeat(" ", rem))
			default:
				desc = bg.Foreground(lipgloss.Color(descColor)).Render(fixedWidth(it.Desc, descW))
			}
		}

		iconSection := ""
		if iconW > 0 {
			iconSection = iconStr + bg.Render(" ")
		}

		fmt.Fprintf(&s, "%s%s%s%s%s%s%s%s%s%s",
			left,
			bg.Render(" "),
			markerStyle.Render(marker),
			bg.Render(" "),
			iconSection,
			title,
			bg.Render(strings.Repeat(" ", padGap)),
			desc,
			bg.Render(" "),
			right,
		)
	}

	// bottom side border with footer shortcut hints
	s.WriteString(ansi.RestoreCursor)
	s.WriteString(ansi.CursorDown(inputBelow + windowSize + 2))
	s.WriteString(ansi.EraseEntireLine)
	moveToTarget()

	footerInfo := ""
	if !isClassic {
		keyStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(t.Key)).Bold(true)
		selectKey := keyStyle.Render(config.FormatKeyName(config.Get().Keybindings.SelectSuggestion))
		ctrlRKey := keyStyle.Render(config.FormatKeyName(config.Get().Keybindings.ToggleMode))
		acceptText := lipgloss.NewStyle().Foreground(lipgloss.Color(t.ScrollInfo)).Render(" Accept")
		modeText := lipgloss.NewStyle().Foreground(lipgloss.Color(t.ScrollInfo)).Render(" Mode")
		if o.shownPrediction != "" && config.Get().Core.Prediction {
			rightArrowKey := keyStyle.Render("→")
			predictText := lipgloss.NewStyle().Foreground(lipgloss.Color(t.ScrollInfo)).Render(" Predict")
			candidate := fmt.Sprintf(" %s%s • %s%s • %s%s ", selectKey, acceptText, rightArrowKey, predictText, ctrlRKey, modeText)
			if lipgloss.Width(candidate)+2 <= inner {
				footerInfo = candidate
			} else {
				footerInfo = fmt.Sprintf(" %s%s • %s%s ", selectKey, acceptText, ctrlRKey, modeText)
			}
		} else {
			footerInfo = fmt.Sprintf(" %s%s • %s%s ", selectKey, acceptText, ctrlRKey, modeText)
		}
	}

	s.WriteString(titledEdge("╰", "╯", inner, footerInfo, border, inner-lipgloss.Width(footerInfo)-2))

	// the previous box sat lower down; erase the rows this one leaves behind
	for i := range wrapShift {
		s.WriteString(ansi.RestoreCursor)
		s.WriteString(ansi.CursorDown(inputBelow + totalLines + i + 1))
		s.WriteString("\r" + ansi.EraseEntireLine)
	}

	s.WriteString(ansi.RestoreCursor)
	s.WriteString(ansi.SetModeAutoWrap)
	return s.String()
}

// clearLinesBelow erases n lines below the cursor, leaving the cursor where
// it started. Caller is responsible for wrapping/resetting auto-wrap mode.
func clearLinesBelow(s *strings.Builder, skip, n int) {
	// Cursor-down clamps at the bottom row, so reserve space before erasing
	// or a clear intended for the menu can erase the command instead.
	s.WriteString(strings.Repeat("\n", skip+n))
	s.WriteString(ansi.CursorUp(skip + n))
	s.WriteString(ansi.SaveCursor)
	for i := range n {
		s.WriteString(ansi.RestoreCursor)
		s.WriteString(ansi.CursorDown(skip + i + 1))
		s.WriteString("\r" + ansi.EraseEntireLine)
	}
	s.WriteString(ansi.RestoreCursor)
}

func (o *Overlay) Clear() string {
	o.mu.Lock()
	defer o.mu.Unlock()

	var s strings.Builder
	s.WriteString(ansi.ResetModeAutoWrap)
	clearLinesBelow(&s, o.rowsBelowCursor(), clearRows())
	s.WriteString(ansi.SetModeAutoWrap)
	return s.String()
}

func (o *Overlay) HideMenu(query string) string {
	o.mu.Lock()
	defer o.mu.Unlock()

	o.TypedQuery = query
	o.ScreenLine = query
	if !o.Visible && len(o.Items) == 0 && o.LastGhostLen == 0 {
		return ""
	}

	o.Visible = false
	o.Items = nil
	o.UserNavigated = false
	o.Cursor = 0
	o.StartIdx = 0

	var s strings.Builder
	s.WriteString(ansi.ResetModeAutoWrap)

	if o.LastGhostLen > 0 {
		o.clearGhostTextAtEnd(&s, o.LastGhostLen+10)
		o.LastGhostLen = 0
		o.shownPrediction = ""
	}

	clearLinesBelow(&s, o.rowsBelowCursor(), clearRows())
	// the box is gone, so nothing is hanging below a wrapped input any more
	lastDrawnInputRows.Store(0)
	o.hasAnchor = false
	s.WriteString(ansi.SetModeAutoWrap)
	return s.String()
}

func (o *Overlay) ClearAndDisable() string {
	o.mu.Lock()
	defer o.mu.Unlock()

	if !o.Visible && len(o.Items) == 0 && o.LastGhostLen == 0 {
		return ""
	}

	o.Visible = false
	o.Items = nil
	o.TypedQuery = ""
	o.UserNavigated = false
	o.Cursor = 0
	o.StartIdx = 0
	o.PredictedCmd = ""

	var s strings.Builder
	s.WriteString(ansi.ResetModeAutoWrap)

	if o.LastGhostLen > 0 {
		o.clearGhostTextAtEnd(&s, o.LastGhostLen+10)
		o.LastGhostLen = 0
		o.shownPrediction = ""
	}

	clearLinesBelow(&s, o.rowsBelowCursor(), clearRows())
	o.ScreenLine = ""
	// the box is gone, so nothing is hanging below a wrapped input any more
	lastDrawnInputRows.Store(0)
	o.hasAnchor = false
	s.WriteString(ansi.SetModeAutoWrap)
	return s.String()
}
