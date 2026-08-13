// Package buffer holds the text of one file plus its undo history.
//
// Every mutation funnels through Replace, so undo only ever has to record one
// shape of operation: a range, the text that used to be there, and the text
// that replaced it.
package buffer

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// Pos addresses a rune within the buffer. Col is a rune index, not a byte
// offset and not a screen column.
type Pos struct {
	Line, Col int
}

func (p Pos) Before(q Pos) bool {
	return p.Line < q.Line || (p.Line == q.Line && p.Col < q.Col)
}

type Range struct {
	Start, End Pos
}

func (r Range) Empty() bool { return r.Start == r.End }

// Ordered returns the range with Start before End.
func (r Range) Ordered() Range {
	if r.End.Before(r.Start) {
		return Range{r.End, r.Start}
	}
	return r
}

type edit struct {
	start    Pos
	removed  string
	inserted string
	seq      int // identifies this edit across undo/redo, for the dirty flag
}

type Buffer struct {
	lines [][]rune

	path string
	// writePath is path with symlinks resolved. Saving through the link name
	// would replace the link with a regular file and leave the real target
	// untouched, which is how sites-enabled and dotfile setups get broken.
	writePath    string
	mode         os.FileMode
	crlf         bool
	finalNewline bool

	undo []edit
	redo []edit

	// saver, when set, replaces writing to the local filesystem. It is how a
	// buffer backed by a file on another machine is saved.
	saver func(string) error

	nextSeq  int
	savedSeq int
	fuse     bool
	rev      int
}

// NewRemote builds a buffer whose contents came from somewhere other than the
// local filesystem. name is shown in the status bar and drives syntax
// detection; save is called with the full text on every save.
func NewRemote(name string, data []byte, save func(string) error) (*Buffer, error) {
	if !utf8.Valid(data) {
		return nil, fmt.Errorf("%s: not valid UTF-8", name)
	}
	b := New()
	b.path = name
	b.saver = save
	// Recovery dumps go to the temp directory: the remote path almost certainly
	// does not exist locally, and if it did, writing there would be worse.
	b.writePath = filepath.Join(os.TempDir(), filepath.Base(name))
	if len(data) > 0 {
		b.setText(data)
	}
	return b, nil
}

// Rev changes whenever the text changes, including via undo. Caches keyed on
// it stay correct without comparing content.
func (b *Buffer) Rev() int { return b.rev }

// PlainText joins the lines with \n regardless of the file's real line endings,
// for consumers that need canonical text rather than something to write out.
func (b *Buffer) PlainText() string {
	var sb strings.Builder
	for i, l := range b.lines {
		if i > 0 {
			sb.WriteByte('\n')
		}
		sb.WriteString(string(l))
	}
	return sb.String()
}

// Dirty compares the edit currently on top of the undo stack with the one that
// was on top at save time. Comparing stack *depth* instead would call the
// buffer clean after undoing an edit and typing a different one.
func (b *Buffer) Dirty() bool { return b.topSeq() != b.savedSeq }

func (b *Buffer) topSeq() int {
	if len(b.undo) == 0 {
		return 0
	}
	return b.undo[len(b.undo)-1].seq
}

func New() *Buffer {
	return &Buffer{
		lines:        [][]rune{{}},
		mode:         0o644,
		finalNewline: true,
	}
}

// Open reads path. A missing file yields an empty buffer targeting that path,
// so `nib newfile.yml` works.
func Open(path string) (*Buffer, error) {
	b := New()
	b.path = path
	b.writePath = path

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return b, nil
		}
		return nil, err
	}

	// Editing text this editor cannot represent would silently rewrite the
	// bytes on save, so refuse rather than corrupt.
	if !utf8.Valid(data) {
		return nil, fmt.Errorf("%s: not valid UTF-8", path)
	}

	if fi, err := os.Stat(path); err == nil {
		b.mode = fi.Mode().Perm()
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		b.writePath = resolved
	}

	b.setText(data)
	return b, nil
}

