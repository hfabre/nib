// Package syntax colours the buffer using Chroma's lexers.
//
// Chroma is pure Go, so the single-binary property survives, and it brings
// ~300 languages that are somebody else's job to maintain. The alternative,
// hand-written regex rules, only ever covers the languages you thought of.
package syntax

import (
	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
)

// ANSI colours from the 16-colour palette, so they inherit whatever theme the
// user's terminal already uses instead of fighting it.
const (
	Comment = "\x1b[90m"
	String  = "\x1b[32m"
	Number  = "\x1b[35m"
	Keyword = "\x1b[34m"
	Key     = "\x1b[36m"
	Name    = "\x1b[33m"
)

// maxBytes caps highlighting. Above it, every keystroke would re-lex the whole
// file and typing would visibly lag; plain text is better than a slow editor.
const maxBytes = 1 << 20

// gitCommit is the one lexer worth defining by hand: Pygments has none, and
// dimming the comment block matters because git is the main use for this
// editor.
var gitCommit = chroma.MustNewLexer(
	&chroma.Config{
		Name:      "gitcommit",
		Aliases:   []string{"gitcommit"},
		Filenames: []string{"COMMIT_EDITMSG", "MERGE_MSG", "TAG_EDITMSG", "SQUASH_MSG"},
	},
	func() chroma.Rules {
		return chroma.Rules{"root": {
			{Pattern: `^#[^\n]*`, Type: chroma.Comment},
			{Pattern: `[^\n]+`, Type: chroma.Text},
			{Pattern: `\n`, Type: chroma.TextWhitespace},
		}}
	},
)

func init() { lexers.Register(gitCommit) }

// Highlighter caches one style per rune, recomputed only when the buffer
// actually changes.
type Highlighter struct {
	lexer chroma.Lexer
	lines [][]string
	rev   int
	valid bool
}

// New selects a lexer from the file name. An unrecognised name yields a
// Highlighter that styles nothing, which is better than guessing wrong.
func New(path string) *Highlighter {
	return &Highlighter{lexer: lexers.Match(path), rev: -1}
}

// Language reports the lexer's name, or "plain" when nothing matched.
func (h *Highlighter) Language() string {
	if h == nil || h.lexer == nil {
		return "plain"
	}
	return h.lexer.Config().Name
}

// Update re-lexes when rev differs from the last call. text must use \n line
// endings; the lexers assume it.
func (h *Highlighter) Update(text string, rev int) {
	if h == nil || h.lexer == nil || rev == h.rev {
		return
	}
	h.rev = rev
	h.lines, h.valid = nil, false

	if len(text) > maxBytes {
		return
	}
	it, err := h.lexer.Tokenise(nil, text)
	if err != nil {
		return
	}

	cur := []string{}
	for _, tok := range it.Tokens() {
		style := styleFor(tok.Type)
		for _, r := range tok.Value {
			if r == '\n' {
				h.lines = append(h.lines, cur)
				cur = nil
				continue
			}
			cur = append(cur, style)
		}
	}
	h.lines = append(h.lines, cur)
	h.valid = true
}

// Line returns the styles for one line, or nil when highlighting is off. The
// caller must tolerate a short slice: it indexes defensively because the cache
// can lag the buffer by one edit.
func (h *Highlighter) Line(i int) []string {
	if h == nil || !h.valid || i < 0 || i >= len(h.lines) {
		return nil
	}
	return h.lines[i]
}

// styleFor collapses Chroma's several hundred token types onto the handful of
// colours a terminal editor can usefully show.
func styleFor(t chroma.TokenType) string {
	switch t {
	case chroma.NameTag, chroma.NameAttribute, chroma.NameProperty, chroma.NameLabel:
		return Key
	case chroma.NameFunction, chroma.NameClass, chroma.NameBuiltin, chroma.NameNamespace:
		return Name
	}

	switch t.Category() {
	case chroma.Comment:
		return Comment
	case chroma.Keyword:
		return Keyword
	case chroma.Literal:
		switch t.SubCategory() {
		case chroma.LiteralString:
			return String
		case chroma.LiteralNumber:
			return Number
		}
	case chroma.Error:
		return ""
	}
	return ""
}
