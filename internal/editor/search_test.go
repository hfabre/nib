package editor

import (
	"testing"

	"nib/internal/buffer"
	"nib/internal/term"
)

func typePrompt(e *Editor, s string) {
	for _, r := range s {
		e.handle(runeKey(r, 0))
	}
}

func TestSearchSelectsFirstMatch(t *testing.T) {
	e := newTestEditor(t, "alpha\nbeta\ngamma")
	e.handle(runeKey('f', term.ModCtrl))
	typePrompt(e, "beta")

	if got := e.buf.TextIn(e.selection()); got != "beta" {
		t.Fatalf("selected %q", got)
	}
	if e.cur.Line != 1 {
		t.Fatalf("cursor on line %d, want 1", e.cur.Line)
	}
}

func TestSearchIsIncremental(t *testing.T) {
	e := newTestEditor(t, "foo\nbarbaz")
	e.handle(runeKey('f', term.ModCtrl))
	typePrompt(e, "bar")
	if got := e.buf.TextIn(e.selection()); got != "bar" {
		t.Fatalf("after 'bar': %q", got)
	}
	typePrompt(e, "b")
	if got := e.buf.TextIn(e.selection()); got != "barb" {
		t.Fatalf("after 'barb': %q", got)
	}
}

func TestSearchBackspaceShrinksQuery(t *testing.T) {
	e := newTestEditor(t, "hello world")
	e.handle(runeKey('f', term.ModCtrl))
	typePrompt(e, "worlds")
	if e.hasSelection() {
		t.Fatal("no match expected for 'worlds'")
	}
	e.handle(key(term.CodeBackspace, 0))
	if got := e.buf.TextIn(e.selection()); got != "world" {
		t.Fatalf("selected %q", got)
	}
}

func TestSearchEnterAdvancesAndWraps(t *testing.T) {
	e := newTestEditor(t, "x\nx\nx")
	e.handle(runeKey('f', term.ModCtrl))
	typePrompt(e, "x")
	if e.cur.Line != 0 {
		t.Fatalf("first hit on line %d", e.cur.Line)
	}

	e.handle(key(term.CodeEnter, 0))
	if e.cur.Line != 1 {
		t.Fatalf("second hit on line %d", e.cur.Line)
	}
	e.handle(key(term.CodeEnter, 0))
	if e.cur.Line != 2 {
		t.Fatalf("third hit on line %d", e.cur.Line)
	}
	e.handle(key(term.CodeEnter, 0))
	if e.cur.Line != 0 {
		t.Fatalf("expected wrap to line 0, got %d", e.cur.Line)
	}
}

func TestSearchEscapeRestoresCursor(t *testing.T) {
	e := newTestEditor(t, "alpha\nbeta")
	start := buffer.Pos{Line: 0, Col: 2}
	e.cur, e.anchor = start, start

	e.handle(runeKey('f', term.ModCtrl))
	typePrompt(e, "beta")
	e.handle(key(term.CodeEscape, 0))

	if e.promptActive() {
		t.Fatal("prompt still open")
	}
	if e.cur != start {
		t.Fatalf("cursor at %+v, want %+v", e.cur, start)
	}
}

func TestSearchNotFound(t *testing.T) {
	e := newTestEditor(t, "alpha")
	e.handle(runeKey('f', term.ModCtrl))
	typePrompt(e, "zzz")
	if e.msg != "not found: zzz" {
		t.Fatalf("msg = %q", e.msg)
	}
}

// A lowercase query matches any case; adding a capital makes it exact.
func TestSmartCaseSearch(t *testing.T) {
	e := newTestEditor(t, "Hello hello")
	e.handle(runeKey('f', term.ModCtrl))
	typePrompt(e, "hello")
	if e.cur.Line != 0 || e.anchor.Col != 0 {
		t.Fatalf("lowercase query should match 'Hello' at col 0, anchor=%+v", e.anchor)
	}

	e2 := newTestEditor(t, "Hello hello")
	e2.handle(runeKey('f', term.ModCtrl))
	typePrompt(e2, "Hello")
	if e2.anchor.Col != 0 {
		t.Fatalf("exact query anchored at %d, want 0", e2.anchor.Col)
	}

	e3 := newTestEditor(t, "hello Hello")
	e3.handle(runeKey('f', term.ModCtrl))
	typePrompt(e3, "Hello")
	if e3.anchor.Col != 6 {
		t.Fatalf("exact query anchored at %d, want 6", e3.anchor.Col)
	}
}

