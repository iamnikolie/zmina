package shift

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/task"
)

// An instance works T-1, handed to its session, with T-2 queued at it. While T-1's file does not read, the ledger lists
// only T-2: the instance looks as if it held no task of this session and one queued, the way a seat idle in another
// conversation does. The beat must not take it down to start T-2 on that read (the shift simulator's loss L-154: the seat
// went down mid-work). Once the file reads again it is busy on T-1, and it goes down only after T-1 closes.
func TestAnInstanceIsNotTakenDownOnALedgerReadInPart(t *testing.T) {
	breaks := map[string]func(t *testing.T, path string){
		"malformed": func(t *testing.T, path string) {
			require.NoError(t, os.WriteFile(path, []byte("{"), 0o600))
		},
		"not permitted": func(t *testing.T, path string) {
			if os.Geteuid() == 0 {
				t.Skip("root reads a file of mode 0")
			}

			require.NoError(t, os.Chmod(path, 0))
		},
	}

	for how, breakFile := range breaks {
		t.Run(how, func(t *testing.T) {
			f := reconciling(t, "reconcile: {assign: true}\n", instancesCrew)
			require.NoError(t, f.s.Up("dev#2"))

			handed := openTask("T-1", "dev#2")
			handed.Delivery = &task.Delivery{Role: "dev#2", QueuedAt: *f.now}
			queued := openTask("T-2", "dev#2")
			queued.Created = f.now.Add(time.Minute)
			f.holds("dev#2", handed, queued)

			store := &task.Store{Dir: t.TempDir()}
			for _, tk := range f.tk.list {
				require.NoError(t, store.Put(tk))
			}

			f.s.Tasks = store

			*f.now = f.now.Add(5 * time.Minute)
			f.status("dev#2", "idle", *f.now)
			require.Empty(t, f.s.Spent(), "busy on the task handed to this session")

			path := filepath.Join(store.Dir, "T-1.json")
			whole, err := os.ReadFile(path)
			require.NoError(t, err)

			breakFile(t, path)
			t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

			for range 3 {
				*f.now = f.now.Add(time.Minute)
				for _, line := range f.s.Tick() {
					assert.NotContains(t, line, "dev#2: down", "never down while T-1 does not read")
				}
			}

			assert.True(t, f.tm.Has("dev#2"), "still up on T-1")
			assert.False(t, f.ev.has("dev#2", "instance-down"))

			require.NoError(t, os.Chmod(path, 0o600))
			require.NoError(t, os.WriteFile(path, whole, 0o600))

			*f.now = f.now.Add(time.Minute)
			for _, line := range f.s.Tick() {
				assert.NotContains(t, line, "dev#2: down", "busy on T-1 once it reads again")
			}

			got, err := store.Get("T-1")
			require.NoError(t, err)

			closed := *f.now
			got.State, got.Updated = task.Done, closed
			got.Closed = &task.Closure{By: got.Role, At: closed, State: task.Done}
			require.NoError(t, store.Put(got))

			*f.now = f.now.Add(time.Minute)
			assert.Contains(t, f.s.Tick(), "dev#2: down after T-1: its next task goes to a fresh instance (instances: 3)")
		})
	}
}
