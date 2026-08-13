//go:build windows

package term

import (
	"os"
	"syscall"
	"time"
)

// fatalSignals: Windows has no SIGHUP, so only termination is observable.
func fatalSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM}
}

// watchResize polls, because Windows consoles have no SIGWINCH equivalent
// reachable from Go without the console API.
func (t *Term) watchResize() {
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()

	w, h := t.Size()
	for {
		select {
		case <-tick.C:
			nw, nh := t.Size()
			if nw != w || nh != h {
				w, h = nw, nh
				t.emitResize()
			}
		case <-t.quit:
			return
		}
	}
}
