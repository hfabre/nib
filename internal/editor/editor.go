package editor

import (
	"fmt"
	"strings"
	"unicode"

	"nib/internal/buffer"
	"nib/internal/clipboard"
	"nib/internal/syntax"
	"nib/internal/term"
)

// Screen is the slice of the terminal the editor actually uses. Keeping it
// this narrow lets the editing logic be tested without a tty.
type Screen interface {
	Write(string)
	Size() (w, h int)
}

type Editor struct {
	buf    *buffer.Buffer
	screen Screen

	cur    buffer.Pos
	anchor buffer.Pos // selection runs between anchor and cur
	goal   int        // sticky display column for up/down movement

	top, left int // viewport origin: line, display column
	w, h      int

	hl      *syntax.Highlighter
	hlRev   int
	indent  indentStyle
	painted []string
	msg     string
	quitAsk bool
	done    bool

	prompt    prompt
	lastQuery string
	fatal     error
}

func New(b *buffer.Buffer, s Screen) *Editor {
	w, h := s.Size()
	return &Editor{
		buf:    b,
		screen: s,
		w:      w,
		h:      h,
		hl:     syntax.New(b.Path()),
		hlRev:  -1, // no revision yet, so the first render always highlights
		indent: detectIndent(b, b.Path()),
	}
}

// Run drives the editor until the user quits. events is the terminal's event
// stream; it is a parameter so Screen stays free of channel plumbing.
func (e *Editor) Run(events <-chan term.Event) {
	e.render()
	for ev := range events {
		e.handle(ev)
		if e.done {
			return
		}
		e.render()
	}
}

func (e *Editor) handle(ev term.Event) {
	// Any keypress other than a second Ctrl+Q cancels a pending quit.
	if _, isKey := ev.(term.KeyEvent); isKey {
		e.msg = ""
	}

	switch v := ev.(type) {
	case term.KeyEvent:
		if e.promptActive() {
			e.promptKey(v)
			return
		}
		e.key(v)
	case term.PasteEvent:
		if e.promptActive() {
			e.promptInsert(strings.ReplaceAll(v.Text, "\n", " "))
			return
		}
		e.insert(v.Text)
	case term.MouseEvent:
		e.mouse(v)
	case term.ResizeEvent:
		e.w, e.h = v.W, v.H
		e.painted = nil
	case term.InterruptEvent:
		e.rescue()
	}
}

// rescue is the last thing that runs when the process is being killed, which on
// a dropped SSH connection is the only chance to keep the user's work.
func (e *Editor) rescue() {
	e.done = true
	if !e.buf.Dirty() {
		return
	}
	path, err := e.buf.SaveRecovery()
	if err != nil {
		e.fatal = fmt.Errorf("interrupted with unsaved changes, and recovery failed: %w", err)
		return
	}
	e.fatal = fmt.Errorf("interrupted — unsaved changes written to %s", path)
}

// Err reports why the editor stopped, if it was not an ordinary quit.
func (e *Editor) Err() error { return e.fatal }

