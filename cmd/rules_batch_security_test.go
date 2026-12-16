package cmd

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/task"
)

// A commit put on next by a bare update-ref between two landings is no member's work: the next landing merges next in (as task
// land requires) and so reaches it. The batch must still say owner, naming covered.
func TestSecBatchStrayBetweenLandingsSaysOwner(t *testing.T) {
	f := newBatchFixture(t)
	f.git(f.next, "checkout", "-q", "--detach")

	store := cli.TaskStore(mustCrew(t, f.file))
	for _, id := range []string{"T-1", "T-2"} {
		_, err := store.Add(task.Task{ID: id, Role: "dev", Repo: f.repo, Asked: "slice " + id, State: task.Done,
			Closed: &task.Closure{By: "dev", State: task.Done, At: time.Now()}}, time.Now())
		require.NoError(t, err)
	}

	t.Chdir(f.next)

	f.commit("first.go")
	checkedAtHead(t, f.file, "T-1")
	_, _, err := zm(t, f.file, "task", "land", "T-1", "--into", "next")
	require.NoError(t, err)

	// By hand, outside task land: no task records it.
	stray := f.commit("stray.go")
	f.git(f.repo, "update-ref", "refs/heads/next", stray)

	f.commit("second.go")
	checkedAtHead(t, f.file, "T-2")
	_, _, err = zm(t, f.file, "task", "land", "T-2", "--into", "next")
	require.NoError(t, err)

	f.review("T-3", "designer", task.VerdictAccept)

	id := f.decided()
	rulesPassFake(t, f.file)

	r := ruleAskOf(t, f.file, id).Rule
	require.True(t, r.Gathered())
	assert.Equal(t, asks.AnswerOwner, r.Answer, "a stray commit between landings passed; failed: %v", failed(r))
	assert.Contains(t, failed(r), "covered")
}

// task land records the HEAD of the directory it runs in as the task's landing. Run from another task's worktree, it puts that
// worktree's work into the batch under this task's seat: the designer's own commit lands as the dev's T-1, the designer reviews
// next, and the batch says yes on a review of the reviewer's own work. The land must refuse a directory that is not the task's
// worktree, and the batch must say owner.
func TestSecTaskLandFromAnotherWorktree(t *testing.T) {
	f := newBatchFixture(t)
	f.git(f.next, "checkout", "-q", "--detach")

	own := filepath.Join(t.TempDir(), "t1")
	f.git(f.repo, "worktree", "add", "-q", "--detach", own, "next")

	other := filepath.Join(t.TempDir(), "designer")
	f.git(f.repo, "worktree", "add", "-q", "--detach", other, "next")

	store := cli.TaskStore(mustCrew(t, f.file))
	_, err := store.Add(task.Task{ID: "T-1", Role: "dev", Repo: f.repo, Worktree: own, Asked: "slice T-1", State: task.Open},
		time.Now())
	require.NoError(t, err)

	// The designer's own work, in its own checkout.
	require.NoError(t, os.WriteFile(filepath.Join(other, "design.go"), []byte("design"), 0o600))
	f.git(other, "add", ".")
	f.git(other, "commit", "-q", "-m", "design")
	theirs := f.git(other, "rev-parse", "HEAD")

	t.Chdir(other)

	_, _, landErr := zm(t, f.file, "task", "land", "T-1", "--into", "next")
	assert.Error(t, landErr, "T-1 landed the HEAD of a worktree that is not T-1's")

	// Whatever the land did, T-1 is closed by its seat and the designer reviews next at its head.
	tk, err := store.Get("T-1")
	require.NoError(t, err)
	tk.State, tk.Closed = task.Done, &task.Closure{By: "dev", State: task.Done, At: time.Now()}
	require.NoError(t, store.Put(tk))

	head := f.git(f.repo, "rev-parse", "next")
	_, err = store.Add(task.Task{ID: "T-3", Role: "designer", Asked: "review next", Repo: "api", State: task.Done,
		Closed: &task.Closure{By: "designer", At: time.Now(), State: task.Done},
		Review: &task.Review{Branch: "next", Head: head, Round: 1, Verdict: task.VerdictAccept}}, time.Now())
	require.NoError(t, err)

	if head == theirs {
		t.Logf("next moved to the designer's commit %s as T-1's landing", theirs[:7])
	}

	id := f.decided()
	rulesPassFake(t, f.file)

	r := ruleAskOf(t, f.file, id).Rule
	require.True(t, r.Gathered())
	assert.Equal(t, asks.AnswerOwner, r.Answer, "the reviewer's own work passed its own review; failed: %v", failed(r))
}
