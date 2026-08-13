package editor

import (
	"fmt"
	"strconv"
	"strings"

	"nib/internal/buffer"
	"nib/internal/term"
)

type promptMode int

const (
	promptNone promptMode = iota
	promptSearch
	promptReplaceFrom
	promptReplaceTo
	promptGoto
)

type prompt struct {
	mode   promptMode
	label  string
	input  []rune
	origin buffer.Pos // where the cursor was when the prompt opened
	needle string     // the search term, while collecting its replacement
}

func (e *Editor) startSearch() {
	e.prompt = prompt{mode: promptSearch, label: "search: ", origin: e.cur}
	if e.lastQuery != "" {
		e.prompt.input = []rune(e.lastQuery)
		e.searchFrom(e.cur, true)
	}
}

func (e *Editor) startReplace() {
	e.prompt = prompt{mode: promptReplaceFrom, label: "replace: ", origin: e.cur}
}

func (e *Editor) startGoto() {
	e.prompt = prompt{mode: promptGoto, label: "line: ", origin: e.cur}
}

// gotoLine jumps to a 1-based line number, clamping instead of refusing so that
// a large number means "end of file".
func (e *Editor) gotoLine(s string) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		e.msg = "not a line number: " + s
		return
	}
	if n < 1 {
		n = 1
	}
	if n > e.buf.NumLines() {
		n = e.buf.NumLines()
	}
	e.moveTo(buffer.Pos{Line: n - 1, Col: 0}, false)
}

func (e *Editor) promptActive() bool { return e.prompt.mode != promptNone }

func (e *Editor) promptKey(k term.KeyEvent) {
	switch k.Code {
	case term.CodeEscape:
		e.cancelPrompt()
	case term.CodeEnter:
		e.confirmPrompt()
	case term.CodeBackspace:
		if n := len(e.prompt.input); n > 0 {
			e.prompt.input = e.prompt.input[:n-1]
			e.liveSearch()
		}
	case term.CodeRune:
		// Ctrl+F inside a search jumps to the next hit, like pressing Enter.
		if k.Mods.Has(term.ModCtrl) || k.Mods.Has(term.ModSuper) {
			if k.R == 'f' && e.prompt.mode == promptSearch {
				e.confirmPrompt()
			}
			return
		}
		e.promptInsert(string(k.R))
	}
}

func (e *Editor) promptInsert(s string) {
	e.prompt.input = append(e.prompt.input, []rune(s)...)
	e.liveSearch()
}

func (e *Editor) cancelPrompt() {
	if e.prompt.mode == promptSearch {
		// Put the cursor back where the search started, like an aborted find.
		e.cur = e.buf.Clamp(e.prompt.origin)
		e.anchor = e.cur
	}
	e.prompt = prompt{}
	e.msg = ""
}

func (e *Editor) confirmPrompt() {
	switch e.prompt.mode {
	case promptSearch:
		q := string(e.prompt.input)
		if q == "" {
			e.cancelPrompt()
			return
		}
		e.lastQuery = q
		// Advance past the current match so Enter walks through hits.
		e.searchFrom(e.right1(), true)

	case promptReplaceFrom:
		if len(e.prompt.input) == 0 {
			e.cancelPrompt()
			return
		}
		e.prompt = prompt{
			mode:   promptReplaceTo,
			label:  "with: ",
			origin: e.prompt.origin,
			needle: string(e.prompt.input),
		}

	case promptReplaceTo:
		needle, with := e.prompt.needle, string(e.prompt.input)
		e.prompt = prompt{}
		e.replaceAll(needle, with)

	case promptGoto:
		s := string(e.prompt.input)
		e.prompt = prompt{}
		if s != "" {
			e.gotoLine(s)
		}
	}
}

// liveSearch keeps the highlighted match in step with the query as it is typed.
func (e *Editor) liveSearch() {
	if e.prompt.mode != promptSearch {
		return
	}
	if len(e.prompt.input) == 0 {
		e.cur = e.buf.Clamp(e.prompt.origin)
		e.anchor = e.cur
		e.msg = ""
		return
	}
	e.searchFrom(e.prompt.origin, true)
}

