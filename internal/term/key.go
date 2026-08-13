package term

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

type Mod uint8

const (
	ModShift Mod = 1 << iota
	ModAlt
	ModCtrl
	ModSuper
)

func (m Mod) Has(x Mod) bool { return m&x != 0 }

type Code int

const (
	CodeRune Code = iota
	CodeEnter
	CodeTab
	CodeBackspace
	CodeDelete
	CodeEscape
	CodeLeft
	CodeRight
	CodeUp
	CodeDown
	CodeHome
	CodeEnd
	CodePageUp
	CodePageDown
)

type Event interface{}

type KeyEvent struct {
	Code Code
	R    rune // valid when Code is CodeRune
	Mods Mod
}

type PasteEvent struct{ Text string }

type MouseKind int

const (
	MousePress MouseKind = iota
	MouseRelease
	MouseDrag
	MouseWheelUp
	MouseWheelDown
)

type MouseEvent struct {
	Kind   MouseKind
	Button int // 0 left, 1 middle, 2 right
	X, Y   int // zero-based cell coordinates
	Mods   Mod
}

// Parse decodes the first event in buf. It returns the number of bytes
// consumed; n == 0 means buf holds only part of an event and the caller should
// read more before trying again.
func Parse(buf []byte) (Event, int) {
	if len(buf) == 0 {
		return nil, 0
	}
	if buf[0] != 0x1b {
		return parseByte(buf)
	}
	if len(buf) == 1 {
		return nil, 0 // bare ESC, or the start of a sequence still in flight
	}

	switch buf[1] {
	case '[':
		return parseCSI(buf)
	case ']':
		return skipOSC(buf)
	}

	// ESC-prefixed key: Ghostty sends Option+Left/Right this way (\eb, \ef).
	ev, n := Parse(buf[1:])
	if n == 0 {
		return nil, 0
	}
	if k, ok := ev.(KeyEvent); ok {
		k.Mods |= ModAlt
		return k, n + 1
	}
	return ev, n + 1
}

func parseByte(buf []byte) (Event, int) {
	switch b := buf[0]; b {
	case 0x0d, 0x0a:
		return KeyEvent{Code: CodeEnter}, 1
	case 0x09:
		return KeyEvent{Code: CodeTab}, 1
	case 0x7f:
		return KeyEvent{Code: CodeBackspace}, 1
	// Ghostty rewrites Cmd+Left/Right to these before the app sees them.
	case 0x01:
		return KeyEvent{Code: CodeHome}, 1
	case 0x05:
		return KeyEvent{Code: CodeEnd}, 1
	case 0x1b:
		return KeyEvent{Code: CodeEscape}, 1
	}

	if buf[0] < 0x20 {
		return KeyEvent{Code: CodeRune, R: rune('a' + buf[0] - 1), Mods: ModCtrl}, 1
	}

	r, size := utf8.DecodeRune(buf)
	if r == utf8.RuneError && size <= 1 {
		if !utf8.FullRune(buf) {
			return nil, 0 // multi-byte rune split across reads
		}
		return nil, 1 // genuine garbage, drop it
	}
	return KeyEvent{Code: CodeRune, R: r}, size
}

// parseCSI handles \e[ ... <final>. Everything Ghostty emits for the editor's
// keys lands here except plain control bytes.
func parseCSI(buf []byte) (Event, int) {
	if paste, n, partial := parsePaste(buf); partial || n > 0 {
		if partial {
			return nil, 0
		}
		return paste, n
	}

	i := 2
	for i < len(buf) && (buf[i] < 0x40 || buf[i] > 0x7e) {
		i++
	}
	if i >= len(buf) {
		return nil, 0
	}
	final := buf[i]
	body := string(buf[2:i])
	n := i + 1

	if strings.HasPrefix(body, "<") {
		return parseMouse(body[1:], final, n)
	}
	// Reply to our own \e[?u capability query: consume and ignore.
	if strings.HasPrefix(body, "?") {
		return nil, n
	}

	params := parseParams(body)

	switch final {
	case 'u': // kitty: \e[<codepoint>;<mods>u
		if len(params) == 0 {
			return nil, n
		}
		return kittyKey(params), n

	case 'A', 'B', 'C', 'D', 'H', 'F':
		mods := Mod(0)
		if len(params) > 1 {
			mods = decodeMods(params[1])
		}
		return KeyEvent{Code: arrowCode(final), Mods: mods}, n

	case '~':
		if len(params) == 0 {
			return nil, n
		}
		mods := Mod(0)
		if len(params) > 1 {
			mods = decodeMods(params[1])
		}
		code, ok := tildeCode(params[0])
		if !ok {
			return nil, n
		}
		return KeyEvent{Code: code, Mods: mods}, n
	}
	return nil, n
}

