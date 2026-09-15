package editor

import (
	"testing"

	"nib/internal/buffer"
	"nib/internal/term"
)

type fakeScreen struct{ w, h int }

func (f fakeScreen) Write(string)     {}
func (f fakeScreen) Size() (int, int) { return f.w, f.h }

func newTestEditor(t *testing.T, text string) *Editor {
	t.Helper()
	b := buffer.New()
	b.Replace(buffer.Range{Start: buffer.Pos{}, End: buffer.Pos{}}, text)
	b.BreakUndo()
	e := New(b, fakeScreen{w: 80, h: 24})
	e.cur = buffer.Pos{}
	e.anchor = buffer.Pos{}
	return e
}

func key(c term.Code, mods term.Mod) term.KeyEvent {
	return term.KeyEvent{Code: c, Mods: mods}
}

func runeKey(r rune, mods term.Mod) term.KeyEvent {
	return term.KeyEvent{Code: term.CodeRune, R: r, Mods: mods}
}

func TestColOfHandlesTabsAndWideRunes(t *testing.T) {
	cases := []struct {
		line string
		idx  int
		want int
	}{
		{"abc", 2, 2},
		{"a\tb", 1, 1},
		{"a\tb", 2, 4},  // tab from column 1 stops at the next multiple of 4
		{"\tx", 1, 4},   // tab at column 0 is a full tab stop
		{"日本語", 2, 4},   // wide runes take two cells each
		{"héllo", 3, 3}, // combining-free accents stay one cell
	}
	for _, c := range cases {
		if got := colOf([]rune(c.line), c.idx, 4); got != c.want {
			t.Errorf("colOf(%q, %d) = %d, want %d", c.line, c.idx, got, c.want)
		}
	}
}

func TestIdxAtColRoundTrips(t *testing.T) {
	line := []rune("a\tb日x")
	for idx := 0; idx <= len(line); idx++ {
		col := colOf(line, idx, 4)
		if got := idxAtCol(line, col, 4); got != idx {
			t.Errorf("idx %d -> col %d -> idx %d", idx, col, got)
		}
	}
}

// Clicking or arrowing into the middle of a tab should land on the tab, not
// past it.
func TestIdxAtColInsideTab(t *testing.T) {
	if got := idxAtCol([]rune("a\tb"), 2, 4); got != 1 {
		t.Fatalf("got %d, want 1", got)
	}
}

func TestTypingInserts(t *testing.T) {
	e := newTestEditor(t, "")
	for _, r := range "hi" {
		e.handle(runeKey(r, 0))
	}
	if got := e.buf.Line(0); got != "hi" {
		t.Fatalf("got %q", got)
	}
	if e.cur != (buffer.Pos{Line: 0, Col: 2}) {
		t.Fatalf("cursor at %+v", e.cur)
	}
}

func TestShiftArrowSelectsAndTypingReplaces(t *testing.T) {
	e := newTestEditor(t, "hello")
	e.handle(key(term.CodeRight, term.ModShift))
	e.handle(key(term.CodeRight, term.ModShift))

	if !e.hasSelection() {
		t.Fatal("expected a selection")
	}
	if got := e.buf.TextIn(e.selection()); got != "he" {
		t.Fatalf("selected %q", got)
	}

	e.handle(runeKey('X', 0))
	if got := e.buf.Line(0); got != "Xllo" {
		t.Fatalf("got %q", got)
	}
	if e.hasSelection() {
		t.Fatal("selection should collapse after typing")
	}
}

func TestPlainArrowCollapsesSelection(t *testing.T) {
	e := newTestEditor(t, "hello")
	e.handle(key(term.CodeRight, term.ModShift))
	e.handle(key(term.CodeRight, 0))
	if e.hasSelection() {
		t.Fatal("plain arrow should clear the selection")
	}
}

