// Package remote edits a file on a machine where this editor is not installed,
// by streaming the file over ssh and writing it back the same way.
//
// It shells out to the system ssh rather than speaking the protocol itself, so
// ~/.ssh/config profiles, jump hosts, agents and keys all behave exactly as
// they do in a normal ssh session.
package remote

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// missingCode is the exit status the probe uses for "file is not there", kept
// clear of the codes ssh itself returns (255) and of common shell errors.
const missingCode = 66

type Session struct {
	host string
	ctl  string // ControlPath socket, so one authentication covers every command
}

// Dial prepares a session. Nothing connects until the first command; the shared
// control socket means a password or passphrase is asked for once, during the
// initial fetch, rather than later when the editor owns the screen and a prompt
// would be invisible.
func Dial(host string) *Session {
	sock := filepath.Join(os.TempDir(),
		fmt.Sprintf("nib-%s-%d", sanitise(host), os.Getpid()))
	return &Session{host: host, ctl: sock}
}

func (s *Session) Close() {
	if s.ctl == "" {
		return
	}
	// Best effort: tell the master to exit so no socket is left behind.
	exec.Command("ssh", "-o", "ControlPath="+s.ctl, "-O", "exit", s.host).Run()
	os.Remove(s.ctl)
}

func (s *Session) ssh(remoteCmd string) *exec.Cmd {
	return exec.Command("ssh",
		"-o", "ControlMaster=auto",
		"-o", "ControlPath="+s.ctl,
		"-o", "ControlPersist=60s",
		"--", s.host, remoteCmd)
}

// Fetch reads the remote file. A file that does not exist yet is reported with
// exists=false rather than as an error, so a new file can be created.
func (s *Session) Fetch(path string) (data []byte, exists bool, err error) {
	cmd := s.ssh(fetchScript(path))
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	// stdin stays attached so ssh can still prompt for a passphrase here.
	cmd.Stdin = os.Stdin

	if err := cmd.Run(); err != nil {
		if code(err) == missingCode {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("ssh %s: %s", s.host, firstLine(errBuf.String(), err))
	}
	return out.Bytes(), true, nil
}

// Push writes the file back.
//
// The content is staged in a remote temp file and only then copied over the
// target, so a connection that dies mid-transfer cannot leave a half-written
// config behind. The copy is `cat >` rather than `mv` deliberately: it writes
// through the existing inode and so preserves the file's mode, owner and any
// hard links, which mv and scp would all quietly replace.
func (s *Session) Push(path string, data []byte) error {
	cmd := s.ssh(pushScript(path))
	cmd.Stdin = bytes.NewReader(data)
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("ssh %s: %s", s.host, firstLine(errBuf.String(), err))
	}
	return nil
}

func fetchScript(path string) string {
	q := quote(path)
	return fmt.Sprintf("if [ -f %s ]; then cat -- %s; else exit %d; fi", q, q, missingCode)
}

func pushScript(path string) string {
	q := quote(path)
	return fmt.Sprintf(
		`t=$(mktemp) && cat > "$t" && cat "$t" > %s && rm -f "$t"`, q)
}

// quote wraps a path for the remote shell. Single quotes disable every form of
// expansion, so only an embedded single quote needs care.
func quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func sanitise(host string) string {
	return strings.Map(func(r rune) rune {
		if r == '/' || r == ':' || r == '@' || r == ' ' {
			return '-'
		}
		return r
	}, host)
}

func code(err error) int {
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode()
	}
	return -1
}

func firstLine(stderr string, fallback error) string {
	for _, l := range strings.Split(stderr, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return fallback.Error()
}
