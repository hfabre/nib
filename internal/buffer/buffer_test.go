package buffer

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func fromText(t *testing.T, s string) *Buffer {
	t.Helper()
	b := New()
	b.setText([]byte(s))
	return b
}

func TestInsertSingleLine(t *testing.T) {
	b := fromText(t, "hello world\n")
	end := b.Replace(Range{Pos{0, 5}, Pos{0, 5}}, ",")
	if got := b.Text(); got != "hello, world\n" {
		t.Fatalf("got %q", got)
	}
	if end != (Pos{0, 6}) {
		t.Fatalf("end = %v", end)
	}
}

func TestInsertMultiLine(t *testing.T) {
	b := fromText(t, "ab\n")
	end := b.Replace(Range{Pos{0, 1}, Pos{0, 1}}, "X\nY\nZ")
	if got := b.Text(); got != "aX\nY\nZb\n" {
		t.Fatalf("got %q", got)
	}
	if end != (Pos{2, 1}) {
		t.Fatalf("end = %v", end)
	}
}

func TestDeleteAcrossLines(t *testing.T) {
	b := fromText(t, "one\ntwo\nthree\n")
	b.Replace(Range{Pos{0, 1}, Pos{2, 2}}, "")
	if got := b.Text(); got != "oree\n" {
		t.Fatalf("got %q", got)
	}
	if b.NumLines() != 1 {
		t.Fatalf("lines = %d", b.NumLines())
	}
}

func TestTextIn(t *testing.T) {
	b := fromText(t, "one\ntwo\nthree\n")
	if got := b.TextIn(Range{Pos{0, 1}, Pos{2, 2}}); got != "ne\ntwo\nth" {
		t.Fatalf("got %q", got)
	}
	if got := b.TextIn(Range{Pos{1, 0}, Pos{1, 3}}); got != "two" {
		t.Fatalf("got %q", got)
	}
}

// A reversed selection (dragging leftwards) must behave like a forward one.
func TestReversedRange(t *testing.T) {
	b := fromText(t, "abcdef\n")
	b.Replace(Range{Pos{0, 4}, Pos{0, 1}}, "-")
	if got := b.Text(); got != "a-ef\n" {
		t.Fatalf("got %q", got)
	}
}

func TestUndoRedoRoundTrip(t *testing.T) {
	b := fromText(t, "one\ntwo\n")
	original := b.Text()

	b.Replace(Range{Pos{0, 0}, Pos{1, 3}}, "X\nY\nZ")
	b.BreakUndo()
	b.Replace(Range{Pos{0, 0}, Pos{0, 0}}, "prefix ")

	for {
		if _, ok := b.Undo(); !ok {
			break
		}
	}
	if got := b.Text(); got != original {
		t.Fatalf("after undo got %q want %q", got, original)
	}

	for {
		if _, ok := b.Redo(); !ok {
			break
		}
	}
	if got := b.Text(); got != "prefix X\nY\nZ\n" {
		t.Fatalf("after redo got %q", got)
	}
}

func TestTypingCoalesces(t *testing.T) {
	b := fromText(t, "\n")
	at := Pos{0, 0}
	for _, r := range "hello" {
		at = b.Replace(Range{at, at}, string(r))
	}
	if len(b.undo) != 1 {
		t.Fatalf("expected 1 undo entry, got %d", len(b.undo))
	}
	if _, ok := b.Undo(); !ok {
		t.Fatal("undo failed")
	}
	if got := b.Text(); got != "\n" {
		t.Fatalf("got %q", got)
	}
}

func TestBackspaceCoalesces(t *testing.T) {
	b := fromText(t, "hello\n")
	for col := 5; col > 0; col-- {
		b.Replace(Range{Pos{0, col - 1}, Pos{0, col}}, "")
	}
	if len(b.undo) != 1 {
		t.Fatalf("expected 1 undo entry, got %d", len(b.undo))
	}
	b.Undo()
	if got := b.Text(); got != "hello\n" {
		t.Fatalf("got %q", got)
	}
}

func TestBreakUndoSplitsRuns(t *testing.T) {
	b := fromText(t, "\n")
	b.Replace(Range{Pos{0, 0}, Pos{0, 0}}, "a")
	b.BreakUndo()
	b.Replace(Range{Pos{0, 1}, Pos{0, 1}}, "b")
	if len(b.undo) != 2 {
		t.Fatalf("expected 2 undo entries, got %d", len(b.undo))
	}
}

func TestNewlineBreaksCoalescing(t *testing.T) {
	b := fromText(t, "\n")
	at := b.Replace(Range{Pos{0, 0}, Pos{0, 0}}, "a")
	at = b.Replace(Range{at, at}, "\n")
	b.Replace(Range{at, at}, "b")
	if len(b.undo) != 3 {
		t.Fatalf("expected 3 undo entries, got %d", len(b.undo))
	}
}

func TestUnicodeColumnsAreRunes(t *testing.T) {
	b := fromText(t, "héllo → wörld\n")
	// 'é' is one rune, so the arrow sits at rune index 6.
	if got := b.TextIn(Range{Pos{0, 6}, Pos{0, 7}}); got != "→" {
		t.Fatalf("got %q", got)
	}
	b.Replace(Range{Pos{0, 6}, Pos{0, 7}}, "->")
	if got := b.Text(); got != "héllo -> wörld\n" {
		t.Fatalf("got %q", got)
	}
}