// Moving down through a short line and back must return to the original
// column, which is what the sticky goal column is for.
func TestStickyGoalColumn(t *testing.T) {
	e := newTestEditor(t, "aaaaaaaaaa\nbb\ncccccccccc")
	e.cur = buffer.Pos{Line: 0, Col: 8}
	e.anchor = e.cur
	e.resetGoal()

	e.handle(key(term.CodeDown, 0))
	if e.cur.Col != 2 {
		t.Fatalf("on short line, col = %d, want 2", e.cur.Col)
	}
	e.handle(key(term.CodeDown, 0))
	if e.cur.Col != 8 {
		t.Fatalf("back on long line, col = %d, want 8", e.cur.Col)
	}
}

func TestWordMotion(t *testing.T) {
	e := newTestEditor(t, "foo bar_baz  qux")
	e.cur = buffer.Pos{Line: 0, Col: 0}
	e.anchor = e.cur

	e.handle(runeKey('f', term.ModAlt)) // Option+Right
	if e.cur.Col != 3 {
		t.Fatalf("after one word, col = %d, want 3", e.cur.Col)
	}
	e.handle(runeKey('f', term.ModAlt))
	if e.cur.Col != 11 {
		t.Fatalf("bar_baz is one word, col = %d, want 11", e.cur.Col)
	}
	e.handle(runeKey('b', term.ModAlt)) // Option+Left
	if e.cur.Col != 4 {
		t.Fatalf("back one word, col = %d, want 4", e.cur.Col)
	}
}

func TestDeleteWordLeft(t *testing.T) {
	e := newTestEditor(t, "foo bar")
	e.cur = buffer.Pos{Line: 0, Col: 7}
	e.anchor = e.cur

	e.handle(key(term.CodeBackspace, term.ModCtrl))
	if got := e.buf.Line(0); got != "foo " {
		t.Fatalf("got %q", got)
	}
}

func TestBackspaceJoinsLines(t *testing.T) {
	e := newTestEditor(t, "ab\ncd")
	e.cur = buffer.Pos{Line: 1, Col: 0}
	e.anchor = e.cur

	e.handle(key(term.CodeBackspace, 0))
	if e.buf.NumLines() != 1 || e.buf.Line(0) != "abcd" {
		t.Fatalf("got %q over %d lines", e.buf.Line(0), e.buf.NumLines())
	}
	if e.cur != (buffer.Pos{Line: 0, Col: 2}) {
		t.Fatalf("cursor at %+v", e.cur)
	}
}

func TestSelectAllThenDelete(t *testing.T) {
	e := newTestEditor(t, "one\ntwo\nthree")
	e.handle(runeKey('a', term.ModCtrl|term.ModShift))
	e.handle(key(term.CodeBackspace, 0))

	if e.buf.NumLines() != 1 || e.buf.Line(0) != "" {
		t.Fatalf("got %q over %d lines", e.buf.Line(0), e.buf.NumLines())
	}
}

// Ctrl+A/Ctrl+E follow readline rather than the GUI select-all convention.
func TestCtrlAAndCtrlEMoveWithinLine(t *testing.T) {
	e := newTestEditor(t, "hello world")
	e.cur = buffer.Pos{Line: 0, Col: 5}
	e.anchor = e.cur

	e.handle(runeKey('a', term.ModCtrl))
	if e.cur.Col != 0 {
		t.Fatalf("Ctrl+A left cursor at %d", e.cur.Col)
	}
	if e.hasSelection() {
		t.Fatal("Ctrl+A should not select")
	}

	e.handle(runeKey('e', term.ModCtrl))
	if e.cur.Col != 11 {
		t.Fatalf("Ctrl+E left cursor at %d", e.cur.Col)
	}
}

// Cmd+A keeps its macOS meaning even though Ctrl+A does not.
func TestCmdASelectsAll(t *testing.T) {
	e := newTestEditor(t, "one\ntwo")
	e.handle(runeKey('a', term.ModSuper))
	if got := e.buf.TextIn(e.selection()); got != "one\ntwo" {
		t.Fatalf("selected %q", got)
	}
}

