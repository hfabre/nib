# nib

> ⚠️ This project is entirely vibe-coded.

A small terminal editor for editing config files on remote servers and writing
git commit messages. Single static binary, no config file, no plugins.

It exists because `micro` does too much, and because copying text out of an
editor running over SSH should just work.

## Build

```sh
go build -o nib ./cmd/nib
```

Cross-compiles with no toolchain setup:

```sh
GOOS=linux GOARCH=amd64 go build -o nib-linux ./cmd/nib
```

Or download a prebuilt binary. Asset names carry no version, so these URLs are
stable and always resolve to the newest build:

```sh
# newest tagged release
curl -fL -o nib https://github.com/hfabre/nib/releases/latest/download/nib-linux-amd64

# newest commit on main
curl -fL -o nib https://github.com/hfabre/nib/releases/download/nightly/nib-linux-amd64
```

Substitute `linux-arm64`, `darwin-arm64`, `darwin-amd64`, `windows-amd64.exe` or
`windows-arm64.exe` as needed. `latest` skips the nightly pre-release, so it only
ever points at a tagged version.

The version is stamped into the binary rather than the filename, so
`nib --version` reports the tag or the exact commit a nightly came from. Verify
a download against the `SHA256SUMS` published alongside it.

### NixOS

The binary is statically linked, so no `autoPatchelf` or interpreter fixing is
needed — just install it. Pin a tag and its hash:

```nix
let
  nib = pkgs.stdenv.mkDerivation {
    pname = "nib";
    version = "0.1.0";
    src = pkgs.fetchurl {
      url = "https://github.com/hfabre/nib/releases/download/0.1.0/nib-linux-amd64";
      hash = "sha256-...";   # nix-prefetch-url the line above
    };
    dontUnpack = true;
    installPhase = "install -Dm755 $src $out/bin/nib";
  };
in
{
  environment.systemPackages = [ nib ];
  environment.variables.EDITOR = "nib";
}
```

Pin a **tag**, not `nightly`: a pinned hash and a URL whose content moves are a
contradiction, and Nix will either serve the stale cached copy or fail on
mismatch. Bumping the version is a two-line edit when you actually want a newer
build.

