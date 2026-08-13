package editor

import (
	"testing"

	"nib/internal/buffer"
	"nib/internal/term"
)

// newIndentEditor builds an editor whose indent style is detected from both the
// text and the file name, which is what New does for real files.
func newIndentEditor(t *testing.T, path, text string) *Editor {
	t.Helper()
	b := buffer.New()
	b.Replace(buffer.Range{Start: buffer.Pos{}, End: buffer.Pos{}}, text)
	b.BreakUndo()

	e := New(b, fakeScreen{w: 80, h: 24})
	e.indent = detectIndent(b, path)
	e.cur, e.anchor = buffer.Pos{}, buffer.Pos{}
	return e
}

func TestTabInsertsTwoSpacesByDefault(t *testing.T) {
	e := newTestEditor(t, "")
	e.handle(key(term.CodeTab, 0))
	if got := e.buf.Line(0); got != "  " {
		t.Fatalf("got %q, want two spaces", got)
	}
}

func TestDetectIndentFromFile(t *testing.T) {
	cases := []struct {
		name string
		path string
		text string
		want indentStyle
	}{
		{"empty defaults to two spaces", "x.yml", "", indentStyle{false, 2}},
		{"four-space file", "x.json", "{\n    \"a\": 1\n}", indentStyle{false, 4}},
		{"two-space file", "x.yml", "a:\n  b: 1\n", indentStyle{false, 2}},
		{"tab-indented file", "x.txt", "a\n\tb\n\tc\n", indentStyle{true, 4}},
		{"Makefile always tabs", "Makefile", "all:\n  echo hi\n", indentStyle{true, 4}},
		{"go always tabs", "main.go", "func f() {\n  x\n}", indentStyle{true, 4}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := buffer.New()
			b.Replace(buffer.Range{Start: buffer.Pos{}, End: buffer.Pos{}}, c.text)
			if got := detectIndent(b, c.path); got != c.want {
				t.Fatalf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

// Inserting spaces into a Makefile would silently break every recipe line.
func TestTabInsertsRealTabInMakefile(t *testing.T) {
	e := newIndentEditor(t, "Makefile", "all:\n")
	e.cur = buffer.Pos{Line: 1, Col: 0}
	e.anchor = e.cur

	e.handle(key(term.CodeTab, 0))
	if got := e.buf.Line(1); got != "\t" {
		t.Fatalf("got %q, want a tab", got)
	}
}

func TestTabMatchesFourSpaceFile(t *testing.T) {
	e := newIndentEditor(t, "x.json", "{\n    \"a\": 1\n}")
	e.cur = buffer.Pos{Line: 2, Col: 1}
	e.anchor = e.cur

	e.handle(key(term.CodeTab, 0))
	if got := e.buf.Line(2); got != "}    " {
		t.Fatalf("got %q", got)
	}
}

func TestEnterCopiesIndentation(t *testing.T) {
	e := newIndentEditor(t, "x.yml", "    hello")
	e.cur = buffer.Pos{Line: 0, Col: 9}
	e.anchor = e.cur

	e.handle(key(term.CodeEnter, 0))
	if got := e.buf.Line(1); got != "    " {
		t.Fatalf("got %q, want four spaces", got)
	}
	if e.cur != (buffer.Pos{Line: 1, Col: 4}) {
		t.Fatalf("cursor at %+v", e.cur)
	}
}

func TestEnterAddsLevelAfterBlockOpener(t *testing.T) {
	cases := map[string]string{
		"services:":    "  ",   // YAML mapping
		"  ports:":     "    ", // nested YAML
		"foo() {":      "  ",   // brace
		"list = [":     "  ",   // bracket
		"call(":        "  ",   // paren
		"plain値":       "",     // nothing special
		"key: value":   "",     // colon not at end
		"  indented x": "  ",   // keeps existing indent only
	}
	for line, want := range cases {
		t.Run(line, func(t *testing.T) {
			e := newIndentEditor(t, "x.yml", line)
			e.cur = buffer.Pos{Line: 0, Col: len([]rune(line))}
			e.anchor = e.cur

			e.handle(key(term.CodeEnter, 0))
			if got := e.buf.Line(1); got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
		})
	}
}

// Splitting a line inside its indentation must not invent whitespace.
func TestEnterInsideIndentationDoesNotGrow(t *testing.T) {
	e := newIndentEditor(t, "x.yml", "      deep")
	e.cur = buffer.Pos{Line: 0, Col: 3}
	e.anchor = e.cur

	e.handle(key(term.CodeEnter, 0))
	if got := e.buf.Line(1); got != "   deep" {
		t.Fatalf("got %q", got)
	}
}

func TestEnterSplitsLineKeepingTail(t *testing.T) {
	e := newIndentEditor(t, "x.yml", "  abcdef")
	e.cur = buffer.Pos{Line: 0, Col: 5}
	e.anchor = e.cur

	e.handle(key(term.CodeEnter, 0))
	if got := e.buf.Line(0); got != "  abc" {
		t.Fatalf("head %q", got)
	}
	if got := e.buf.Line(1); got != "  def" {
		t.Fatalf("tail %q", got)
	}
}

func TestBackspaceRemovesWholeIndentLevel(t *testing.T) {
	e := newIndentEditor(t, "x.yml", "    x")
	e.indent = indentStyle{useTabs: false, width: 2}
	e.cur = buffer.Pos{Line: 0, Col: 4}
	e.anchor = e.cur

	e.handle(key(term.CodeBackspace, 0))
	if got := e.buf.Line(0); got != "  x" {
		t.Fatalf("got %q, want one level removed", got)
	}
}

// Off-grid indentation snaps back to the nearest level rather than jumping a
// full one.
func TestBackspaceSnapsToIndentGrid(t *testing.T) {
	e := newIndentEditor(t, "x.yml", "   x")
	e.indent = indentStyle{useTabs: false, width: 2}
	e.cur = buffer.Pos{Line: 0, Col: 3}
	e.anchor = e.cur

	e.handle(key(term.CodeBackspace, 0))
	if got := e.buf.Line(0); got != "  x" {
		t.Fatalf("got %q", got)
	}
}

// Past the indentation, backspace stays a normal single-character delete.
func TestBackspaceInTextIsSingleChar(t *testing.T) {
	e := newIndentEditor(t, "x.yml", "  hello")
	e.cur = buffer.Pos{Line: 0, Col: 7}
	e.anchor = e.cur

	e.handle(key(term.CodeBackspace, 0))
	if got := e.buf.Line(0); got != "  hell" {
		t.Fatalf("got %q", got)
	}
}

func TestBackspaceInTabFileIsSingleChar(t *testing.T) {
	e := newIndentEditor(t, "Makefile", "all:\n\t\techo")
	e.cur = buffer.Pos{Line: 1, Col: 2}
	e.anchor = e.cur

	e.handle(key(term.CodeBackspace, 0))
	if got := e.buf.Line(1); got != "\techo" {
		t.Fatalf("got %q", got)
	}
}

// Auto-indent must not apply to pasted text: bracketed paste already carries
// the source's own indentation, and adding more is the staircase bug.
func TestPasteIsNotAutoIndented(t *testing.T) {
	e := newIndentEditor(t, "x.yml", "  start:")
	e.cur = buffer.Pos{Line: 0, Col: 8}
	e.anchor = e.cur

	e.handle(term.PasteEvent{Text: "\na: 1\nb: 2"})
	if got := e.buf.Line(1); got != "a: 1" {
		t.Fatalf("got %q, want the pasted line verbatim", got)
	}
	if got := e.buf.Line(2); got != "b: 2" {
		t.Fatalf("got %q", got)
	}
}

func TestTabWidthAffectsDisplayColumns(t *testing.T) {
	e := newIndentEditor(t, "x.txt", "\tx\n\ty\n")
	if e.indent.width != 4 {
		t.Fatalf("detected width %d", e.indent.width)
	}
	if got := colOf([]rune("\tx"), 1, e.indent.width); got != 4 {
		t.Fatalf("tab display width = %d, want 4", got)
	}
}
