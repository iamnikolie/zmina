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

// A task file that does not read is in no list, and All leaves it out without an error: the role's open task may be that
// one. On the real ledger such a read decides nothing, by the same rule as a ledger that does not list at all (blind):
// nothing is dropped for good. The queued go-on line is not retired: a delivery pass delivers it (typed once) or it stays
// queued, once either way, and GoOn is kept. The line owed and the stalled watch are kept while the file does not read.
// Once it reads again the role has been told to go on exactly once, and the stalled watch speaks once.
func TestGoOnSurvivesATaskFileThatDoesNotRead(t *testing.T) {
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
		for _, phase := range []string{"queued", "owed", "stalled"} {
			t.Run(how+" "+phase, func(t *testing.T) {
				var f fix

				role, id := "dev", "T-4"
				if phase == "stalled" {
					f, _ = toldToGoOn(t)
					role = "designer"
				} else {
					f = compactedT4(t, phase == "owed", nil)
				}

				rs := f.s.State.Role(role)
				if phase == "stalled" {
					id = rs.GoOn.Tasks[0]
				}

				store := &task.Store{Dir: t.TempDir()}
				for _, tk := range f.tk.list {
					require.NoError(t, store.Put(tk))
				}

				f.s.Tasks = store

				path := filepath.Join(store.Dir, id+".json")
				whole, err := os.ReadFile(path)
				require.NoError(t, err)

				breakFile(t, path)
				t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

				_, err = store.Get(id)
				require.Error(t, err, "the file does not read")

				all, err := store.All()
				require.NoError(t, err, "All leaves it out in silence")

				for _, tk := range all {
					require.NotEqual(t, id, tk.ID)
				}

				switch phase {
				case "queued":
					f.s.FlushInbox(role)
					assert.False(t, f.ev.has(role, "go-on-retired"), "nothing dropped for good: the line is not retired")
					assert.NotNil(t, rs.GoOn, "GoOn kept")
					assert.Equal(t, 1, sameLines(rs.Inbox, goOnT4)+sameLines(f.tm.typed[role], goOnT4),
						"delivered (typed once) or still queued once, as when the ledger does not list at all")
				case "owed":
					*f.now = f.now.Add(time.Minute)
					f.status(role, "idle", *f.now)
					f.s.Tick()
					assert.False(t, f.ev.has(role, "go-on-void"))
					assert.NotNil(t, rs.GoOnDue, "still owed")
				case "stalled":
					*f.now = f.now.Add(time.Minute)
					f.status(role, "idle", *f.now)
					f.rg.endedAt["sid-"+role] = *f.now
					f.s.Tick()

					*f.now = f.now.Add(goOnStall)
					f.s.Tick()
					assert.NotNil(t, rs.GoOn, "still watched")
					assert.Zero(t, f.ev.count(role, "stalled"), "nothing said on a ledger read in part")
				}

				require.NoError(t, os.Chmod(path, 0o600))
				require.NoError(t, os.WriteFile(path, whole, 0o600))

				if phase == "stalled" {
					*f.now = f.now.Add(time.Minute)
					f.s.Tick()
					assert.Equal(t, 1, f.ev.count(role, "stalled"), "told once it reads again")

					return
				}

				f.status(role, "idle", *f.now)

				for range 3 {
					*f.now = f.now.Add(time.Minute)
					f.s.Tick()
				}

				assert.Equal(t, 1, sameLines(f.tm.typed[role], goOnT4), "told once it reads again")
			})
		}
	}
}
