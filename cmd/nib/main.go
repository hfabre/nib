package main

import (
	"fmt"
	"os"

	"nib/internal/buffer"
	"nib/internal/editor"
	"nib/internal/remote"
	"nib/internal/term"
)

const usage = `usage: nib [-s host] [file]

  -s host   edit a file on another machine over ssh, without installing
            anything there. host is anything ssh accepts, including a
            ~/.ssh/config profile:  nib -s prod /etc/nginx/nginx.conf

  Ctrl/Cmd+S      save                 Ctrl+Q          quit
  Ctrl/Cmd+C/X    copy / cut           Ctrl+V          paste (local only)
  Ctrl/Cmd+Z      undo                 Cmd+Shift+Z     redo
  Ctrl/Cmd+F      search               Ctrl/Cmd+H      replace all
  Ctrl/Cmd+G      go to line
  Ctrl+A / Ctrl+E line start / end     Cmd+A           select all
  Option+left/right  move by word      Ctrl+W          delete word back
  Tab / Shift+Tab on a selection: shift the block right / left

Copy uses OSC 52, so it reaches your local clipboard over SSH. Paste over SSH
uses your terminal's own paste key.
`

// version is stamped at build time with -ldflags "-X main.version=...". It is
// how you tell which build is sitting on a given server.
var version = "dev"

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "-v" || os.Args[1] == "--version") {
		fmt.Println("nib", version)
		return
	}

	host, path, err := parseArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "nib:", err)
		fmt.Fprint(os.Stderr, "\n", usage)
		os.Exit(2)
	}
	if path == "" && host == "" && len(os.Args) > 1 {
		fmt.Print(usage) // -h / --help
		return
	}

	b, cleanup, err := load(host, path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "nib:", err)
		os.Exit(1)
	}
	defer cleanup()

	t, err := term.Open()
	if err != nil {
		fmt.Fprintln(os.Stderr, "nib:", err)
		os.Exit(1)
	}

	ed := editor.New(b, t)
	ed.Run(t.Events())

	// Restore the terminal before printing anything, or the message lands on
	// the alternate screen and vanishes with it.
	t.Close()
	for _, err := range []error{ed.Err(), t.Err()} {
		if err != nil {
			fmt.Fprintln(os.Stderr, "nib:", err)
			cleanup()
			os.Exit(1)
		}
	}
}

// parseArgs handles the tiny command line by hand. An empty host and path with
// arguments present means help was requested.
func parseArgs(args []string) (host, path string, err error) {
	for len(args) > 0 {
		switch args[0] {
		case "-h", "--help", "help":
			return "", "", nil
		case "-s", "--ssh":
			if len(args) < 2 {
				return "", "", fmt.Errorf("-s needs a host")
			}
			host, args = args[1], args[2:]
		default:
			if path != "" {
				return "", "", fmt.Errorf("only one file at a time")
			}
			path, args = args[0], args[1:]
		}
	}
	if host != "" && path == "" {
		return "", "", fmt.Errorf("-s %s needs a remote file path", host)
	}
	return host, path, nil
}

func load(host, path string) (*buffer.Buffer, func(), error) {
	if host == "" {
		if path == "" {
			return buffer.New(), func() {}, nil
		}
		b, err := buffer.Open(path)
		return b, func() {}, err
	}

	// The fetch runs before the terminal goes into raw mode, so ssh can still
	// prompt for a passphrase normally. The shared connection it leaves behind
	// means saving later will not need to ask again.
	sess := remote.Dial(host)
	data, exists, err := sess.Fetch(path)
	if err != nil {
		sess.Close()
		return nil, nil, err
	}
	if !exists {
		fmt.Fprintf(os.Stderr, "nib: %s:%s does not exist yet, it will be created on save\n", host, path)
	}

	b, err := buffer.NewRemote(host+":"+path, data, func(text string) error {
		return sess.Push(path, []byte(text))
	})
	if err != nil {
		sess.Close()
		return nil, nil, err
	}
	return b, sess.Close, nil
}
