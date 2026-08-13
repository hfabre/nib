package syntax

import (
	"strings"
	"testing"
)

func TestLanguageDetection(t *testing.T) {
	cases := map[string]string{
		"docker-compose.yml":    "YAML",
		"/etc/foo/config.yaml":  "YAML",
		"Cargo.toml":            "TOML",
		"package.json":          "JSON",
		"deploy.sh":             "Bash",
		"Dockerfile":            "Docker",
		"README.md":             "markdown",
		"main.py":               "Python",
		"lib.rs":                "Rust",
		"main.go":               "Go",
		"/tmp/x/COMMIT_EDITMSG": "gitcommit",
		"/tmp/x/MERGE_MSG":      "gitcommit",
	}
	for path, want := range cases {
		if got := New(path).Language(); got != want {
			t.Errorf("%s: got %s, want %s", path, got, want)
		}
	}
}

func TestUnknownFileIsPlain(t *testing.T) {
	if got := New("mystery.xyzzy").Language(); got != "plain" {
		t.Fatalf("got %s, want plain", got)
	}
}

// styles lexes text and returns the per-rune styles of one line.
func styles(t *testing.T, path, text string, line int) []string {
	t.Helper()
	h := New(path)
	h.Update(text, 1)
	got := h.Line(line)
	if got == nil {
		t.Fatalf("no styles for line %d of %s", line, path)
	}
	return got
}

func TestYAMLKeyStringAndComment(t *testing.T) {
	s := styles(t, "x.yml", "image: \"nginx\" # note\n", 0)
	if s[0] != Key {
		t.Errorf("key: got %q want %q", s[0], Key)
	}
	if s[7] != String {
		t.Errorf("string: got %q want %q", s[7], String)
	}
	if s[15] != Comment {
		t.Errorf("comment: got %q want %q", s[15], Comment)
	}
}

// The case that broke the hand-written rules: a '#' inside a string is not a
// comment. A real lexer gets this right for free.
func TestHashInsideStringIsNotAComment(t *testing.T) {
	s := styles(t, "x.yml", "key: \"a # b\"\n", 0)
	if s[8] != String {
		t.Errorf("got %q want %q", s[8], String)
	}
}

func TestQuoteInsideCommentIsNotAString(t *testing.T) {
	s := styles(t, "x.yml", "# say \"hi\" here\n", 0)
	for i, st := range s {
		if st != Comment {
			t.Fatalf("rune %d is %q, want the whole line commented", i, st)
		}
	}
}

func TestPythonKeywordAndString(t *testing.T) {
	s := styles(t, "m.py", "def greet():\n    return \"hi\"\n", 0)
	if s[0] != Keyword {
		t.Errorf("def: got %q want %q", s[0], Keyword)
	}
	if s[4] != Name {
		t.Errorf("function name: got %q want %q", s[4], Name)
	}
}

func TestGitCommitComments(t *testing.T) {
	text := "fix: the subject\n\n# Please enter the commit message\n"
	s := styles(t, "/x/COMMIT_EDITMSG", text, 2)
	if s[0] != Comment {
		t.Errorf("comment line: got %q want %q", s[0], Comment)
	}
	subject := styles(t, "/x/COMMIT_EDITMSG", text, 0)
	if subject[0] != "" {
		t.Errorf("subject should be unstyled, got %q", subject[0])
	}
}

// Styles are indexed per rune, so a multi-byte line must not shift colours.
func TestMultibyteLineStaysAligned(t *testing.T) {
	line := "# héllo → wörld"
	s := styles(t, "x.yml", line+"\n", 0)
	if len(s) != len([]rune(line)) {
		t.Fatalf("got %d styles for %d runes", len(s), len([]rune(line)))
	}
	for i, st := range s {
		if st != Comment {
			t.Fatalf("rune %d is %q, want comment", i, st)
		}
	}
}

func TestLineCountMatchesText(t *testing.T) {
	text := "a: 1\nb: 2\nc: 3"
	h := New("x.yml")
	h.Update(text, 1)
	for i := 0; i < 3; i++ {
		if h.Line(i) == nil {
			t.Fatalf("line %d missing", i)
		}
	}
}

// Line must be safe for rows past the end, since the renderer draws a fixed
// number of rows regardless of file length.
func TestLineOutOfRangeIsNil(t *testing.T) {
	h := New("x.yml")
	h.Update("a: 1\n", 1)
	if h.Line(99) != nil || h.Line(-1) != nil {
		t.Fatal("out-of-range lines should be nil")
	}
}

func TestUpdateSkipsWhenRevUnchanged(t *testing.T) {
	h := New("x.yml")
	h.Update("key: 1\n", 7)
	first := h.Line(0)

	h.Update("totally: different\n", 7) // same rev, must be ignored
	if got := h.Line(0); len(got) != len(first) {
		t.Fatal("Update re-lexed despite an unchanged rev")
	}

	h.Update("totally: different\n", 8)
	if len(h.Line(0)) == len(first) {
		t.Fatal("Update ignored a changed rev")
	}
}

// Very large files fall back to no highlighting rather than lagging on typing.
func TestOversizeFileIsNotHighlighted(t *testing.T) {
	h := New("x.yml")
	h.Update(strings.Repeat("key: value\n", (maxBytes/11)+100), 1)
	if h.Line(0) != nil {
		t.Fatal("expected highlighting to be skipped")
	}
}

func TestNilHighlighterIsSafe(t *testing.T) {
	var h *Highlighter
	h.Update("anything", 1)
	if h.Line(0) != nil {
		t.Fatal("nil highlighter should return nil")
	}
	if h.Language() != "plain" {
		t.Fatal("nil highlighter should report plain")
	}
}