func (b *Buffer) setText(data []byte) {
	b.crlf = bytes.Contains(data, []byte("\r\n"))
	if b.crlf {
		data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	}

	text := string(data)
	b.finalNewline = strings.HasSuffix(text, "\n")
	if b.finalNewline {
		text = text[:len(text)-1]
	}

	b.lines = nil
	for _, l := range strings.Split(text, "\n") {
		b.lines = append(b.lines, []rune(l))
	}
	if len(b.lines) == 0 {
		b.lines = [][]rune{{}}
	}
}

func (b *Buffer) Path() string  { return b.path }
func (b *Buffer) NumLines() int { return len(b.lines) }
func (b *Buffer) Line(i int) string {
	return string(b.lines[i])
}
func (b *Buffer) LineLen(i int) int { return len(b.lines[i]) }

func (b *Buffer) Text() string {
	var sb strings.Builder
	nl := "\n"
	if b.crlf {
		nl = "\r\n"
	}
	for i, l := range b.lines {
		if i > 0 {
			sb.WriteString(nl)
		}
		sb.WriteString(string(l))
	}
	if b.finalNewline {
		sb.WriteString(nl)
	}
	return sb.String()
}

// Clamp pulls a position back inside the buffer.
func (b *Buffer) Clamp(p Pos) Pos {
	if p.Line < 0 {
		return Pos{0, 0}
	}
	if p.Line >= len(b.lines) {
		last := len(b.lines) - 1
		return Pos{last, len(b.lines[last])}
	}
	if p.Col < 0 {
		p.Col = 0
	}
	if n := len(b.lines[p.Line]); p.Col > n {
		p.Col = n
	}
	return p
}

func (b *Buffer) TextIn(r Range) string {
	r = r.Ordered()
	if r.Start.Line == r.End.Line {
		return string(b.lines[r.Start.Line][r.Start.Col:r.End.Col])
	}
	var sb strings.Builder
	sb.WriteString(string(b.lines[r.Start.Line][r.Start.Col:]))
	for i := r.Start.Line + 1; i < r.End.Line; i++ {
		sb.WriteByte('\n')
		sb.WriteString(string(b.lines[i]))
	}
	sb.WriteByte('\n')
	sb.WriteString(string(b.lines[r.End.Line][:r.End.Col]))
	return sb.String()
}

// Replace swaps the text in r for text and returns the position just past the
// inserted text. This is the only function that mutates lines.
func (b *Buffer) Replace(r Range, text string) Pos {
	r = r.Ordered()
	removed := b.TextIn(r)

	end := b.apply(r, text)
	b.pushUndo(edit{start: r.Start, removed: removed, inserted: text})
	b.redo = nil
	return end
}

func (b *Buffer) apply(r Range, text string) Pos {
	b.rev++
	head := append([]rune(nil), b.lines[r.Start.Line][:r.Start.Col]...)
	tail := append([]rune(nil), b.lines[r.End.Line][r.End.Col:]...)

	mid := strings.Split(text, "\n")
	fresh := make([][]rune, len(mid))
	fresh[0] = append(head, []rune(mid[0])...)
	for i := 1; i < len(mid); i++ {
		fresh[i] = []rune(mid[i])
	}

	last := len(fresh) - 1
	endCol := len(fresh[last])
	fresh[last] = append(fresh[last], tail...)

	rest := append([][]rune{}, b.lines[r.End.Line+1:]...)
	b.lines = append(append(b.lines[:r.Start.Line:r.Start.Line], fresh...), rest...)

	return Pos{Line: r.Start.Line + last, Col: endCol}
}