// parsePaste absorbs \e[200~ ... \e[201~ as one event. The terminator may not
// have arrived yet, in which case partial is true and the caller reads more.
func parsePaste(buf []byte) (ev Event, n int, partial bool) {
	const start, end = "\x1b[200~", "\x1b[201~"
	if !strings.HasPrefix(string(buf), start) {
		return nil, 0, false
	}
	rest := string(buf[len(start):])
	i := strings.Index(rest, end)
	if i < 0 {
		return nil, 0, true
	}
	return PasteEvent{Text: rest[:i]}, len(start) + i + len(end), false
}

func kittyKey(params []int) Event {
	mods := Mod(0)
	if len(params) > 1 {
		mods = decodeMods(params[1])
	}
	switch params[0] {
	case 13:
		return KeyEvent{Code: CodeEnter, Mods: mods}
	case 9:
		return KeyEvent{Code: CodeTab, Mods: mods}
	case 127:
		return KeyEvent{Code: CodeBackspace, Mods: mods}
	case 27:
		return KeyEvent{Code: CodeEscape, Mods: mods}
	}
	return KeyEvent{Code: CodeRune, R: rune(params[0]), Mods: mods}
}

func arrowCode(final byte) Code {
	switch final {
	case 'A':
		return CodeUp
	case 'B':
		return CodeDown
	case 'C':
		return CodeRight
	case 'D':
		return CodeLeft
	case 'H':
		return CodeHome
	}
	return CodeEnd
}

func tildeCode(n int) (Code, bool) {
	switch n {
	case 1, 7:
		return CodeHome, true
	case 3:
		return CodeDelete, true
	case 4, 8:
		return CodeEnd, true
	case 5:
		return CodePageUp, true
	case 6:
		return CodePageDown, true
	}
	return 0, false
}

// SGR mouse: \e[<button;col;row  followed by M (press) or m (release).
func parseMouse(body string, final byte, n int) (Event, int) {
	p := parseParams(body)
	if len(p) < 3 {
		return nil, n
	}
	b, x, y := p[0], p[1], p[2]

	ev := MouseEvent{X: x - 1, Y: y - 1, Mods: sgrMods(b)}
	switch {
	case b&64 != 0:
		ev.Kind = MouseWheelUp
		if b&1 != 0 {
			ev.Kind = MouseWheelDown
		}
	case b&32 != 0:
		ev.Kind = MouseDrag
		ev.Button = b & 3
	case final == 'm':
		ev.Kind = MouseRelease
		ev.Button = b & 3
	default:
		ev.Kind = MousePress
		ev.Button = b & 3
	}
	return ev, n
}

func sgrMods(b int) Mod {
	var m Mod
	if b&4 != 0 {
		m |= ModShift
	}
	if b&8 != 0 {
		m |= ModAlt
	}
	if b&16 != 0 {
		m |= ModCtrl
	}
	return m
}

// decodeMods converts the wire encoding, which is the modifier bitmask plus one.
func decodeMods(v int) Mod {
	if v < 1 {
		return 0
	}
	return Mod(v - 1)
}

func parseParams(s string) []int {
	if s == "" {
		return nil
	}
	var out []int
	for _, f := range strings.Split(s, ";") {
		// Kitty may append :event-type to a parameter; we only want the value.
		if i := strings.IndexByte(f, ':'); i >= 0 {
			f = f[:i]
		}
		v, _ := strconv.Atoi(f)
		out = append(out, v)
	}
	return out
}

func skipOSC(buf []byte) (Event, int) {
	for i := 2; i < len(buf); i++ {
		if buf[i] == 0x07 {
			return nil, i + 1
		}
		if buf[i] == 0x1b && i+1 < len(buf) && buf[i+1] == '\\' {
			return nil, i + 2
		}
	}
	return nil, 0
}
