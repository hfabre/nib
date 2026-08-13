package term

import "testing"

// Every sequence below was captured from Ghostty by cmd/keydump, so these
// tests pin the parser to what the terminal actually sends.
func TestParseCapturedSequences(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want KeyEvent
	}{
		{"Ctrl+C", "\x1b[99;5u", KeyEvent{Code: CodeRune, R: 'c', Mods: ModCtrl}},
		{"Ctrl+V", "\x1b[118;5u", KeyEvent{Code: CodeRune, R: 'v', Mods: ModCtrl}},
		{"Ctrl+X", "\x1b[120;5u", KeyEvent{Code: CodeRune, R: 'x', Mods: ModCtrl}},
		{"Ctrl+Z", "\x1b[122;5u", KeyEvent{Code: CodeRune, R: 'z', Mods: ModCtrl}},
		{"Ctrl+S", "\x1b[115;5u", KeyEvent{Code: CodeRune, R: 's', Mods: ModCtrl}},
		{"Ctrl+Q", "\x1b[113;5u", KeyEvent{Code: CodeRune, R: 'q', Mods: ModCtrl}},
		{"Ctrl+F", "\x1b[102;5u", KeyEvent{Code: CodeRune, R: 'f', Mods: ModCtrl}},
		{"Ctrl+A", "\x1b[97;5u", KeyEvent{Code: CodeRune, R: 'a', Mods: ModCtrl}},
		{"Ctrl+W", "\x1b[119;5u", KeyEvent{Code: CodeRune, R: 'w', Mods: ModCtrl}},
		{"Ctrl+H", "\x1b[104;5u", KeyEvent{Code: CodeRune, R: 'h', Mods: ModCtrl}},
		{"Ctrl+D", "\x1b[100;5u", KeyEvent{Code: CodeRune, R: 'd', Mods: ModCtrl}},

		{"Cmd+C", "\x1b[99;9u", KeyEvent{Code: CodeRune, R: 'c', Mods: ModSuper}},
		{"Cmd+S", "\x1b[115;9u", KeyEvent{Code: CodeRune, R: 's', Mods: ModSuper}},
		{"Cmd+Z", "\x1b[122;9u", KeyEvent{Code: CodeRune, R: 'z', Mods: ModSuper}},
		{"Cmd+X", "\x1b[120;9u", KeyEvent{Code: CodeRune, R: 'x', Mods: ModSuper}},
		{"Cmd+Shift+Z", "\x1b[122;10u", KeyEvent{Code: CodeRune, R: 'z', Mods: ModSuper | ModShift}},

		{"Shift+Left", "\x1b[1;2D", KeyEvent{Code: CodeLeft, Mods: ModShift}},
		{"Shift+Right", "\x1b[1;2C", KeyEvent{Code: CodeRight, Mods: ModShift}},
		{"Shift+Up", "\x1b[1;2A", KeyEvent{Code: CodeUp, Mods: ModShift}},
		{"Shift+Down", "\x1b[1;2B", KeyEvent{Code: CodeDown, Mods: ModShift}},
		{"Ctrl+Shift+Left", "\x1b[1;6D", KeyEvent{Code: CodeLeft, Mods: ModShift | ModCtrl}},
		{"Shift+Home", "\x1b[1;2H", KeyEvent{Code: CodeHome, Mods: ModShift}},

		{"Option+Left", "\x1bb", KeyEvent{Code: CodeRune, R: 'b', Mods: ModAlt}},
		{"Option+Right", "\x1bf", KeyEvent{Code: CodeRune, R: 'f', Mods: ModAlt}},

		{"Cmd+Left", "\x01", KeyEvent{Code: CodeHome}},
		{"Cmd+Right", "\x05", KeyEvent{Code: CodeEnd}},
		{"Home", "\x1b[H", KeyEvent{Code: CodeHome}},
		{"End", "\x1b[F", KeyEvent{Code: CodeEnd}},
		{"PageUp", "\x1b[5~", KeyEvent{Code: CodePageUp}},
		{"PageDown", "\x1b[6~", KeyEvent{Code: CodePageDown}},

		{"Backspace", "\x7f", KeyEvent{Code: CodeBackspace}},
		{"Ctrl+Backspace", "\x1b[127;5u", KeyEvent{Code: CodeBackspace, Mods: ModCtrl}},
		{"Delete", "\x1b[3~", KeyEvent{Code: CodeDelete}},
		{"Enter", "\x0d", KeyEvent{Code: CodeEnter}},
		{"Shift+Enter", "\x1b[13;2u", KeyEvent{Code: CodeEnter, Mods: ModShift}},
		{"Tab", "\x09", KeyEvent{Code: CodeTab}},
		{"Shift+Tab", "\x1b[9;2u", KeyEvent{Code: CodeTab, Mods: ModShift}},
		{"Escape", "\x1b[27u", KeyEvent{Code: CodeEscape}},

		{"letter a", "a", KeyEvent{Code: CodeRune, R: 'a'}},
		{"accented", "é", KeyEvent{Code: CodeRune, R: 'é'}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ev, n := Parse([]byte(c.in))
			if n != len(c.in) {
				t.Fatalf("consumed %d of %d bytes", n, len(c.in))
			}
			got, ok := ev.(KeyEvent)
			if !ok {
				t.Fatalf("got %T, want KeyEvent", ev)
			}
			if got != c.want {
				t.Fatalf("got %+v want %+v", got, c.want)
			}
		})
	}
}