func TestSearchAcrossMultibyteLine(t *testing.T) {
	e := newTestEditor(t, "héllo wörld")
	e.handle(runeKey('f', term.ModCtrl))
	typePrompt(e, "wörld")
	if e.anchor.Col != 6 {
		t.Fatalf("anchored at rune %d, want 6", e.anchor.Col)
	}
	if got := e.buf.TextIn(e.selection()); got != "wörld" {
		t.Fatalf("selected %q", got)
	}
}

func TestReplaceAll(t *testing.T) {
	e := newTestEditor(t, "a foo b\nfoo c")
	e.handle(runeKey('h', term.ModCtrl))
	typePrompt(e, "foo")
	e.handle(key(term.CodeEnter, 0))
	typePrompt(e, "bar")
	e.handle(key(term.CodeEnter, 0))

	if got := e.buf.PlainText(); got != "a bar b\nbar c" {
		t.Fatalf("got %q", got)
	}
	if e.promptActive() {
		t.Fatal("prompt should close after replacing")
	}
}

// The whole replacement must undo in one step, not one per occurrence.
func TestReplaceAllIsOneUndoStep(t *testing.T) {
	e := newTestEditor(t, "x x x x")
	e.handle(runeKey('h', term.ModCtrl))
	typePrompt(e, "x")
	e.handle(key(term.CodeEnter, 0))
	typePrompt(e, "y")
	e.handle(key(term.CodeEnter, 0))

	if got := e.buf.PlainText(); got != "y y y y" {
		t.Fatalf("got %q", got)
	}
	e.handle(runeKey('z', term.ModCtrl))
	if got := e.buf.PlainText(); got != "x x x x" {
		t.Fatalf("after one undo: %q", got)
	}
}

func TestReplacePreservesOtherCasing(t *testing.T) {
	e := newTestEditor(t, "Foo foo FOO")
	e.handle(runeKey('h', term.ModCtrl))
	typePrompt(e, "foo")
	e.handle(key(term.CodeEnter, 0))
	typePrompt(e, "bar")
	e.handle(key(term.CodeEnter, 0))

	if got := e.buf.PlainText(); got != "bar bar bar" {
		t.Fatalf("got %q", got)
	}
}

func TestReplaceNotFoundLeavesBufferAlone(t *testing.T) {
	e := newTestEditor(t, "hello")
	before := e.buf.Rev()

	e.handle(runeKey('h', term.ModCtrl))
	typePrompt(e, "zzz")
	e.handle(key(term.CodeEnter, 0))
	typePrompt(e, "yyy")
	e.handle(key(term.CodeEnter, 0))

	if got := e.buf.PlainText(); got != "hello" {
		t.Fatalf("got %q", got)
	}
	if e.buf.Rev() != before {
		t.Fatal("a failed replace should not touch the buffer at all")
	}
}

// Typing must go to the prompt, not the document, while a prompt is open.
func TestPromptCapturesTyping(t *testing.T) {
	e := newTestEditor(t, "abc")
	e.handle(runeKey('f', term.ModCtrl))
	typePrompt(e, "zz")
	if got := e.buf.PlainText(); got != "abc" {
		t.Fatalf("buffer changed to %q while prompt was open", got)
	}
}

// A pasted newline would break the single-line prompt, so it is flattened.
func TestPromptFlattensPastedNewlines(t *testing.T) {
	e := newTestEditor(t, "a b")
	e.handle(runeKey('f', term.ModCtrl))
	e.handle(term.PasteEvent{Text: "a\nb"})
	if got := string(e.prompt.input); got != "a b" {
		t.Fatalf("prompt holds %q", got)
	}
}