func (e *Editor) key(k term.KeyEvent) {
	shift := k.Mods.Has(term.ModShift)
	// Cmd and Ctrl are interchangeable, so the same bindings work on macOS and
	// Linux without a second table.
	cmd := k.Mods.Has(term.ModCtrl) || k.Mods.Has(term.ModSuper)
	alt := k.Mods.Has(term.ModAlt)

	// Only a second Ctrl+Q confirms; anything else cancels the pending quit.
	if !(cmd && k.Code == term.CodeRune && k.R == 'q') {
		e.quitAsk = false
	}

	switch {
	case cmd && k.Code == term.CodeRune:
		e.command(k)
		return
	case alt && k.Code == term.CodeRune:
		// Ghostty sends Option+Left/Right as ESC-b / ESC-f.
		switch k.R {
		case 'b':
			e.moveTo(e.wordLeft(), shift)
		case 'f':
			e.moveTo(e.wordRight(), shift)
		}
		return
	}

	switch k.Code {
	case term.CodeRune:
		e.insert(string(k.R))
	case term.CodeEnter:
		e.newline()
	case term.CodeTab:
		switch {
		case shift:
			e.shiftLines(-1)
		// Tab on a multi-line selection shifts the block instead of replacing
		// it, which is what every editor does and what makes misindented pastes
		// fixable.
		case e.selectionSpansLines():
			e.shiftLines(1)
		default:
			e.insert(e.indent.unit())
		}
	case term.CodeBackspace:
		switch {
		case cmd:
			e.deleteWordLeft()
		case e.backspaceIndent():
			// handled: removed a whole indent level
		default:
			e.backspace()
		}
	case term.CodeDelete:
		e.deleteForward()

	case term.CodeLeft:
		if cmd {
			e.moveTo(e.wordLeft(), shift)
		} else {
			e.moveTo(e.left1(), shift)
		}
	case term.CodeRight:
		if cmd {
			e.moveTo(e.wordRight(), shift)
		} else {
			e.moveTo(e.right1(), shift)
		}
	case term.CodeUp:
		e.moveVert(-1, shift)
	case term.CodeDown:
		e.moveVert(1, shift)
	case term.CodePageUp:
		e.moveVert(-(e.h - 2), shift)
	case term.CodePageDown:
		e.moveVert(e.h-2, shift)
	case term.CodeHome:
		e.moveTo(buffer.Pos{Line: e.cur.Line, Col: 0}, shift)
	case term.CodeEnd:
		e.moveTo(buffer.Pos{Line: e.cur.Line, Col: e.buf.LineLen(e.cur.Line)}, shift)

	case term.CodeEscape:
		e.anchor = e.cur
	}
}

// command handles Ctrl- and Cmd-modified letters. The two are interchangeable
// except where macOS and readline conventions genuinely disagree, which is why
// the individual modifiers are still visible here.
func (e *Editor) command(k term.KeyEvent) {
	shift := k.Mods.Has(term.ModShift)
	super := k.Mods.Has(term.ModSuper)

	switch k.R {
	case 'c':
		e.copy()
	case 'x':
		e.cut()
	case 'v':
		if text, ok := clipboard.Paste(); ok {
			e.insert(text)
		} else {
			e.msg = "use your terminal's paste key (Cmd+V) over SSH"
		}
	case 'z':
		if shift {
			e.redo()
		} else {
			e.undo()
		}
	case 'y':
		e.redo()
	case 's':
		e.save()
	// Ctrl+A is line-start, matching readline, since that is used far more
	// often than select-all when editing config files. Cmd+A keeps the macOS
	// meaning, and Ctrl+Shift+A covers keyboards with no Cmd. Note that Ghostty
	// binds Cmd+A to its own screen select-all by default, so it only reaches
	// the editor if the user unbinds it.
	case 'a':
		if super || shift {
			e.selectAll()
		} else {
			e.moveTo(buffer.Pos{Line: e.cur.Line, Col: 0}, false)
		}
	case 'e':
		if !super {
			e.moveTo(buffer.Pos{Line: e.cur.Line, Col: e.buf.LineLen(e.cur.Line)}, false)
		}
	case 'w':
		e.deleteWordLeft()
	case 'f':
		e.startSearch()
	case 'h':
		e.startReplace()
	case 'g':
		e.startGoto()
	case 'q':
		e.quit()
	}
}

func (e *Editor) quit() {
	if e.buf.Dirty() && !e.quitAsk {
		e.quitAsk = true
		e.msg = "unsaved changes — Ctrl+Q again to discard, Ctrl+S to save"
		return
	}
	e.done = true
}

func (e *Editor) save() {
	if err := e.buf.Save(); err != nil {
		e.msg = "save failed: " + err.Error()
		return
	}
	e.msg = "saved " + e.buf.Path()
}

