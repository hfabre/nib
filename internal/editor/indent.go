package editor

import (
	"path/filepath"
	"strings"

	"nib/internal/buffer"
)

// indentStyle is detected per file rather than configured. Forcing spaces
// everywhere would corrupt Makefiles, whose recipe lines must start with a real
// tab, and would fight the convention in Go sources.
type indentStyle struct {
	useTabs bool
	width   int // spaces per level, and the display width of a tab
}

var defaultIndent = indentStyle{useTabs: false, width: 2}

// unit is the text inserted for one indent level.
func (s indentStyle) unit() string {
	if s.useTabs {
		return "\t"
	}
	return strings.Repeat(" ", s.width)
}

func (s indentStyle) String() string {
	if s.useTabs {
		return "tab"
	}
	return "sp" + itoa(s.width)
}

func itoa(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return "?"
}

// detectIndent infers the file's existing style, so editing never changes the
// indentation convention of a file someone else wrote.
func detectIndent(b *buffer.Buffer, path string) indentStyle {
	if requiresTabs(path) {
		return indentStyle{useTabs: true, width: 4}
	}

	tabs, spaces := 0, 0
	smallest := 0

	limit := min(b.NumLines(), 500)
	for i := 0; i < limit; i++ {
		line := b.Line(i)
		if line == "" {
			continue
		}
		switch line[0] {
		case '\t':
			tabs++
		case ' ':
			spaces++
			n := len(line) - len(strings.TrimLeft(line, " "))
			// Ignore continuation-style alignment; only plausible indent steps.
			if n > 0 && n <= 8 && (smallest == 0 || n < smallest) {
				smallest = n
			}
		}
	}

	if tabs > spaces {
		return indentStyle{useTabs: true, width: 4}
	}
	if smallest > 0 {
		return indentStyle{useTabs: false, width: smallest}
	}
	return defaultIndent
}

// requiresTabs covers files where a tab is part of the format, not a style
// preference.
func requiresTabs(path string) bool {
	base := filepath.Base(path)
	if strings.HasPrefix(base, "Makefile") || strings.HasPrefix(base, "makefile") ||
		strings.HasPrefix(base, "GNUmakefile") {
		return true
	}
	switch filepath.Ext(base) {
	case ".mk", ".go":
		return true
	}
	return false
}

// leadingWhitespace returns the run of spaces and tabs starting a line.
func leadingWhitespace(line []rune) []rune {
	n := 0
	for n < len(line) && (line[n] == ' ' || line[n] == '\t') {
		n++
	}
	return line[:n]
}

// newline inserts a line break and reproduces the current line's indentation,
// adding one level when the line opens a block.
func (e *Editor) newline() {
	line := e.runes(e.cur.Line)

	lead := leadingWhitespace(line)

	// Splitting inside the indentation needs no copy at all: the text moving to
	// the next line already carries the rest of it, and adding more would
	// double the indentation every time.
	if e.cur.Col <= len(lead) {
		e.insert("\n")
		return
	}

	indent := string(lead)
	if opensBlock(string(line[:e.cur.Col])) {
		indent += e.indent.unit()
	}
	e.insert("\n" + indent)
}

// opensBlock reports whether text ends with a character that starts a nested
// block, covering YAML mappings, JSON/shell braces and bracketed lists.
func opensBlock(text string) bool {
	trimmed := strings.TrimRight(text, " \t")
	if trimmed == "" {
		return false
	}
	switch trimmed[len(trimmed)-1] {
	case '{', '[', '(', ':':
		return true
	}
	return false
}

// shiftLines moves whole lines one indent level right (delta +1) or left
// (delta -1), covering the selection or the current line.
//
// This is how misindented text actually gets fixed. A "reformat the file"
// command cannot be written for indentation-structured languages like YAML: if
// the indentation is wrong, the nesting it encoded is simply unknown. Moving
// text the user selected sidesteps the guesswork.
func (e *Editor) shiftLines(delta int) {
	sel := e.selection()
	first, last := sel.Start.Line, sel.End.Line
	// A selection ending at column 0 has not really entered that last line.
	if last > first && sel.End.Col == 0 {
		last--
	}

	lines := make([]string, 0, last-first+1)
	changed := false
	for ln := first; ln <= last; ln++ {
		text := e.buf.Line(ln)
		var out string
		if delta > 0 {
			out = e.indentLine(text)
		} else {
			out = e.dedentLine(text)
		}
		changed = changed || out != text
		lines = append(lines, out)
	}
	if !changed {
		return
	}

	whole := buffer.Range{
		Start: buffer.Pos{Line: first, Col: 0},
		End:   buffer.Pos{Line: last, Col: e.buf.LineLen(last)},
	}
	e.buf.BreakUndo()
	e.buf.Replace(whole, strings.Join(lines, "\n"))
	e.buf.BreakUndo()

	// Keep the same lines selected so the shortcut can be repeated.
	e.anchor = buffer.Pos{Line: first, Col: 0}
	e.cur = buffer.Pos{Line: last, Col: e.buf.LineLen(last)}
	e.resetGoal()
}

// indentLine adds one level, leaving blank lines alone so shifting a block does
// not litter the file with trailing whitespace.
func (e *Editor) indentLine(text string) string {
	if strings.TrimSpace(text) == "" {
		return text
	}
	return e.indent.unit() + text
}

// dedentLine removes one level, accepting either a tab or up to width spaces so
// that a file with mixed indentation still dedents sensibly.
func (e *Editor) dedentLine(text string) string {
	if strings.HasPrefix(text, "\t") {
		return text[1:]
	}
	n := 0
	for n < e.indent.width && n < len(text) && text[n] == ' ' {
		n++
	}
	return text[n:]
}

// backspaceIndent deletes a whole indent level when the cursor sits in leading
// whitespace made of spaces, which is what soft tabs are expected to do.
// It reports whether it handled the keypress.
func (e *Editor) backspaceIndent() bool {
	if e.indent.useTabs || e.hasSelection() || e.cur.Col == 0 {
		return false
	}
	line := e.runes(e.cur.Line)
	if e.cur.Col > len(leadingWhitespace(line)) {
		return false
	}
	for _, r := range line[:e.cur.Col] {
		if r != ' ' {
			return false
		}
	}

	back := e.cur.Col % e.indent.width
	if back == 0 {
		back = e.indent.width
	}
	from := buffer.Pos{Line: e.cur.Line, Col: e.cur.Col - back}
	e.cur = e.buf.Replace(buffer.Range{Start: from, End: e.cur}, "")
	e.anchor = e.cur
	e.resetGoal()
	return true
}
