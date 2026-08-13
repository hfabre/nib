package remote

import (
	"strings"
	"testing"
)

// A path with shell metacharacters must reach the remote side intact rather
// than being expanded, or `nib -s box '/tmp/$(reboot)'` would be a
// command injection.
func TestQuoteNeutralisesShellMetacharacters(t *testing.T) {
	cases := map[string]string{
		"/etc/nginx.conf": `'/etc/nginx.conf'`,
		"/tmp/a b":        `'/tmp/a b'`,
		"/tmp/$(reboot)":  `'/tmp/$(reboot)'`,
		"/tmp/`reboot`":   "'/tmp/`reboot`'",
		"/tmp/a;rm -rf /": `'/tmp/a;rm -rf /'`,
		"/tmp/a&&b":       `'/tmp/a&&b'`,
		"/tmp/*":          `'/tmp/*'`,
		"/tmp/~/x":        `'/tmp/~/x'`,
		`/tmp/it's`:       `'/tmp/it'\''s'`,
	}
	for in, want := range cases {
		if got := quote(in); got != want {
			t.Errorf("quote(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestFetchScriptReportsMissingFileDistinctly(t *testing.T) {
	s := fetchScript("/etc/hosts")
	if !strings.Contains(s, "'/etc/hosts'") {
		t.Fatalf("path not quoted: %s", s)
	}
	if !strings.Contains(s, "exit 66") {
		t.Fatalf("missing-file exit code absent: %s", s)
	}
	// 255 is ssh's own failure code and must not be reused for "not found".
	if missingCode == 255 {
		t.Fatal("missing-file code collides with ssh's failure code")
	}
}

// Writing back must copy through the existing file so mode, owner and hard
// links survive. mv or scp would replace the inode.
func TestInstallScriptCopiesInPlace(t *testing.T) {
	s := installScript("/tmp/nib-upload-abc", "/etc/nginx/nginx.conf")

	if strings.Contains(s, "mv ") {
		t.Fatalf("mv would replace the inode and lose mode and owner: %s", s)
	}
	if !strings.Contains(s, `cat -- '/tmp/nib-upload-abc' > '/etc/nginx/nginx.conf'`) {
		t.Fatalf("does not write through the existing file: %s", s)
	}
	// The staging file must go even when the copy fails, and the copy's status
	// must be what the script reports, not rm's.
	if !strings.Contains(s, "rm -f -- '/tmp/nib-upload-abc'") {
		t.Fatalf("leaves the staging file behind: %s", s)
	}
	if !strings.Contains(s, "exit $status") {
		t.Fatalf("reports rm's status instead of the copy's: %s", s)
	}
}

// The staging path is embedded in an ssh command line that some unknown login
// shell will parse, so it must contain nothing any shell treats specially.
func TestStagingPathNeedsNoQuoting(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		p := stagingPath()
		if strings.ContainsAny(p, " \t'\"$`\\*?[]{}();&|<>~#!\n") {
			t.Fatalf("staging path needs quoting: %q", p)
		}
		seen[p] = true
	}
	if len(seen) < 50 {
		t.Fatal("staging paths collide, so concurrent saves could clobber each other")
	}
}

func TestSanitiseMakesUsableSocketNames(t *testing.T) {
	for _, in := range []string{"user@host", "host:22", "a/b", "a b"} {
		got := sanitise(in)
		if strings.ContainsAny(got, "/: @") {
			t.Errorf("sanitise(%q) = %q, still unusable in a path", in, got)
		}
	}
}

func TestDialUsesDistinctControlSocketPerHost(t *testing.T) {
	a, b := Dial("prod"), Dial("staging")
	if a.ctl == b.ctl {
		t.Fatal("two hosts share one control socket")
	}
	if a.ctl == "" {
		t.Fatal("no control socket configured, so every save would re-authenticate")
	}
}

// The failure this guards against: once the editor owns the terminal, an ssh
// prompt is invisible and swallows the keyboard, so saving must be incapable of
// prompting. Everything after the initial connection therefore runs with
// BatchMode, and the connection itself must outlive an editing session rather
// than expiring under it.
func TestOperationsAfterConnectCannotPrompt(t *testing.T) {
	s := Dial("box")
	args := s.ssh("/bin/sh", "-s").Args

	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "BatchMode=yes") {
		t.Fatalf("a save could prompt into a raw-mode terminal: %v", args)
	}
	if !strings.Contains(joined, "ControlMaster=no") {
		t.Fatalf("this could open its own connection and authenticate again: %v", args)
	}
	// ControlPersist would let the shared connection expire mid-edit, which is
	// what caused the mid-session passphrase prompts.
	if strings.Contains(joined, "ControlPersist") {
		t.Fatalf("connection can expire during an edit: %v", args)
	}
}
