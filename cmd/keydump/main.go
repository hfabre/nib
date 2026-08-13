// Throwaway probe: records the exact byte sequences Ghostty emits for the keys
// the editor needs, so the real key parser is written against data, not guesses.
package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"strings"
	"time"

	"golang.org/x/term"
)

var prompts = []string{
	"Cmd+S", "Cmd+Z", "Cmd+Shift+Z", "Cmd+X", "Cmd+A",
	"Cmd+Right", "Cmd+Up", "Cmd+Down",
	"Ctrl+Left", "Ctrl+Right", "Ctrl+Backspace", "Ctrl+W", "Ctrl+H", "Ctrl+D",
	"Option+Right", "Shift+Down", "PageDown (fn+Down)",
	"Shift+Home (fn+Shift+Left)",
}

func main() {
	fd := int(os.Stdin.Fd())
	old, err := term.MakeRaw(fd)
	if err != nil {
		fmt.Println("raw mode failed:", err)
		os.Exit(1)
	}
	defer term.Restore(fd, old)

	log, err := os.Create("keydump.log")
	if err != nil {
		term.Restore(fd, old)
		fmt.Println("cannot write keydump.log:", err)
		os.Exit(1)
	}
	defer log.Close()

	out := os.Stdout
	reads := reader()

	// The terminal answers this query on stdin; drain it before prompting so it
	// does not get mistaken for the first keypress.
	out.WriteString("\x1b[?u")
	select {
	case b := <-reads:
		record(out, log, "KITTY-QUERY-REPLY", b)
	case <-time.After(300 * time.Millisecond):
		record(out, log, "KITTY-QUERY-REPLY", nil)
	}

	out.WriteString("\x1b[>1u\x1b[?2004h")
	defer out.WriteString("\x1b[<u\x1b[?2004l")

	say(out, "keydump — press each key as prompted.")
	say(out, "If a combo does nothing at all, press Enter to skip it.")
	say(out, "")

	for _, p := range prompts {
		say(out, "  press: "+p)
		b, ok := nextEvent(out, log, reads)
		if !ok {
			break
		}
		record(out, log, p, b)
	}

	say(out, "")
	say(out, "Now testing OSC 52 clipboard write...")
	payload := base64.StdEncoding.EncodeToString([]byte("TUIEDITOR-OSC52-OK"))
	out.WriteString("\x1b]52;c;" + payload + "\x07")
	say(out, "Paste somewhere: you should get TUIEDITOR-OSC52-OK")
	say(out, "")
	say(out, "Last test: paste any multi-line text now (Cmd+V).")

	if b, ok := <-reads; ok {
		record(out, log, "PASTE", drainPaste(b, reads))
	}

	say(out, "")
	say(out, "Done — wrote keydump.log")
}

func reader() <-chan []byte {
	ch := make(chan []byte)
	go func() {
		defer close(ch)
		for {
			buf := make([]byte, 4096)
			n, err := os.Stdin.Read(buf)
			if n > 0 {
				ch <- buf[:n]
			}
			if err != nil {
				return
			}
		}
	}()
	return ch
}

// A paste arrives as \e[200~ ... \e[201~ spread over several reads. Absorb the
// whole thing as one event so it cannot eat the prompts that follow.
func nextEvent(out, log *os.File, reads <-chan []byte) ([]byte, bool) {
	for {
		b, ok := <-reads
		if !ok {
			return nil, false
		}
		if !bytes.HasPrefix(b, []byte("\x1b[200~")) {
			return b, true
		}
		record(out, log, "PASTE (ignored)", drainPaste(b, reads))
	}
}

func drainPaste(first []byte, reads <-chan []byte) []byte {
	all := first
	for !bytes.Contains(all, []byte("\x1b[201~")) {
		b, ok := <-reads
		if !ok {
			break
		}
		all = append(all, b...)
	}
	return all
}

func record(out, log *os.File, label string, b []byte) {
	if len(b) == 0 {
		fmt.Fprintf(log, "%-28s (nothing)\n", label)
		say(out, "         (nothing)")
		return
	}
	fmt.Fprintf(log, "%-28s %s   %s\n", label, hex(b), quoted(b))
	say(out, "         "+hex(b)+"   "+quoted(b))
}

func say(out *os.File, s string) {
	out.WriteString(s + "\r\n")
}

func hex(b []byte) string {
	var sb strings.Builder
	for _, c := range b {
		fmt.Fprintf(&sb, "%02x ", c)
	}
	return strings.TrimSpace(sb.String())
}

func quoted(b []byte) string {
	var sb strings.Builder
	for _, c := range b {
		switch {
		case c == 0x1b:
			sb.WriteString("\\e")
		case c < 0x20 || c == 0x7f:
			fmt.Fprintf(&sb, "\\x%02x", c)
		default:
			sb.WriteByte(c)
		}
	}
	return `"` + sb.String() + `"`
}