// A paste must undo as a single step rather than character by character.
func TestPasteIsOneUndoStep(t *testing.T) {
	e := newTestEditor(t, "x")
	e.cur = buffer.Pos{Line: 0, Col: 1}
	e.anchor = e.cur

	e.handle(term.PasteEvent{Text: "hello\nworld"})
	if e.buf.NumLines() != 2 {
		t.Fatalf("paste produced %d lines", e.buf.NumLines())
	}

	e.handle(runeKey('z', term.ModSuper))
	if got := e.buf.Line(0); got != "x" || e.buf.NumLines() != 1 {
		t.Fatalf("after undo: %q over %d lines", got, e.buf.NumLines())
	}
}

func TestUndoRedoViaKeys(t *testing.T) {
	e := newTestEditor(t, "")
	for _, r := range "abc" {
		e.handle(runeKey(r, 0))
	}
	e.handle(runeKey('z', term.ModCtrl))
	if e.buf.Line(0) != "" {
		t.Fatalf("after undo: %q", e.buf.Line(0))
	}
	e.handle(runeKey('z', term.ModCtrl|term.ModShift))
	if e.buf.Line(0) != "abc" {
		t.Fatalf("after redo: %q", e.buf.Line(0))
	}
}

func TestQuitAsksOnceWhenDirty(t *testing.T) {
	e := newTestEditor(t, "")
	e.handle(runeKey('x', 0))

	e.handle(runeKey('q', term.ModCtrl))
	if e.done {
		t.Fatal("quit should ask before discarding changes")
	}
	e.handle(runeKey('q', term.ModCtrl))
	if !e.done {
		t.Fatal("second quit should exit")
	}
}

func TestOtherKeyCancelsPendingQuit(t *testing.T) {
	e := newTestEditor(t, "")
	e.handle(runeKey('x', 0))
	e.handle(runeKey('q', term.ModCtrl))
	e.handle(key(term.CodeLeft, 0))
	e.handle(runeKey('q', term.ModCtrl))
	if e.done {
		t.Fatal("an intervening key should cancel the pending quit")
	}
}

func TestMouseClickPositionsCursor(t *testing.T) {
	e := newTestEditor(t, "one\ntwo\nthree")
	e.handle(term.MouseEvent{Kind: term.MousePress, X: e.gutterWidth() + 2, Y: 1})
	if e.cur != (buffer.Pos{Line: 1, Col: 2}) {
		t.Fatalf("cursor at %+v", e.cur)
	}
}

func TestMouseDragExtendsSelection(t *testing.T) {
	e := newTestEditor(t, "one\ntwo\nthree")
	g := e.gutterWidth()
	e.handle(term.MouseEvent{Kind: term.MousePress, X: g, Y: 0})
	e.handle(term.MouseEvent{Kind: term.MouseDrag, X: g + 3, Y: 0})
	if got := e.buf.TextIn(e.selection()); got != "one" {
		t.Fatalf("selected %q", got)
	}
}

// Extending the selection past the last line takes the rest of that line, so
// shift+down at the bottom never stops under the cursor's column.
func TestMoveVertPastEndsLandsOnLineEdge(t *testing.T) {
	e := newTestEditor(t, "aaaa\nbbbbbbbb")
	e.cur = buffer.Pos{Line: 0, Col: 2}
	e.anchor = e.cur
	e.resetGoal()

	e.handle(key(term.CodeDown, term.ModShift))
	e.handle(key(term.CodeDown, term.ModShift))
	if want := (buffer.Pos{Line: 1, Col: 8}); e.cur != want {
		t.Fatalf("after shift+down at the bottom, cur = %+v, want %+v", e.cur, want)
	}

	e.handle(key(term.CodeUp, term.ModShift))
	e.handle(key(term.CodeUp, term.ModShift))
	if want := (buffer.Pos{Line: 0, Col: 0}); e.cur != want {
		t.Fatalf("after shift+up at the top, cur = %+v, want %+v", e.cur, want)
	}
	if e.anchor != (buffer.Pos{Line: 0, Col: 2}) {
		t.Fatalf("anchor moved: %+v", e.anchor)
	}
}