func TestParseKittyQueryReplyIsIgnored(t *testing.T) {
	ev, n := Parse([]byte("\x1b[?0u"))
	if ev != nil {
		t.Fatalf("got %+v, want it discarded", ev)
	}
	if n != 5 {
		t.Fatalf("consumed %d bytes", n)
	}
}

func TestParsePasteWholeInOneRead(t *testing.T) {
	in := "\x1b[200~hello world\x1b[201~"
	ev, n := Parse([]byte(in))
	p, ok := ev.(PasteEvent)
	if !ok {
		t.Fatalf("got %T", ev)
	}
	if p.Text != "hello world" {
		t.Fatalf("got %q", p.Text)
	}
	if n != len(in) {
		t.Fatalf("consumed %d of %d", n, len(in))
	}
}

// The probe saw a paste split across three reads, so an unterminated paste must
// consume nothing and wait rather than emit a truncated event.
func TestParsePasteWaitsForTerminator(t *testing.T) {
	if ev, n := Parse([]byte("\x1b[200~partial")); ev != nil || n != 0 {
		t.Fatalf("got %+v n=%d, want no event", ev, n)
	}
}

func TestParsePastePreservesNewlinesAndEscapes(t *testing.T) {
	ev, _ := Parse([]byte("\x1b[200~a\n\tb\x1b[201~"))
	p := ev.(PasteEvent)
	if p.Text != "a\n\tb" {
		t.Fatalf("got %q", p.Text)
	}
}

func TestParseIncompleteSequences(t *testing.T) {
	for _, in := range []string{"\x1b", "\x1b[", "\x1b[1;2", "\xc3"} {
		if ev, n := Parse([]byte(in)); ev != nil || n != 0 {
			t.Fatalf("%q: got %+v n=%d, want incomplete", in, ev, n)
		}
	}
}

func TestParseConsumesEventsInSequence(t *testing.T) {
	buf := []byte("\x1b[99;5uab\x1b[1;2D")
	var got []Event
	for len(buf) > 0 {
		ev, n := Parse(buf)
		if n == 0 {
			t.Fatal("stalled")
		}
		if ev != nil {
			got = append(got, ev)
		}
		buf = buf[n:]
	}
	if len(got) != 4 {
		t.Fatalf("got %d events: %+v", len(got), got)
	}
}

func TestParseMouse(t *testing.T) {
	cases := []struct {
		in   string
		want MouseEvent
	}{
		{"\x1b[<0;10;5M", MouseEvent{Kind: MousePress, Button: 0, X: 9, Y: 4}},
		{"\x1b[<0;10;5m", MouseEvent{Kind: MouseRelease, Button: 0, X: 9, Y: 4}},
		{"\x1b[<32;3;7M", MouseEvent{Kind: MouseDrag, Button: 0, X: 2, Y: 6}},
		{"\x1b[<64;1;1M", MouseEvent{Kind: MouseWheelUp, X: 0, Y: 0}},
		{"\x1b[<65;1;1M", MouseEvent{Kind: MouseWheelDown, X: 0, Y: 0}},
	}
	for _, c := range cases {
		ev, n := Parse([]byte(c.in))
		if n != len(c.in) {
			t.Fatalf("%q consumed %d", c.in, n)
		}
		got, ok := ev.(MouseEvent)
		if !ok {
			t.Fatalf("%q: got %T", c.in, ev)
		}
		if got != c.want {
			t.Fatalf("%q: got %+v want %+v", c.in, got, c.want)
		}
	}
}
