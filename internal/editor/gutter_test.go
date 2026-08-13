package editor

import (
	"strings"
	"testing"

	"nib/internal/buffer"
	"nib/internal/term"
)

func TestGutterWidthGrowsWithLineCount(t *testing.T) {
	cases := []struct {
		lines int
		want  int
	}{
		{1, 4},    // floor of 3 digits + separator
		{99, 4},   // still within the floor
		{1000, 5}, // four digits + separator
		{99999, 6},
	}
	for _, c := range cases {
		e := newTestEditor(t, strings.Repeat("x\n", c.lines-1)+"x")
		if got := e.gutterWidth(); got != c.want {
			t.Errorf("%d lines: gutter %d, want %d", c.lines, got, c.want)
		}
	}
}

// The gutter takes space away from the text, or long lines wrap early.
func TestTextWidthExcludesGutter(t *testing.T) {
	e := newTestEditor(t, "x")
	if got := e.textWidth(); got != e.w-e.gutterWidth() {
		t.Fatalf("textWidth %d, want %d", got, e.w-e.gutterWidth())
	}
}

func TestRenderedLineStartsWithItsNumber(t *testing.T) {
	e := newTestEditor(t, "alpha\nbeta")
	got := e.renderLine(1)
	if !strings.Contains(got, "2 ") {
		t.Fatalf("line 1 rendered without its number: %q", got)
	}
	if !strings.Contains(got, "beta") {
		t.Fatalf("line content missing: %q", got)
	}
}

// Clicks arrive in screen columns, so the gutter has to be subtracted or every
// click lands a few characters to the right of where the user aimed.
func TestMouseClickAccountsForGutter(t *testing.T) {
	e := newTestEditor(t, "abcdefgh")
	g := e.gutterWidth()

	e.handle(term.MouseEvent{Kind: term.MousePress, X: g + 3, Y: 0})
	if e.cur.Col != 3 {
		t.Fatalf("clicked column %d, cursor at %d", 3, e.cur.Col)
	}
}

// Clicking inside the gutter itself should land at the start of the line, not
// at a negative column.
func TestClickInGutterGoesToLineStart(t *testing.T) {
	e := newTestEditor(t, "abcdefgh")
	e.handle(term.MouseEvent{Kind: term.MousePress, X: 0, Y: 0})
	if e.cur.Col != 0 {
		t.Fatalf("cursor at %d, want 0", e.cur.Col)
	}
}

func TestGotoLineJumps(t *testing.T) {
	e := newTestEditor(t, "a\nb\nc\nd\ne")
	e.handle(runeKey('g', term.ModCtrl))
	typePrompt(e, "4")
	e.handle(key(term.CodeEnter, 0))

	if e.cur.Line != 3 {
		t.Fatalf("cursor on line %d, want index 3 (line 4)", e.cur.Line)
	}
	if e.promptActive() {
		t.Fatal("prompt should close")
	}
}

// Clamping rather than refusing means a huge number simply means "the end".
func TestGotoLineClamps(t *testing.T) {
	e := newTestEditor(t, "a\nb\nc")
	e.handle(runeKey('g', term.ModCtrl))
	typePrompt(e, "999")
	e.handle(key(term.CodeEnter, 0))

	if e.cur.Line != 2 {
		t.Fatalf("cursor on line %d, want the last line", e.cur.Line)
	}
}

func TestGotoLineRejectsNonNumber(t *testing.T) {
	e := newTestEditor(t, "a\nb\nc")
	e.handle(runeKey('g', term.ModCtrl))
	typePrompt(e, "abc")
	e.handle(key(term.CodeEnter, 0))

	if e.cur.Line != 0 {
		t.Fatalf("cursor moved to %d", e.cur.Line)
	}
	if e.msg == "" {
		t.Fatal("expected an error message")
	}
}

func TestGotoLineEscapeCancels(t *testing.T) {
	e := newTestEditor(t, "a\nb\nc")
	e.handle(runeKey('g', term.ModCtrl))
	typePrompt(e, "3")
	e.handle(key(term.CodeEscape, 0))

	if e.cur.Line != 0 {
		t.Fatalf("cursor moved to %d despite cancelling", e.cur.Line)
	}
}

// An interrupt with unsaved work must write it somewhere and say where.
func TestInterruptRescuesUnsavedWork(t *testing.T) {
	e := newTestEditor(t, "hello")
	e.handle(runeKey('!', 0))

	e.handle(term.InterruptEvent{})
	if !e.done {
		t.Fatal("interrupt should end the session")
	}
	err := e.Err()
	if err == nil {
		t.Fatal("expected a message naming the recovery file")
	}
	if !strings.Contains(err.Error(), "nib-recover") {
		t.Fatalf("unhelpful message: %v", err)
	}
}

// With nothing unsaved there is nothing to rescue, so exit quietly.
func TestInterruptWithoutChangesIsQuiet(t *testing.T) {
	b := buffer.New()
	e := New(b, fakeScreen{w: 80, h: 24})

	e.handle(term.InterruptEvent{})
	if !e.done {
		t.Fatal("interrupt should end the session")
	}
	if e.Err() != nil {
		t.Fatalf("unexpected error: %v", e.Err())
	}
}

// A pty that has never had its size set reports 0x0, which must not produce
// negative row counts anywhere.
func TestDegenerateWindowSizeDoesNotPanic(t *testing.T) {
	for _, size := range [][2]int{{0, 0}, {1, 1}, {0, 1}, {1, 0}} {
		e := newTestEditor(t, "hello\nworld")
		e.w, e.h = size[0], size[1]
		if got := e.rows(); got < 1 {
			t.Fatalf("size %v: rows = %d", size, got)
		}
		e.render() // must not panic
		e.handle(runeKey('x', 0))
		e.handle(key(term.CodeDown, 0))
	}
}