// --- selection ---

func (e *Editor) hasSelection() bool { return e.anchor != e.cur }

func (e *Editor) selection() buffer.Range {
	return buffer.Range{Start: e.anchor, End: e.cur}.Ordered()
}

// selectionSpansLines reports whether the selection covers more than one line,
// which is what distinguishes "indent this block" from "replace this text".
func (e *Editor) selectionSpansLines() bool {
	r := e.selection()
	return r.Start.Line != r.End.Line
}

func (e *Editor) selectAll() {
	last := e.buf.NumLines() - 1
	e.anchor = buffer.Pos{Line: 0, Col: 0}
	e.cur = buffer.Pos{Line: last, Col: e.buf.LineLen(last)}
}

func (e *Editor) copy() {
	if !e.hasSelection() {
		return
	}
	clipboard.Copy(e.buf.TextIn(e.selection()), e.screen.Write)
	e.msg = "copied"
}

func (e *Editor) cut() {
	if !e.hasSelection() {
		return
	}
	sel := e.selection()
	clipboard.Copy(e.buf.TextIn(sel), e.screen.Write)
	e.cur = e.buf.Replace(sel, "")
	e.anchor = e.cur
	e.buf.BreakUndo()
}

// --- editing ---

func (e *Editor) insert(text string) {
	r := buffer.Range{Start: e.cur, End: e.cur}
	if e.hasSelection() {
		r = e.selection()
	}
	// A paste is one undo step, never merged with surrounding typing.
	multi := strings.ContainsAny(text, "\n") || len([]rune(text)) > 1
	if multi {
		e.buf.BreakUndo()
	}
	e.cur = e.buf.Replace(r, text)
	e.anchor = e.cur
	if multi {
		e.buf.BreakUndo()
	}
	e.resetGoal()
}

func (e *Editor) backspace() {
	if e.hasSelection() {
		e.insert("")
		return
	}
	from := e.left1()
	if from == e.cur {
		return
	}
	e.cur = e.buf.Replace(buffer.Range{Start: from, End: e.cur}, "")
	e.anchor = e.cur
	e.resetGoal()
}

func (e *Editor) deleteForward() {
	if e.hasSelection() {
		e.insert("")
		return
	}
	to := e.right1()
	if to == e.cur {
		return
	}
	e.cur = e.buf.Replace(buffer.Range{Start: e.cur, End: to}, "")
	e.anchor = e.cur
	e.resetGoal()
}

func (e *Editor) deleteWordLeft() {
	if e.hasSelection() {
		e.insert("")
		return
	}
	from := e.wordLeft()
	if from == e.cur {
		return
	}
	e.buf.BreakUndo()
	e.cur = e.buf.Replace(buffer.Range{Start: from, End: e.cur}, "")
	e.anchor = e.cur
	e.buf.BreakUndo()
	e.resetGoal()
}

func (e *Editor) undo() {
	if p, ok := e.buf.Undo(); ok {
		e.cur = e.buf.Clamp(p)
		e.anchor = e.cur
		e.resetGoal()
	} else {
		e.msg = "nothing to undo"
	}
}

func (e *Editor) redo() {
	if p, ok := e.buf.Redo(); ok {
		e.cur = e.buf.Clamp(p)
		e.anchor = e.cur
		e.resetGoal()
	}
}

// --- movement ---

func (e *Editor) moveTo(p buffer.Pos, extend bool) {
	e.cur = e.buf.Clamp(p)
	if !extend {
		e.anchor = e.cur
	}
	e.buf.BreakUndo()
	e.resetGoal()
}

func (e *Editor) resetGoal() {
	e.goal = colOf(e.runes(e.cur.Line), e.cur.Col, e.indent.width)
}