// searchFrom finds the next match at or after start, wrapping once. On success
// it selects the match so the hit is visible.
func (e *Editor) searchFrom(start buffer.Pos, wrap bool) bool {
	q := string(e.prompt.input)
	if q == "" {
		q = e.lastQuery
	}
	if q == "" {
		return false
	}

	if p, ok := e.findAfter(q, start); ok {
		e.selectMatch(p, q)
		e.msg = ""
		return true
	}
	if wrap {
		if p, ok := e.findAfter(q, buffer.Pos{}); ok {
			e.selectMatch(p, q)
			e.msg = "search wrapped"
			return true
		}
	}
	// Leave no stale highlight behind: a visible selection would claim a match
	// that does not exist.
	e.cur = e.buf.Clamp(e.prompt.origin)
	e.anchor = e.cur
	e.msg = "not found: " + q
	return false
}

func (e *Editor) findAfter(q string, start buffer.Pos) (buffer.Pos, bool) {
	for ln := start.Line; ln < e.buf.NumLines(); ln++ {
		line := e.buf.Line(ln)
		from := 0
		if ln == start.Line {
			from = byteOffset(line, start.Col)
			if from > len(line) {
				continue
			}
		}
		if i := indexSmart(line[from:], q); i >= 0 {
			return buffer.Pos{Line: ln, Col: runeIndex(line, from+i)}, true
		}
	}
	return buffer.Pos{}, false
}

func (e *Editor) selectMatch(p buffer.Pos, q string) {
	e.anchor = p
	e.cur = buffer.Pos{Line: p.Line, Col: p.Col + len([]rune(q))}
	e.cur = e.buf.Clamp(e.cur)
}

// replaceAll rewrites the whole buffer in one edit, so the entire replacement
// is a single undo step.
func (e *Editor) replaceAll(needle, with string) {
	if needle == "" {
		return
	}
	text := e.buf.PlainText()
	count := countSmart(text, needle)
	if count == 0 {
		e.msg = "not found: " + needle
		return
	}

	last := e.buf.NumLines() - 1
	whole := buffer.Range{
		Start: buffer.Pos{},
		End:   buffer.Pos{Line: last, Col: e.buf.LineLen(last)},
	}

	e.buf.BreakUndo()
	e.cur = e.buf.Replace(whole, replaceSmart(text, needle, with))
	e.buf.BreakUndo()
	e.cur = e.buf.Clamp(e.prompt.origin)
	e.anchor = e.cur
	e.msg = fmt.Sprintf("replaced %d occurrence(s)", count)
}

// Smart case: an all-lowercase needle matches case-insensitively, while any
// capital makes the search exact. It is the behaviour people expect without
// having to find a setting.
func caseSensitive(needle string) bool {
	return strings.ToLower(needle) != needle
}

func indexSmart(haystack, needle string) int {
	if caseSensitive(needle) {
		return strings.Index(haystack, needle)
	}
	return strings.Index(strings.ToLower(haystack), strings.ToLower(needle))
}

func countSmart(haystack, needle string) int {
	if caseSensitive(needle) {
		return strings.Count(haystack, needle)
	}
	return strings.Count(strings.ToLower(haystack), strings.ToLower(needle))
}

func replaceSmart(haystack, needle, with string) string {
	if caseSensitive(needle) {
		return strings.ReplaceAll(haystack, needle, with)
	}

	// Case-insensitive replacement has to walk the original text, since the
	// lowered copy cannot be edited in place without losing the other casing.
	lowerHay, lowerNeedle := strings.ToLower(haystack), strings.ToLower(needle)
	var sb strings.Builder
	for {
		i := strings.Index(lowerHay, lowerNeedle)
		if i < 0 {
			sb.WriteString(haystack)
			return sb.String()
		}
		sb.WriteString(haystack[:i])
		sb.WriteString(with)
		haystack = haystack[i+len(needle):]
		lowerHay = lowerHay[i+len(lowerNeedle):]
	}
}

// byteOffset converts a rune index within line into a byte offset.
func byteOffset(line string, runeIdx int) int {
	n := 0
	for i := range line {
		if n == runeIdx {
			return i
		}
		n++
	}
	return len(line)
}

// runeIndex converts a byte offset within line into a rune index.
func runeIndex(line string, byteOff int) int {
	n := 0
	for i := range line {
		if i >= byteOff {
			return n
		}
		n++
	}
	return n
}
