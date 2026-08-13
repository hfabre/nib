// Package remote edits a file on a machine where this editor is not installed,
// by streaming the file over ssh and writing it back the same way.
//
// It shells out to the system ssh rather than speaking the protocol itself, so
// ~/.ssh/config profiles, jump hosts, agents and keys all behave exactly as
// they do in a normal ssh session.
package remote

import (
	"bytes"
	"crypto/rand"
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

// ssh runs a remote command.
//
// Whatever is passed here is reassembled by ssh into one string and handed to
// the user's *login* shell on the far side, which may be fish, csh or anything
// else. So only simple commands with no metacharacters may be sent: shell
// syntax belongs in a script piped to `sh` on stdin, never in this argument.
func (s *Session) ssh(remoteCmd ...string) *exec.Cmd {
	args := []string{
		"-o", "ControlMaster=auto",
		"-o", "ControlPath=" + s.ctl,
		"-o", "ControlPersist=60s",
		"--", s.host,
	}
	return exec.Command("ssh", append(args, remoteCmd...)...)
}

// Fetch reads the remote file. A file that does not exist yet is reported with
// exists=false rather than as an error, so a new file can be created.
func (s *Session) Fetch(path string) (data []byte, exists bool, err error) {
	// `sh -s` reads the script from stdin, so the login shell only ever sees
	// two harmless words. ssh still prompts for a passphrase on /dev/tty, not
	// stdin, so occupying stdin here does not break authentication.
	cmd := s.ssh("/bin/sh", "-s")
	cmd.Stdin = strings.NewReader(fetchScript(path))
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf

	if err := cmd.Run(); err != nil {
		if code(err) == missingCode {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("ssh %s: %s", s.host, firstLine(errBuf.String(), err))
	}
	return out.Bytes(), true, nil
}

// Push writes the file back, in two steps.
//
// The content is staged in a remote temp file and only then copied over the
// target, so a connection that dies mid-transfer cannot leave a half-written
// config behind. The copy is `cat >` rather than `mv` deliberately: it writes
// through the existing inode and so preserves the file's mode, owner and any
// hard links, which mv and scp would all quietly replace.
//
// It takes two round trips because the two steps need stdin for different
// things — the content, then the script — and both reuse the shared connection,
// so neither re-authenticates.
func (s *Session) Push(path string, data []byte) error {
	staging := stagingPath()

	// `dd of=<path>` takes its destination as an argument rather than through a
	// shell redirect, so this stays a simple command. The staging path is
	// generated from a fixed alphabet, so no shell can find anything to expand.
	up := s.ssh("dd", "of="+staging)
	up.Stdin = bytes.NewReader(data)
	var upErr bytes.Buffer
	up.Stderr = &upErr
	if err := up.Run(); err != nil {
		return fmt.Errorf("ssh %s: staging upload failed: %s",
			s.host, firstLine(upErr.String(), err))
	}

	fin := s.ssh("/bin/sh", "-s")
	fin.Stdin = strings.NewReader(installScript(staging, path))
	var finErr bytes.Buffer
	fin.Stderr = &finErr
	if err := fin.Run(); err != nil {
		return fmt.Errorf("ssh %s: %s", s.host, firstLine(finErr.String(), err))
	}
	return nil
}

// stagingPath is built from characters no shell treats specially, so it needs
// no quoting on the remote side.
func stagingPath() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("/tmp/nib-upload-%d", os.Getpid())
	}
	return fmt.Sprintf("/tmp/nib-upload-%x", b)
}

func fetchScript(path string) string {
	q := quote(path)
	return fmt.Sprintf("if [ -f %s ]; then cat -- %s; else exit %d; fi\n", q, q, missingCode)
}

// installScript runs under sh, so it can use real shell syntax. The staging
// file is removed whether or not the copy worked, and the copy's status is what
// the script reports.
func installScript(staging, target string) string {
	return fmt.Sprintf("cat -- %s > %s\nstatus=$?\nrm -f -- %s\nexit $status\n",
		quote(staging), quote(target), quote(staging))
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
