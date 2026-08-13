// Package term owns the terminal: raw mode, screen setup, and turning the byte
// stream on stdin into events.
package term

import (
	"fmt"
	"os"
	"os/signal"

	xterm "golang.org/x/term"
)

type ResizeEvent struct{ W, H int }

type Term struct {
	in     *os.File
	out    *os.File
	old    *xterm.State
	events chan Event
	quit   chan struct{}

	mouse bool
	fatal error
}

// Err reports a failure that ended the event stream, if any. Check it after the
// event loop returns and the terminal has been restored.
func (t *Term) Err() error { return t.fatal }

// Open puts the terminal into raw mode and switches to the alternate screen.
// The returned Term must be Closed, or the user's shell is left unusable.
func Open() (*Term, error) {
	t := &Term{
		in:     os.Stdin,
		out:    os.Stdout,
		events: make(chan Event, 64),
		quit:   make(chan struct{}),
	}

	old, err := xterm.MakeRaw(int(t.in.Fd()))
	if err != nil {
		return nil, err
	}
	t.old = old

	// alt screen, clear, bracketed paste, kitty disambiguation. Terminals that
	// do not implement the last one discard it, and the parser understands the
	// legacy encoding they send instead — so there is nothing to probe for.
	t.write("\x1b[?1049h\x1b[2J\x1b[?2004h\x1b[>1u")
	t.EnableMouse(true)

	go t.readLoop()
	go t.watchResize()
	go t.watchSignals()

	return t, nil
}

// InterruptEvent means the process has been asked to die — most importantly by
// SIGHUP, which is what an SSH disconnect delivers. Notifying makes Go hold the
// default action, giving the editor a chance to rescue unsaved work first.
type InterruptEvent struct{ Signal os.Signal }

func (t *Term) watchSignals() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, fatalSignals()...)
	defer signal.Stop(ch)

	select {
	case sig := <-ch:
		select {
		case t.events <- InterruptEvent{Signal: sig}:
		case <-t.quit:
		}
	case <-t.quit:
	}
}

// emitResize reports the current size unless the terminal is shutting down.
func (t *Term) emitResize() {
	w, h := t.Size()
	select {
	case t.events <- ResizeEvent{W: w, H: h}:
	case <-t.quit:
	}
}

func (t *Term) Close() {
	close(t.quit)

	t.EnableMouse(false)
	// pop kitty flags, bracketed paste off, show cursor, leave alt screen
	t.write("\x1b[<u\x1b[?2004l\x1b[?25h\x1b[?1049l")

	xterm.Restore(int(t.in.Fd()), t.old)
}

func (t *Term) EnableMouse(on bool) {
	if t.mouse == on {
		return
	}
	t.mouse = on
	if on {
		// button events + drag reporting + SGR coordinates
		t.write("\x1b[?1000h\x1b[?1002h\x1b[?1006h")
	} else {
		t.write("\x1b[?1006l\x1b[?1002l\x1b[?1000l")
	}
}

func (t *Term) Events() <-chan Event { return t.events }

// Size reports the window in cells. A pty that has never had its size set
// reports 0x0 without an error, so a plain err check is not enough — callers
// would compute negative row counts from it.
func (t *Term) Size() (w, h int) {
	w, h, err := xterm.GetSize(int(t.out.Fd()))
	if err != nil || w <= 0 || h <= 0 {
		return 80, 24
	}
	return w, h
}

func (t *Term) Write(s string) { t.write(s) }

func (t *Term) write(s string) { t.out.WriteString(s) }

// readLoop keeps a rolling buffer because events do not respect read
// boundaries: a paste can arrive split across several reads, and several
// keypresses can arrive in one.
func (t *Term) readLoop() {
	// A panic here runs on its own goroutine, so it would kill the process
	// without unwinding main and leave the terminal in raw mode with no cursor.
	// Capture it, shut the loop down cleanly, and let main report it.
	defer func() {
		if r := recover(); r != nil {
			t.fatal = fmt.Errorf("input parser panicked: %v", r)
			close(t.events)
		}
	}()

	var pending []byte
	chunk := make([]byte, 4096)

	for {
		n, err := t.in.Read(chunk)
		if n > 0 {
			pending = append(pending, chunk[:n]...)
			for len(pending) > 0 {
				ev, used := Parse(pending)
				if used == 0 {
					break // incomplete, wait for more bytes
				}
				pending = pending[used:]
				if ev != nil {
					select {
					case t.events <- ev:
					case <-t.quit:
						return
					}
				}
			}
		}
		if err != nil {
			close(t.events)
			return
		}
		select {
		case <-t.quit:
			return
		default:
		}
	}
}
