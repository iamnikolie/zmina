package task

import (
	"sync"
	"time"
)

// scans is every read of a whole task directory since the last ResetScans, and their time in all: bookkeeping for the
// state lock's hold record (how much of a long hold went to reading the ledger). Process-wide, as tmux's calls are.
var scans struct {
	mu    sync.Mutex
	n     int
	total time.Duration
}

// ResetScans forgets the reads counted so far.
func ResetScans() {
	scans.mu.Lock()
	defer scans.mu.Unlock()

	scans.n, scans.total = 0, 0
}

// Scans is how many whole-directory reads ran since ResetScans and how long they took in all.
func Scans() (int, time.Duration) {
	scans.mu.Lock()
	defer scans.mu.Unlock()

	return scans.n, scans.total
}

// scanned counts one whole-directory read that started at start.
func scanned(start time.Time) {
	took := time.Since(start)

	scans.mu.Lock()
	defer scans.mu.Unlock()

	scans.n++
	scans.total += took
}
