// Package clipboard copies text to the machine the user is sitting at, even
// when the editor runs on the far end of an SSH connection.
//
// Copy goes out as an OSC 52 escape sequence, which the local terminal
// emulator intercepts and applies to the local clipboard. Paste deliberately
// does not use OSC 52: terminals almost universally refuse the read direction,
// since it would let any remote host exfiltrate the clipboard. Pasting instead
// arrives as bracketed-paste input when the user hits their terminal's own
// paste key.
package clipboard

import (
	"encoding/base64"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// osc52Limit is the practical ceiling terminals accept in one sequence.
const osc52Limit = 74994

// Copy writes text to the clipboard. emit sends bytes to the terminal.
func Copy(text string, emit func(string)) {
	enc := base64.StdEncoding.EncodeToString([]byte(text))
	if len(enc) <= osc52Limit {
		emit(wrapForTmux("\x1b]52;c;" + enc + "\x07"))
	}
	if !overSSH() {
		native(text)
	}
}

// Paste reads the local clipboard, which only works when running locally.
// Remote sessions rely on the terminal's paste key instead.
func Paste() (string, bool) {
	if overSSH() {
		return "", false
	}
	for _, c := range pasteCmds() {
		out, err := exec.Command(c[0], c[1:]...).Output()
		if err == nil {
			return string(out), true
		}
	}
	return "", false
}

// tmux swallows escape sequences it does not recognise, so OSC 52 has to be
// wrapped in a passthrough envelope to reach the outer terminal.
func wrapForTmux(seq string) string {
	if os.Getenv("TMUX") == "" {
		return seq
	}
	return "\x1bPtmux;" + strings.ReplaceAll(seq, "\x1b", "\x1b\x1b") + "\x1b\\"
}

func overSSH() bool {
	return os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != ""
}

func native(text string) {
	for _, c := range copyCmds() {
		cmd := exec.Command(c[0], c[1:]...)
		cmd.Stdin = strings.NewReader(text)
		if cmd.Run() == nil {
			return
		}
	}
}

func copyCmds() [][]string {
	if runtime.GOOS == "darwin" {
		return [][]string{{"pbcopy"}}
	}
	return [][]string{
		{"wl-copy"},
		{"xclip", "-selection", "clipboard"},
		{"xsel", "--clipboard", "--input"},
	}
}

func pasteCmds() [][]string {
	if runtime.GOOS == "darwin" {
		return [][]string{{"pbpaste"}}
	}
	return [][]string{
		{"wl-paste", "--no-newline"},
		{"xclip", "-selection", "clipboard", "-o"},
		{"xsel", "--clipboard", "--output"},
	}
}
