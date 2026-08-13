package editor

import (
	"testing"

	"nib/internal/buffer"
	"nib/internal/term"
)

// selectLines selects from the start of first to the end of last.
func selectLines(e *Editor, first, last int) {
	e.anchor = buffer.Pos{Line: first, Col: 0}
	e.cur = buffer.Pos{Line: last, Col: e.buf.LineLen(last)}
}

func TestTabIndentsSelectedBlock(t *testing.T) {
	e := newIndentEditor(t, "x.yml", "a: 1\nb: 2\nc: 3")
	selectLines(e, 0, 1)

	e.handle(key(term.CodeTab, 0))
	if got := e.buf.PlainText(); got != "  a: 1\n  b: 2\nc: 3" {
		t.Fatalf("got %q", got)
	}
}

func TestShiftTabDedentsSelectedBlock(t *testing.T) {
	e := newIndentEditor(t, "x.yml", "    a: 1\n    b: 2\nc: 3")
	e.indent = indentStyle{useTabs: false, width: 2}
	selectLines(e, 0, 1)

	e.handle(key(term.CodeTab, term.ModShift))
	if got := e.buf.PlainText(); got != "  a: 1\n  b: 2\nc: 3" {
		t.Fatalf("got %q", got)
	}
}

// Repeating the shortcut must keep working, so the selection has to survive.
func TestBlockShiftKeepsSelection(t *testing.T) {
	e := newIndentEditor(t, "x.yml", "a\nb\nc")
	selectLines(e, 0, 1)

	e.handle(key(term.CodeTab, 0))
	e.handle(key(term.CodeTab, 0))
	if got := e.buf.PlainText(); got != "    a\n    b\nc" {
		t.Fatalf("got %q", got)
	}
}

// Tab on a selection within a single line keeps its old meaning: replace.
func TestTabOnSingleLineSelectionReplaces(t *testing.T) {
	e := newIndentEditor(t, "x.yml", "hello")
	e.anchor = buffer.Pos{Line: 0, Col: 0}
	e.cur = buffer.Pos{Line: 0, Col: 5}

	e.handle(key(term.CodeTab, 0))
	if got := e.buf.PlainText(); got != "  " {
		t.Fatalf("got %q", got)
	}
}

func TestShiftTabWithoutSelectionDedentsCurrentLine(t *testing.T) {
	e := newIndentEditor(t, "x.yml", "a:\n    b: 1")
	e.indent = indentStyle{useTabs: false, width: 2}
	e.cur = buffer.Pos{Line: 1, Col: 6}
	e.anchor = e.cur

	e.handle(key(term.CodeTab, term.ModShift))
	if got := e.buf.Line(1); got != "  b: 1" {
		t.Fatalf("got %q", got)
	}
}

func TestDedentStopsAtColumnZero(t *testing.T) {
	e := newIndentEditor(t, "x.yml", "a\nb")
	selectLines(e, 0, 1)

	e.handle(key(term.CodeTab, term.ModShift))
	if got := e.buf.PlainText(); got != "a\nb" {
		t.Fatalf("got %q", got)
	}
}

// Blank lines must not collect trailing whitespace when a block is indented.
func TestIndentSkipsBlankLines(t *testing.T) {
	e := newIndentEditor(t, "x.yml", "a\n\nb")
	selectLines(e, 0, 2)

	e.handle(key(term.CodeTab, 0))
	if got := e.buf.PlainText(); got != "  a\n\n  b" {
		t.Fatalf("got %q", got)
	}
}

func TestDedentHandlesMixedTabsAndSpaces(t *testing.T) {
	e := newIndentEditor(t, "x.yml", "\ta\n  b")
	selectLines(e, 0, 1)

	e.handle(key(term.CodeTab, term.ModShift))
	if got := e.buf.PlainText(); got != "a\nb" {
		t.Fatalf("got %q", got)
	}
}

// Shifting a block is one undo step, not one per line.
func TestBlockShiftIsOneUndoStep(t *testing.T) {
	e := newIndentEditor(t, "x.yml", "a\nb\nc")
	selectLines(e, 0, 2)

	e.handle(key(term.CodeTab, 0))
	if got := e.buf.PlainText(); got != "  a\n  b\n  c" {
		t.Fatalf("got %q", got)
	}
	e.handle(runeKey('z', term.ModCtrl))
	if got := e.buf.PlainText(); got != "a\nb\nc" {
		t.Fatalf("after undo: %q", got)
	}
}

// A selection ending at column 0 has not entered that line, so it must not be
// shifted along with the rest.
func TestSelectionEndingAtColumnZeroExcludesLastLine(t *testing.T) {
	e := newIndentEditor(t, "x.yml", "a\nb\nc")
	e.anchor = buffer.Pos{Line: 0, Col: 0}
	e.cur = buffer.Pos{Line: 2, Col: 0}

	e.handle(key(term.CodeTab, 0))
	if got := e.buf.PlainText(); got != "  a\n  b\nc" {
		t.Fatalf("got %q", got)
	}
}

func TestBlockShiftUsesDetectedTabs(t *testing.T) {
	e := newIndentEditor(t, "Makefile", "all:\n\techo hi\n\techo bye")
	selectLines(e, 1, 2)

	e.handle(key(term.CodeTab, 0))
	if got := e.buf.Line(1); got != "\t\techo hi" {
		t.Fatalf("got %q", got)
	}
}

// The realistic workflow: paste a block at the wrong level, select it, shift it.
func TestFixMisindentedPaste(t *testing.T) {
	e := newIndentEditor(t, "x.yml", "services:\n  web:")
	e.cur = buffer.Pos{Line: 1, Col: 6}
	e.anchor = e.cur

	e.handle(term.PasteEvent{Text: "\nimage: nginx\nports:\n  - 80"})
	selectLines(e, 2, 4)
	e.handle(key(term.CodeTab, 0))
	e.handle(key(term.CodeTab, 0))

	want := "services:\n  web:\n    image: nginx\n    ports:\n      - 80"
	if got := e.buf.PlainText(); got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}
