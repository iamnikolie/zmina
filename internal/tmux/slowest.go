package tmux

import (
	"sync"
	"time"
)

// calls is the slowest tmux call since the last ResetSlowest. It is bookkeeping for the state lock's hold record
// (which call a long hold waited on): process-wide, so a call made by another goroutine counts too.
var calls struct {
	mu   sync.Mutex
	name string
	took time.Duration
	// n and total are every call since the last ResetSlowest: how many, and how long they took in all.
	n     int
	total time.Duration
}

// ResetSlowest forgets the slowest call so far, and the count of calls.
func ResetSlowest() {
	calls.mu.Lock()
	defer calls.mu.Unlock()

	calls.name, calls.took, calls.n, calls.total = "", 0, 0, 0
}

// Spent is how many tmux calls ran since ResetSlowest and how long they took in all.
func Spent() (int, time.Duration) {
	calls.mu.Lock()
	defer calls.mu.Unlock()

	return calls.n, calls.total
}

// Slowest is the tmux subcommand (list-panes, capture-pane, ...) of the slowest call since ResetSlowest and how
// long it took; empty when none ran.
func Slowest() (string, time.Duration) {
	calls.mu.Lock()
	defer calls.mu.Unlock()

	return calls.name, calls.took
}

// track starts timing a call with these arguments; the function it returns, run when the call ends, notes it.
func track(args []string) func() {
	start := time.Now()

	return func() {
		took := time.Since(start)

		calls.mu.Lock()
		defer calls.mu.Unlock()

		calls.n++
		calls.total += took

		if took > calls.took && len(args) > 0 {
			calls.name, calls.took = args[0], took
		}
	}
}
