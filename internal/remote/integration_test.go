//go:build !windows

package remote

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// stubSSH puts a fake ssh on PATH that behaves like the real one: it joins the
// remote command back into a single string and runs it through a login shell.
// That is what makes remote shell syntax matter, so the stub has to do it too.
func stubSSH(t *testing.T) { stubSSHWith(t, "sh") }

// stubSSHFish is the regression test for the real failure: a login shell that
// is not POSIX. `if [ -f x ]; then ...; fi` is a syntax error in fish, so any
// shell syntax smuggled into the ssh command line breaks there.
func stubSSHFish(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("fish"); err != nil {
		t.Skip("fish not installed")
	}
	stubSSHWith(t, "fish")
}

func stubSSHWith(t *testing.T, loginShell string) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\n" +
		"# Skip ssh's own options and the host, exactly up to the -- separator.\n" +
		"while [ $# -gt 0 ] && [ \"$1\" != \"--\" ]; do shift; done\n" +
		"shift 2\n" +
		"# Real ssh joins the remaining words and hands them to the login shell.\n" +
		"exec " + loginShell + " -c \"$*\"\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func inodeOf(t *testing.T, path string) uint64 {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Sys().(*syscall.Stat_t).Ino
}

func TestFetchReadsRemoteFile(t *testing.T) {
	stubSSH(t)
	p := filepath.Join(t.TempDir(), "nginx.conf")
	os.WriteFile(p, []byte("server {\n  listen 80;\n}\n"), 0o644)

	data, exists, err := Dial("box").Fetch(p)
	if err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Fatal("existing file reported as missing")
	}
	if string(data) != "server {\n  listen 80;\n}\n" {
		t.Fatalf("got %q", data)
	}
}

func TestFetchMissingFileIsNotAnError(t *testing.T) {
	stubSSH(t)
	p := filepath.Join(t.TempDir(), "nope.conf")

	_, exists, err := Dial("box").Fetch(p)
	if err != nil {
		t.Fatalf("missing file should not be an error: %v", err)
	}
	if exists {
		t.Fatal("reported a file that is not there")
	}
}

// The reason Push streams through cat instead of using scp or mv: a config
// file's mode, owner and inode must survive an edit.
func TestPushPreservesModeAndInode(t *testing.T) {
	stubSSH(t)
	p := filepath.Join(t.TempDir(), "app.conf")
	if err := os.WriteFile(p, []byte("old\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	beforeIno := inodeOf(t, p)

	if err := Dial("box").Push(p, []byte("new content\n")); err != nil {
		t.Fatal(err)
	}

	got, _ := os.ReadFile(p)
	if string(got) != "new content\n" {
		t.Fatalf("content %q", got)
	}
	fi, _ := os.Stat(p)
	if fi.Mode().Perm() != 0o640 {
		t.Fatalf("mode became %v, want 0640", fi.Mode().Perm())
	}
	if got := inodeOf(t, p); got != beforeIno {
		t.Fatalf("inode changed (%d -> %d): hard links and ACLs would be lost",
			beforeIno, got)
	}
}

// A symlinked config must still be a symlink afterwards, pointing at a target
// that received the edit.
func TestPushThroughSymlinkKeepsTheLink(t *testing.T) {
	stubSSH(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "available.conf")
	link := filepath.Join(dir, "enabled.conf")
	os.WriteFile(target, []byte("old\n"), 0o644)
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}

	if err := Dial("box").Push(link, []byte("new\n")); err != nil {
		t.Fatal(err)
	}

	fi, _ := os.Lstat(link)
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the symlink was replaced by a regular file")
	}
	got, _ := os.ReadFile(target)
	if string(got) != "new\n" {
		t.Fatalf("target holds %q", got)
	}
}

func TestPushCreatesFileThatDoesNotExistYet(t *testing.T) {
	stubSSH(t)
	p := filepath.Join(t.TempDir(), "brand-new.yml")

	if err := Dial("box").Push(p, []byte("a: 1\n")); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(p)
	if string(got) != "a: 1\n" {
		t.Fatalf("got %q", got)
	}
}

// Paths that look like shell syntax must be treated as filenames.
func TestPathsWithShellMetacharactersRoundTrip(t *testing.T) {
	stubSSH(t)
	dir := t.TempDir()
	for _, name := range []string{"a b.conf", "it's.conf", "a;b.conf", "a$(x).conf"} {
		p := filepath.Join(dir, name)
		if err := Dial("box").Push(p, []byte("ok\n")); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		data, exists, err := Dial("box").Fetch(p)
		if err != nil || !exists {
			t.Fatalf("%s: exists=%v err=%v", name, exists, err)
		}
		if string(data) != "ok\n" {
			t.Fatalf("%s: got %q", name, data)
		}
	}
}

func TestFetchReportsConnectionFailure(t *testing.T) {
	dir := t.TempDir()
	// An ssh that always fails, as if the host were unreachable.
	os.WriteFile(filepath.Join(dir, "ssh"),
		[]byte("#!/bin/sh\necho 'ssh: connect to host box port 22: Connection refused' >&2\nexit 255\n"), 0o755)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	_, _, err := Dial("box").Fetch("/etc/hosts")
	if err == nil {
		t.Fatal("expected an error")
	}
	if got := err.Error(); !strings.Contains(got, "Connection refused") {
		t.Fatalf("error should surface ssh's own message, got %q", got)
	}
}

// The bug this guards against: ssh hands the remote command to the user's login
// shell, and `if [ -f x ]; then ...; fi` is a syntax error in fish. Shell syntax
// must therefore travel to `sh` on stdin, never on the ssh command line.
func TestWorksWhenLoginShellIsNotPosix(t *testing.T) {
	stubSSHFish(t)

	dir := t.TempDir()
	existing := filepath.Join(dir, "compose.yml")
	if err := os.WriteFile(existing, []byte("services:\n  web:\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	beforeIno := inodeOf(t, existing)

	data, exists, err := Dial("box").Fetch(existing)
	if err != nil {
		t.Fatalf("fetch under fish: %v", err)
	}
	if !exists || string(data) != "services:\n  web:\n" {
		t.Fatalf("exists=%v data=%q", exists, data)
	}

	if err := Dial("box").Push(existing, []byte("services:\n  web:\n    image: nginx\n")); err != nil {
		t.Fatalf("push under fish: %v", err)
	}
	got, _ := os.ReadFile(existing)
	if string(got) != "services:\n  web:\n    image: nginx\n" {
		t.Fatalf("got %q", got)
	}
	if inodeOf(t, existing) != beforeIno {
		t.Fatal("inode changed, so mode and owner were not preserved")
	}

	// A missing file must still be detected, not reported as a shell error.
	if _, exists, err := Dial("box").Fetch(filepath.Join(dir, "nope.yml")); err != nil || exists {
		t.Fatalf("missing file under fish: exists=%v err=%v", exists, err)
	}
}

// No staging file may survive a successful push, on any login shell.
func TestPushLeavesNoStagingFile(t *testing.T) {
	stubSSH(t)
	p := filepath.Join(t.TempDir(), "f.conf")
	os.WriteFile(p, []byte("old\n"), 0o644)

	if err := Dial("box").Push(p, []byte("new\n")); err != nil {
		t.Fatal(err)
	}
	leftovers, _ := filepath.Glob("/tmp/nib-upload-*")
	if len(leftovers) > 0 {
		t.Fatalf("staging files left behind: %v", leftovers)
	}
}
