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

// Writing back must stage remotely first, then copy through the existing file
// so mode, owner and hard links survive. mv or scp would replace the inode.
func TestPushScriptStagesThenCopiesInPlace(t *testing.T) {
	s := pushScript("/etc/nginx/nginx.conf")

	if !strings.Contains(s, "mktemp") {
		t.Fatalf("no staging step, a dropped link could truncate the file: %s", s)
	}
	if strings.Contains(s, "mv ") {
		t.Fatalf("mv would replace the inode and lose mode and owner: %s", s)
	}
	if !strings.Contains(s, `cat "$t" > '/etc/nginx/nginx.conf'`) {
		t.Fatalf("does not write through the existing file: %s", s)
	}
	// The target is only touched once the content is fully on the far side.
	if strings.Index(s, "cat > ") > strings.Index(s, "cat \"$t\"") {
		t.Fatalf("stages after overwriting, defeating the point: %s", s)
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
