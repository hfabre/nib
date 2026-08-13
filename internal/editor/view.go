package editor

import (
	"fmt"
	"strings"

	"nib/internal/buffer"
)

const (
	styleReset  = "\x1b[0m"
	styleSelect = "\x1b[7m"
	styleStatus = "\x1b[7m"
	styleDim    = "\x1b[90m"
)

// render redraws only the screen rows whose content changed, so typing does not
// repaint the whole window.
func (e *Editor) render() {
	e.scrollToCursor()
	// Only rebuild the text when it actually changed: PlainText copies the whole
	// buffer, and doing that on every keystroke is the one thing here that would
	// make large files feel slow.
	if rev := e.buf.Rev(); rev != e.hlRev {
		e.hlRev = rev
		e.hl.Update(e.buf.PlainText(), rev)
	}

	var out strings.Builder
	out.WriteString("\x1b[?25l") // hide cursor while painting

	rows := e.rows()
	if len(e.painted) != rows {
		e.painted = make([]string, rows)
		out.WriteString("\x1b[2J")
	}

	for y := 0; y < rows; y++ {
		line := e.renderLine(e.top + y)
		if line == e.painted[y] {
			continue
		}
		e.painted[y] = line
		fmt.Fprintf(&out, "\x1b[%d;1H\x1b[K%s", y+1, line)
	}

	fmt.Fprintf(&out, "\x1b[%d;1H\x1b[K%s", e.h, e.renderStatus())

	// While a prompt is open the cursor belongs in it, not in the text.
	cy := e.cur.Line - e.top
	cx := e.gutterWidth() + colOf(e.runes(e.cur.Line), e.cur.Col, e.indent.width) - e.left
	if e.promptActive() {
		cy = e.h - 1
		cx = len([]rune(e.prompt.label)) + len(e.prompt.input)
	}
	fmt.Fprintf(&out, "\x1b[%d;%dH\x1b[?25h", cy+1, cx+1)

	e.screen.Write(out.String())
}

// gutterWidth is the width of the line-number column including its trailing
// space. It has a floor so the text does not shift sideways as a file grows
// past a power of ten.
func (e *Editor) gutterWidth() int {
	digits := 1
	for n := e.buf.NumLines(); n >= 10; n /= 10 {
		digits++
	}
	if digits < 3 {
		digits = 3
	}
	return digits + 1
}

// textWidth is the room left for the file's text once the gutter is taken.
func (e *Editor) textWidth() int {
	w := e.w - e.gutterWidth()
	if w < 1 {
		return 1
	}
	return w
}

func (e *Editor) renderGutter(ln int) string {
	w := e.gutterWidth()
	if ln >= e.buf.NumLines() {
		return strings.Repeat(" ", w)
	}
	// The current line's number is undimmed, which is a cheap position cue.
	style := styleDim
	if ln == e.cur.Line {
		style = ""
	}
	return style + fmt.Sprintf("%*d ", w-1, ln+1) + styleReset
}

func (e *Editor) renderLine(ln int) string {
	if ln >= e.buf.NumLines() {
		return e.renderGutter(ln) + styleDim + "~" + styleReset
	}
	line := e.runes(ln)
	styles := e.hl.Line(ln)
	selStart, selEnd, hasSel := e.selectionOn(ln)

	var sb strings.Builder
	sb.WriteString(e.renderGutter(ln))
	active := "" // the escape sequence currently in effect in the output
	col := 0

	for i := 0; i < len(line); i++ {
		w := runeWidth(line[i], col, e.indent.width)
		if col+w > e.left+e.textWidth() {
			break
		}
		// Runes scrolled off to the left still advance col, but emit nothing.
		if col >= e.left {
			want := ""
			if i < len(styles) {
				want = styles[i]
			}
			if hasSel && i >= selStart && i < selEnd {
				want = styleSelect // selection wins over syntax colour
			}
			if want != active {
				sb.WriteString(styleReset + want)
				active = want
			}
			if line[i] == '\t' {
				sb.WriteString(strings.Repeat(" ", w))
			} else {
				sb.WriteRune(line[i])
			}
		}
		col += w
	}

	// A selection that runs past end-of-line shows one trailing cell, so
	// selecting a line break is visible.
	if hasSel && selEnd > len(line) {
		if active != styleSelect {
			sb.WriteString(styleReset + styleSelect)
			active = styleSelect
		}
		sb.WriteString(" ")
	}
	if active != "" {
		sb.WriteString(styleReset)
	}
	return sb.String()
}

// selectionOn returns the selected rune range within line ln.
func (e *Editor) selectionOn(ln int) (start, end int, ok bool) {
	if !e.hasSelection() {
		return 0, 0, false
	}
	r := buffer.Range{Start: e.anchor, End: e.cur}.Ordered()
	if ln < r.Start.Line || ln > r.End.Line {
		return 0, 0, false
	}

	n := e.buf.LineLen(ln)
	start, end = 0, n
	if ln == r.Start.Line {
		start = r.Start.Col
	}
	if ln == r.End.Line {
		end = r.End.Col
	} else {
		end = n + 1 // include the newline
	}
	return start, end, true
}

func (e *Editor) renderStatus() string {
	if e.promptActive() {
		line := e.prompt.label + string(e.prompt.input)
		if e.msg != "" {
			line += "   " + e.msg
		}
		return styleStatus + pad(line, e.w) + styleReset
	}
	if e.msg != "" {
		return styleStatus + pad(e.msg, e.w) + styleReset
	}

	name := e.buf.Path()
	if name == "" {
		name = "[no name]"
	}
	if e.buf.Dirty() {
		name += " *"
	}

	right := fmt.Sprintf("%s  %s  %d:%d",
		e.hl.Language(), e.indent, e.cur.Line+1, e.cur.Col+1)
	gap := e.w - len(name) - len(right)
	if gap < 1 {
		gap = 1
	}
	return styleStatus + pad(name+strings.Repeat(" ", gap)+right, e.w) + styleReset
}

func pad(s string, w int) string {
	if len(s) >= w {
		return s[:w]
	}
	return s + strings.Repeat(" ", w-len(s))
}

// scrollToCursor moves the viewport the minimum distance needed to keep the
// cursor visible, vertically in lines and horizontally in display columns.
// rows is the number of text rows, the window height minus the status bar.
// It never goes below one, so a degenerate window size cannot produce negative
// slice lengths.
func (e *Editor) rows() int {
	if e.h < 2 {
		return 1
	}
	return e.h - 1
}

func (e *Editor) scrollToCursor() {
	rows := e.rows()

	if e.cur.Line < e.top {
		e.top = e.cur.Line
	}
	if e.cur.Line >= e.top+rows {
		e.top = e.cur.Line - rows + 1
	}
	if e.top < 0 {
		e.top = 0
	}

	col := colOf(e.runes(e.cur.Line), e.cur.Col, e.indent.width)
	if col < e.left {
		e.left = col
	}
	if col >= e.left+e.textWidth() {
		e.left = col - e.textWidth() + 1
	}
	if e.left < 0 {
		e.left = 0
	}
}

func (e *Editor) runes(ln int) []rune {
	if ln < 0 || ln >= e.buf.NumLines() {
		return nil
	}
	return []rune(e.buf.Line(ln))
}