// pushUndo merges runs of plain typing and runs of plain backspacing into one
// entry, so Ctrl+Z undoes a word rather than a letter.
func (b *Buffer) pushUndo(e edit) {
	if b.fuse && len(b.undo) > 0 {
		prev := &b.undo[len(b.undo)-1]

		typing := e.removed == "" && prev.removed == "" &&
			!strings.Contains(e.inserted, "\n") &&
			prev.start.Line == e.start.Line &&
			prev.start.Col+len([]rune(prev.inserted)) == e.start.Col
		if typing {
			prev.inserted += e.inserted
			return
		}

		deleting := e.inserted == "" && prev.inserted == "" &&
			!strings.Contains(e.removed, "\n") &&
			prev.start.Line == e.start.Line &&
			e.start.Col+len([]rune(e.removed)) == prev.start.Col
		if deleting {
			prev.start = e.start
			prev.removed = e.removed + prev.removed
			return
		}
	}
	b.nextSeq++
	e.seq = b.nextSeq
	b.undo = append(b.undo, e)
	b.fuse = true
}

// BreakUndo ends the current coalescing run, so the next edit starts a fresh
// undo entry. Call it when the cursor moves or the buffer is saved.
func (b *Buffer) BreakUndo() { b.fuse = false }

func (b *Buffer) Undo() (Pos, bool) {
	if len(b.undo) == 0 {
		return Pos{}, false
	}
	e := b.undo[len(b.undo)-1]
	b.undo = b.undo[:len(b.undo)-1]
	b.fuse = false

	end := b.apply(Range{e.start, advance(e.start, e.inserted)}, e.removed)
	b.redo = append(b.redo, e)
	return end, true
}

func (b *Buffer) Redo() (Pos, bool) {
	if len(b.redo) == 0 {
		return Pos{}, false
	}
	e := b.redo[len(b.redo)-1]
	b.redo = b.redo[:len(b.redo)-1]
	b.fuse = false

	end := b.apply(Range{e.start, advance(e.start, e.removed)}, e.inserted)
	b.undo = append(b.undo, e)
	return end, true
}

// advance returns where text starting at p would end.
func advance(p Pos, text string) Pos {
	n := strings.Count(text, "\n")
	if n == 0 {
		return Pos{p.Line, p.Col + len([]rune(text))}
	}
	return Pos{p.Line + n, len([]rune(text[strings.LastIndexByte(text, '\n')+1:]))}
}

// Save writes through a temp file in the same directory so an interrupted write
// cannot truncate the original, falling back to writing in place when the
// directory does not allow creating one.
func (b *Buffer) Save() error {
	text := b.Text()

	if b.saver != nil {
		if err := b.saver(text); err != nil {
			return err
		}
		b.savedSeq = b.topSeq()
		b.fuse = false
		return nil
	}

	if b.writePath == "" {
		return errNoPath
	}
	if err := b.saveAtomic(text); err != nil {
		// A writable file inside a read-only directory cannot be replaced by
		// rename. Overwriting is less safe but beats refusing to save at all.
		if !errors.Is(err, fs.ErrPermission) {
			return err
		}
		if err := os.WriteFile(b.writePath, []byte(text), b.mode); err != nil {
			return err
		}
	}

	b.savedSeq = b.topSeq()
	b.fuse = false
	return nil
}

var errNoPath = errors.New("no file name: this buffer was opened without one")

// SaveRecovery dumps the buffer beside the original file without touching the
// saved marker, for when the editor is being killed and cannot ask anything.
// It falls back to the temp directory if the original location is not
// writable, since losing the text matters more than where it lands.
func (b *Buffer) SaveRecovery() (string, error) {
	dir, base := filepath.Split(b.writePath)
	if base == "" {
		dir, base = os.TempDir(), "unnamed"
	}

	path := filepath.Join(dir, "."+base+".nib-recover")
	err := os.WriteFile(path, []byte(b.Text()), 0o600)
	if err == nil {
		return path, nil
	}

	path = filepath.Join(os.TempDir(), base+".nib-recover")
	if err := os.WriteFile(path, []byte(b.Text()), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

func (b *Buffer) saveAtomic(text string) error {
	dir := filepath.Dir(b.writePath)
	tmp, err := os.CreateTemp(dir, ".nib-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)

	if _, err := tmp.WriteString(text); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, b.mode); err != nil {
		return err
	}
	return os.Rename(name, b.writePath)
}
