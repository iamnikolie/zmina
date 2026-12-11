package ledger

import (
	"errors"
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/task"
)

// checkWait follows only local task IDs under the ledger lock. A person or a
// different crew ends this walk. Remote cycles require fresh, separate reads.
func (l *Ledger) checkWait(id, on string) error {
	path := []string{id}
	seen := map[string]bool{id: true}
	for task.ValidID(on) {
		path = append(path, on)
		if seen[on] {
			return fmt.Errorf("circular wait: %s", strings.Join(path, " -> "))
		}
		seen[on] = true
		t, err := l.Store.Get(on)
		if errors.Is(err, task.ErrNotFound) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("checking wait on %s: %w", on, err)
		}
		if t.State != task.Waiting {
			return nil
		}
		on = t.On
	}
	return nil
}
