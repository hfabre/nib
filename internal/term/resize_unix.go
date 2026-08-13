//go:build !windows

package term

import (
	"os"
	"os/signal"
	"syscall"
)

// fatalSignals are the ones worth reacting to. SIGHUP is what arrives when an
// SSH connection drops, which is the case that costs unsaved work.
func fatalSignals() []os.Signal {
	return []os.Signal{syscall.SIGHUP, syscall.SIGTERM}
}

// watchResize reports window size changes from SIGWINCH.
func (t *Term) watchResize() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGWINCH)
	defer signal.Stop(ch)

	for {
		select {
		case <-ch:
			t.emitResize()
		case <-t.quit:
			return
		}
	}
}
