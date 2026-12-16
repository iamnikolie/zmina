package cmd

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/task"
)

// filedBatch is a batch fixture where T-1 (designer, closed by closer) and T-2 (dev) landed into next with zmina task land, the
// designer reviewed next at its head and the lander filed the batch. It returns the fixture, the item's id and T-1's file path.
func filedBatch(t *testing.T, closer string, closedAt time.Time) (*batchFixture, string, string) {
	t.Helper()

	f := newBatchFixture(t)
	f.git(f.next, "checkout", "-q", "--detach")
	f.git(f.repo, "branch", "other", "main")
	store := cli.TaskStore(mustCrew(t, f.file))

	for _, tk := range []task.Task{{ID: "T-1", Role: "designer"}, {ID: "T-2", Role: "dev"}} {
		by := tk.Role
		if tk.ID == "T-1" {
			by = closer
		}

		tk.Repo, tk.Asked, tk.State = f.repo, "slice "+tk.ID, task.Done
		tk.Closed = &task.Closure{By: by, State: task.Done, At: closedAt}
		_, err := store.Add(tk, closedAt)
		require.NoError(t, err)
	}

	t.Chdir(f.next)

	f.commit("first.go")
	checkedAtHead(t, f.file, "T-1")
	_, _, err := zm(t, f.file, "task", "land", "T-1", "--into", "next")
	require.NoError(t, err)
	f.commit("second.go")
	checkedAtHead(t, f.file, "T-2")
	_, _, err = zm(t, f.file, "task", "land", "T-2", "--into", "next")
	require.NoError(t, err)

	f.review("T-3", "designer", task.VerdictAccept)

	return f, f.decided(), filepath.Join(store.Dir, "T-1.json")
}

// heldWithBoth asserts the filed batch answers owner with T-1 still among its members and the designer on its author side.
func heldWithBoth(t *testing.T, f *batchFixture, id string) {
	t.Helper()

	rulesPassFake(t, f.file)

	r := ruleAskOf(t, f.file, id).Rule
	assert.Equal(t, asks.AnswerOwner, r.Answer)

	got := func(name string) string {
		i := slices.IndexFunc(r.Facts, func(x asks.Fact) bool { return x.Name == name })
		require.GreaterOrEqual(t, i, 0, name)

		return r.Facts[i].Got
	}

	assert.Contains(t, got("members"), "T-1")
	assert.Contains(t, got("members"), "T-2")
	assert.Contains(t, got("author side"), "designer")
	assert.Contains(t, failed(r), "reviewer")
}

// A task with a recorded landing is not landed again, onto the same branch or another, however long ago it closed: the land is
// refused before any write, the task file stays byte for byte, and the batch filed on its first landing stays with the owner.
func TestTaskLandAgainIsRefusedAndTheBatchKeepsItsMember(t *testing.T) {
	for _, how := range []string{"on top", "into other", "long done"} {
		t.Run(how, func(t *testing.T) {
			closedAt := time.Now()
			if how == "long done" {
				closedAt = closedAt.Add(-60 * 24 * time.Hour)
			}

			f, id, path := filedBatch(t, "designer", closedAt)

			before, err := os.ReadFile(path)
			require.NoError(t, err)

			into := "next"
			if how == "into other" {
				into = "other"
			}

			nextWas := f.git(f.repo, "rev-parse", "next")
			f.commit("again.go")
			_, _, err = zm(t, f.file, "task", "land", "T-1", "--into", into)
			require.ErrorContains(t, err, "T-1 not landed: it landed already (next ")

			after, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Equal(t, string(before), string(after), "the task file is not written")
			assert.Equal(t, nextWas, f.git(f.repo, "rev-parse", "next"), "the branch does not move")

			heldWithBoth(t, f, id)
		})
	}
}

// A done task with a recorded landing keeps its role: task set --role is refused before any write, whoever closed it, and the
// filed batch stays with the owner with the designer on its author side. Setting the role it has already is no change.
func TestTaskSetRoleOfALandedDoneTaskIsRefused(t *testing.T) {
	for _, closer := range []string{ledger.Hand, "designer"} {
		t.Run(closer, func(t *testing.T) {
			f, id, path := filedBatch(t, closer, time.Now())

			before, err := os.ReadFile(path)
			require.NoError(t, err)

			_, _, err = zm(t, f.file, "task", "set", "T-1", "--role", "dev")
			require.ErrorContains(t, err, "T-1 stays with designer: it is done and landed (next ")

			after, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Equal(t, string(before), string(after), "the task file is not written")

			_, _, err = zm(t, f.file, "task", "set", "T-1", "--role", "designer", "--note", "kept")
			require.NoError(t, err)

			heldWithBoth(t, f, id)
		})
	}
}

// A done task with no landing, and a task with a landing that is not done, are handed to another role as before.
func TestTaskSetRoleOfATaskNotLandedOrNotDone(t *testing.T) {
	f := newBatchFixture(t)
	store := cli.TaskStore(mustCrew(t, f.file))
	now := time.Now()

	for _, tk := range []task.Task{
		{ID: "T-1", Role: "designer", State: task.Done, Closed: &task.Closure{By: "designer", State: task.Done, At: now}},
		{ID: "T-2", Role: "designer", State: task.Waiting, Landed: &task.Landed{Into: "next", Commit: f.git(f.repo, "rev-parse", "main")}},
	} {
		tk.Repo, tk.Asked = f.repo, "slice "+tk.ID
		_, err := store.Add(tk, now)
		require.NoError(t, err)
	}

	for _, id := range []string{"T-1", "T-2"} {
		_, _, err := zm(t, f.file, "task", "set", id, "--role", "dev")
		require.NoError(t, err, id)

		got, err := store.Get(id)
		require.NoError(t, err)
		assert.Equal(t, "dev", got.Role, id)
	}
}