func TestDirtyTracking(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	os.WriteFile(path, []byte("a\n"), 0o600)

	b, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if b.Dirty() {
		t.Fatal("fresh buffer is dirty")
	}
	b.Replace(Range{Pos{0, 1}, Pos{0, 1}}, "b")
	if !b.Dirty() {
		t.Fatal("edited buffer is not dirty")
	}
	if err := b.Save(); err != nil {
		t.Fatal(err)
	}
	if b.Dirty() {
		t.Fatal("saved buffer is dirty")
	}
	if b.Undo(); !b.Dirty() {
		t.Fatal("undo past the save point should be dirty")
	}
}

// Undoing past a save and typing something else lands the undo stack back at
// its saved depth while the text differs, so depth alone cannot decide dirty.
func TestDirtyAfterDivergingFromSavePoint(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	os.WriteFile(path, []byte("a\n"), 0o600)

	b, _ := Open(path)
	b.Replace(Range{Pos{0, 1}, Pos{0, 1}}, "b")
	if err := b.Save(); err != nil {
		t.Fatal(err)
	}

	b.Undo()
	b.Replace(Range{Pos{0, 1}, Pos{0, 1}}, "c")

	if b.Text() != "ac\n" {
		t.Fatalf("got %q", b.Text())
	}
	if !b.Dirty() {
		t.Fatal("buffer differs from the file on disk but reports clean")
	}
}

// Undoing back to exactly the saved state should report clean again.
func TestCleanAfterUndoingBackToSavePoint(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	os.WriteFile(path, []byte("a\n"), 0o600)

	b, _ := Open(path)
	b.Replace(Range{Pos{0, 1}, Pos{0, 1}}, "b")
	b.Save()
	b.BreakUndo()
	b.Replace(Range{Pos{0, 2}, Pos{0, 2}}, "c")
	if !b.Dirty() {
		t.Fatal("should be dirty after editing")
	}
	b.Undo()
	if b.Dirty() {
		t.Fatal("should be clean after undoing back to the save point")
	}
}

func TestSavePreservesModeAndCRLF(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(path, []byte("a\r\nb\r\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	b, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if b.Line(0) != "a" || b.NumLines() != 2 {
		t.Fatalf("CRLF not normalised: %q", b.Text())
	}
	b.Replace(Range{Pos{0, 1}, Pos{0, 1}}, "X")
	if err := b.Save(); err != nil {
		t.Fatal(err)
	}

	got, _ := os.ReadFile(path)
	if string(got) != "aX\r\nb\r\n" {
		t.Fatalf("got %q", got)
	}
	// Windows has no Unix permission bits: Chmod there only toggles the
	// read-only flag, so every file reports 0666 and the assertion is
	// meaningless. The CRLF half of this test still matters on Windows.
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(path)
		if fi.Mode().Perm() != 0o755 {
			t.Fatalf("mode = %v", fi.Mode().Perm())
		}
	}
}

func TestNoFinalNewlinePreserved(t *testing.T) {
	b := fromText(t, "a\nb")
	if b.Text() != "a\nb" {
		t.Fatalf("got %q", b.Text())
	}
}

// Saving through a symlink must update the target and leave the link intact.
// Replacing the link with a regular file is how sites-enabled setups break.
func TestSaveFollowsSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real.conf")
	link := filepath.Join(dir, "link.conf")
	if err := os.WriteFile(target, []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}

	b, err := Open(link)
	if err != nil {
		t.Fatal(err)
	}
	b.Replace(Range{Pos{0, 1}, Pos{0, 1}}, "X")
	if err := b.Save(); err != nil {
		t.Fatal(err)
	}

	fi, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the symlink was replaced by a regular file")
	}
	got, _ := os.ReadFile(target)
	if string(got) != "aX\n" {
		t.Fatalf("target holds %q, want the edit", got)
	}
}

// Opening a file this editor would corrupt on save must fail loudly instead.
func TestOpenRejectsInvalidUTF8(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "latin1.conf")
	original := []byte{0x63, 0x61, 0x66, 0xe9, 0x0a} // café in latin-1
	if err := os.WriteFile(p, original, 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := Open(p); err == nil {
		t.Fatal("expected an error for non-UTF-8 input")
	}
	got, _ := os.ReadFile(p)
	if string(got) != string(original) {
		t.Fatalf("file was modified: % x", got)
	}
}

// A writable file in a read-only directory cannot be replaced by rename, so
// saving falls back to overwriting in place.
func TestSaveFallsBackInReadOnlyDir(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := t.TempDir()
	sub := filepath.Join(dir, "ro")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(sub, "f.conf")
	if err := os.WriteFile(p, []byte("a\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sub, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(sub, 0o755) })

	b, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	b.Replace(Range{Pos{0, 1}, Pos{0, 1}}, "X")
	if err := b.Save(); err != nil {
		t.Fatalf("save failed: %v", err)
	}
	got, _ := os.ReadFile(p)
	if string(got) != "aX\n" {
		t.Fatalf("got %q", got)
	}
}

func TestSaveWithoutPathReportsError(t *testing.T) {
	b := New()
	b.Replace(Range{Pos{}, Pos{}}, "x")
	if err := b.Save(); err == nil {
		t.Fatal("expected an error saving a buffer with no file name")
	}
}

func TestOpenMissingFile(t *testing.T) {
	b, err := Open(filepath.Join(t.TempDir(), "nope.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if b.NumLines() != 1 || b.Text() != "\n" {
		t.Fatalf("got %q", b.Text())
	}
}