// moveVert keeps the cursor near its original display column across lines of
// differing length, which is what makes arrow-key navigation feel right.
func (e *Editor) moveVert(delta int, extend bool) {
	goal := e.goal
	line := e.cur.Line + delta

	// Moving past either end of the buffer lands on the edge of the line
	// instead of the goal column, so shift+down at the bottom takes the whole
	// last line rather than stopping under the cursor.
	switch {
	case line < 0:
		e.cur = buffer.Pos{Line: 0, Col: 0}
	case line >= e.buf.NumLines():
		last := e.buf.NumLines() - 1
		e.cur = buffer.Pos{Line: last, Col: e.buf.LineLen(last)}
	default:
		e.cur = buffer.Pos{Line: line, Col: idxAtCol(e.runes(line), goal, e.indent.width)}
	}
	if !extend {
		e.anchor = e.cur
	}
	e.goal = goal // survives the move, unlike after a horizontal edit
	e.buf.BreakUndo()
}

func (e *Editor) left1() buffer.Pos {
	if e.cur.Col > 0 {
		return buffer.Pos{Line: e.cur.Line, Col: e.cur.Col - 1}
	}
	if e.cur.Line > 0 {
		return buffer.Pos{Line: e.cur.Line - 1, Col: e.buf.LineLen(e.cur.Line - 1)}
	}
	return e.cur
}

func (e *Editor) right1() buffer.Pos {
	if e.cur.Col < e.buf.LineLen(e.cur.Line) {
		return buffer.Pos{Line: e.cur.Line, Col: e.cur.Col + 1}
	}
	if e.cur.Line < e.buf.NumLines()-1 {
		return buffer.Pos{Line: e.cur.Line + 1, Col: 0}
	}
	return e.cur
}

func isWord(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

func (e *Editor) wordLeft() buffer.Pos {
	p := e.cur
	line := e.runes(p.Line)
	for p.Col > 0 && !isWord(line[p.Col-1]) {
		p.Col--
	}
	for p.Col > 0 && isWord(line[p.Col-1]) {
		p.Col--
	}
	if p == e.cur {
		return e.left1()
	}
	return p
}

func (e *Editor) wordRight() buffer.Pos {
	p := e.cur
	line := e.runes(p.Line)
	n := len(line)
	for p.Col < n && !isWord(line[p.Col]) {
		p.Col++
	}
	for p.Col < n && isWord(line[p.Col]) {
		p.Col++
	}
	if p == e.cur {
		return e.right1()
	}
	return p
}

// --- mouse ---

func (e *Editor) mouse(m term.MouseEvent) {
	switch m.Kind {
	case term.MouseWheelUp:
		e.scroll(-3)
	case term.MouseWheelDown:
		e.scroll(3)
	case term.MousePress:
		e.moveTo(e.posAt(m.X, m.Y), false)
	case term.MouseDrag:
		e.moveTo(e.posAt(m.X, m.Y), true)
	}
}

func (e *Editor) posAt(x, y int) buffer.Pos {
	line := e.top + y
	if line >= e.buf.NumLines() {
		line = e.buf.NumLines() - 1
	}
	if line < 0 {
		line = 0
	}
	// Clicks land in screen columns, which include the line-number gutter.
	col := x - e.gutterWidth() + e.left
	if col < 0 {
		col = 0
	}
	return buffer.Pos{Line: line, Col: idxAtCol(e.runes(line), col, e.indent.width)}
}

func (e *Editor) scroll(delta int) {
	e.top += delta
	max := e.buf.NumLines() - 1
	if e.top > max {
		e.top = max
	}
	if e.top < 0 {
		e.top = 0
	}
	// Keep the cursor on screen so the next keypress does not jump the view.
	rows := e.rows()
	if e.cur.Line < e.top {
		e.moveTo(buffer.Pos{Line: e.top, Col: 0}, false)
	} else if e.cur.Line >= e.top+rows {
		e.moveTo(buffer.Pos{Line: e.top + rows - 1, Col: 0}, false)
	}
}
