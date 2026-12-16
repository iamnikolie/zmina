//go:build slow

// A wait on the real clock: another run closes the task while the command looks every few milliseconds. A loaded machine
// stretches the time it takes, so this runs in make test and make test-slow, not in the fast gate (see AGENTS.md, the slow tag);
// the fast gate has the same wait on a clock that spends no time, with the other run in its pauses.

package cmd

import (
	"bytes"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/tasking"
	"github.com/iamnikolie/zmina/internal/crew"
)

// TestTaskNewWaitHoldsNoLockWhileItWaits: on the real clock, another process closes the task, which takes the state lock; the
// wait looks every few milliseconds and ends at once.
func TestTaskNewWaitHoldsNoLockWhileItWaits(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	as(t, "")

	first, last := tasking.TaskWaitFirst, tasking.TaskWaitLast
	tasking.TaskWaitFirst, tasking.TaskWaitLast = 5*time.Millisecond, 20*time.Millisecond

	t.Cleanup(func() { tasking.TaskWaitFirst, tasking.TaskWaitLast = first, last })

	var wg sync.WaitGroup

	wg.Add(1)

	go func() {
		defer wg.Done()

		// The task is there once the command has filed it.
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if c, err := crew.Load(file); err == nil {
				if got, err := cli.TaskStore(c).Get("T-1"); err == nil && got.ID == "T-1" {
					break
				}
			}
		}

		time.Sleep(100 * time.Millisecond)

		var out, errb bytes.Buffer

		root := NewRoot(&out, &errb)
		root.SetArgs([]string{"--crew", file, "task", "done", "T-1", "--note", "it is 12"})
		assert.NoError(t, root.Execute(), errb.String())
	}()

	var out, errb bytes.Buffer

	root := NewRoot(&out, &errb)
	root.SetArgs([]string{"--crew", file, "task", "new", "dev", "How", "many?", "--wait", "30s"})

	started := time.Now()
	require.NoError(t, root.Execute(), errb.String())
	wg.Wait()

	assert.Equal(t, "it is 12\n", out.String())
	assert.Less(t, time.Since(started), 20*time.Second)
}