**Windows has never been run by hand.** It compiles and the test suite passes
there in CI, and that is the entire extent of the evidence. macOS and Linux are
used daily. The keyboard handling in particular is tuned to what a real terminal
was measured to send (see [Keyboard handling](#keyboard-handling)), and no
Windows terminal has been measured.

## Usage

```sh
nib [file]
export EDITOR=nib
```

A file that does not exist yet is fine; it is created on save.

### Editing a file on a machine where you cannot install anything

```sh
nib -s prod /etc/nginx/nginx.conf
```

`-s` takes anything ssh accepts, including a `~/.ssh/config` profile, so jump
hosts, keys and agents all behave as they do in a normal ssh session. The file
is streamed over ssh, edited locally with your own keymap and clipboard, and
written back on save. Nothing is installed on the far end — it only needs `sh`,
`cat` and `mktemp`, which any box running sshd already has.

Writing back deliberately avoids `scp` and `mv`. Both create a new file and
replace the original, silently resetting mode and owner and breaking hard links
and symlinks — which is exactly wrong for `/etc`. Instead the content is staged
in a remote temp file and then copied *through* the existing file, so its inode
survives, and a connection that dies mid-transfer cannot leave a half-written
config behind.

The first connection is made before the editor takes over the screen, so ssh
can still prompt for a passphrase normally. It leaves a shared connection open,
so saving later never has to ask again.

## Keys

Ctrl and Cmd are interchangeable everywhere except `A` and `E`, noted below.

| Key | Action |
| --- | --- |
| `Ctrl/Cmd+S` | save |
| `Ctrl+Q` | quit (asks once if there are unsaved changes) |
| `Ctrl/Cmd+C` / `X` | copy / cut selection |
| `Ctrl+V` | paste (local only — over SSH use the terminal's own paste key) |
| `Ctrl/Cmd+Z` | undo |
| `Cmd+Shift+Z`, `Ctrl+Shift+Z`, `Ctrl+Y` | redo |
| `Ctrl/Cmd+F` | search — type to match live, `Enter` for next, `Esc` to cancel |
| `Ctrl/Cmd+H` | replace all |
| `Ctrl/Cmd+G` | go to line number |
| `Ctrl+A` / `Ctrl+E` | line start / line end (readline, not select-all) |
| `Cmd+A` or `Ctrl+Shift+A` | select all |
| `Shift+arrows` | extend selection |
| `Option+←/→` | move by word |
| `Ctrl+W`, `Ctrl+Backspace` | delete word backwards |
| `Home`/`End`, `Cmd+←/→`, `fn+←/→` | line start / end |
| `PageUp`/`PageDown`, `fn+↑/↓` | page |
| mouse | click to position, drag to select, wheel to scroll |

Search is smart-case: an all-lowercase query matches any case, and any capital
letter makes it exact. Replace-all is a single undo step.

## Indentation

Tab inserts two spaces by default, but the style is detected per file rather
than configured, so editing never changes the convention of a file someone else
wrote. If the file already indents with tabs, Tab inserts a tab; if it indents
with four spaces, Tab inserts four. Makefiles and Go sources always use real
tabs, since a tab is part of the format there rather than a style preference.
The status bar shows what was detected (`sp2`, `sp4`, `tab`).

Enter reproduces the current line's indentation, adding one level after a line
ending in `:`, `{`, `[` or `(` — which covers YAML mappings, JSON and shell
blocks. Splitting a line inside its indentation adds nothing, since the text
moving down already carries it.

Backspace inside leading whitespace removes a whole indent level, snapping to
the nearest one if the line is off-grid. Past the indentation it is an ordinary
single-character delete.

### Fixing indentation that is already wrong

Select the lines and press `Tab` to shift the block right or `Shift+Tab` to
shift it left. The selection survives, so the shortcut repeats. This is the fix
for a block pasted at the wrong level, and it is one undo step.

There is deliberately no "reformat this file" command. For brace languages it
could be derived from bracket depth, but for indentation-structured formats —
YAML, and therefore compose files, the main thing this editor is for — the
indentation *is* the structure. Once it is wrong, the nesting it encoded is
unknowable, and any command claiming to restore it would be guessing. Shifting
lines the user selected is the honest version of the same operation.

Auto-indent deliberately does not apply to pasted text: bracketed paste already
carries the source's own indentation, and adding more is exactly the staircase
bug this editor avoids.

### Why Ctrl+A is not select-all

Line-start is used constantly when editing config files and select-all almost
never, and the `Ctrl+A` reflex comes from readline, which is active in every
shell. `Cmd+A` keeps the macOS meaning.

Note that Ghostty binds `Cmd+A` to its own screen select-all by default, so it
never reaches the editor — that highlights the whole terminal viewport rather
than your text, and the editor does not know about it. To make `Cmd+A` work
here, add to `~/.config/ghostty/config`:

```
keybind = super+a=unbind
```

## Clipboard over SSH

Copy emits an [OSC 52][osc52] escape sequence, which the terminal emulator on
your local machine intercepts and applies to your local clipboard. This travels
through SSH for free, because it is just bytes in the tty stream. When tmux is
detected the sequence is wrapped in tmux's passthrough envelope; tmux also needs
`set -g set-clipboard on`.

Paste deliberately does *not* use OSC 52. Terminals almost universally refuse
the read direction, since it would let any remote host exfiltrate your
clipboard. Instead, pasting works through your terminal's own paste key
(`Cmd+V`), which injects the text as input; the editor enables bracketed paste
so it arrives as one atomic chunk rather than hundreds of keystrokes, with no
auto-indent staircase and a single undo step.

`Ctrl+V` shells out to `pbcopy`/`wl-paste`/`xclip` and therefore only does
something useful when running locally.

Requires a terminal that supports OSC 52: Ghostty, iTerm2, kitty, WezTerm and
Alacritty all do. **macOS Terminal.app does not**, and no editor can work around
that.

## If your SSH connection drops

When the connection dies, sshd tears down the pty and every process in the
session gets SIGHUP, whose default action is immediate termination. Unsaved
work would simply be gone.

The editor catches SIGHUP and SIGTERM, and if the buffer is dirty it writes it
to `.<name>.nib-recover` beside the original file before exiting, falling
back to the temp directory if that location is not writable. The path is
printed to stderr, and the original file is never touched. Recovery is a plain
copy of the buffer, so `mv` it back or diff it against the original.

This is a rescue, not a substitute for a stable session. If your connections
drop often, run the editor inside `tmux` on the server so the session survives
independently of the link.

## Syntax highlighting

Provided by [Chroma][chroma] — pure Go, no cgo, around 300 languages. Files over
1 MB are left unhighlighted so typing stays responsive. Unrecognised file types
get no colour rather than a wrong guess.

`COMMIT_EDITMSG` and friends use a small custom lexer, since Pygments has no
gitcommit grammar and dimming the comment block matters for the main use case.

## Keyboard handling

The editor requests the [kitty keyboard protocol][kitty] (`CSI > 1 u`), which
disambiguates modifiers that legacy terminal encoding cannot express. That is
what makes `Cmd+S`, `Ctrl+Shift+A`, `Ctrl+Backspace` and a real `Escape` key
distinguishable at all. Terminals that do not implement it silently ignore the
request and send legacy sequences, which the parser also understands.

`cmd/keydump` is the throwaway probe used to capture what Ghostty actually
emits; `internal/term/key_test.go` asserts against those captured bytes. If a
key does not work in some other terminal, run the probe there and add the
sequence.

Three chords are consumed before any program can see them, and no editor can
reclaim them: `Cmd+A` and `Cmd+↑/↓` (Ghostty), and `Ctrl+←/→` (macOS Mission
Control).

## Deliberately absent

Not oversights, and not planned: plugins, a config file, themes, LSP, split
panes, a file tree, tabs, multiple cursors, soft line wrapping, macros, code
folding, autocomplete, git integration.

The point is that this stays finished.

## Layout

| Package | Role |
| --- | --- |
| `internal/buffer` | text, cursor positions, undo. No terminal knowledge. |
| `internal/term` | raw mode, escape-sequence parsing, events. |
| `internal/editor` | keymap, movement, selection, rendering. |
| `internal/syntax` | Chroma wrapper with a per-revision cache. |
| `internal/clipboard` | OSC 52 and native fallbacks. |
| `internal/remote` | reading and writing a file over ssh, for `-s`. |

Three units meet in the editor and must not be confused: byte offsets (what
regexps and files use), rune indices (what `buffer.Pos.Col` holds) and display
columns (what the screen uses, where a tab is up to 4 cells and a CJK rune is
2). `internal/editor/width.go` is the only place that converts between the last
two.

## License

MIT — see [LICENSE](LICENSE).

[osc52]: https://invisible-island.net/xterm/ctlseqs/ctlseqs.html#h3-Operating-System-Commands
[chroma]: https://github.com/alecthomas/chroma
[kitty]: https://sw.kovidgoyal.net/kitty/keyboard-protocol/
