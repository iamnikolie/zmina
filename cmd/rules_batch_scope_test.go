package cmd

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/task"
)

// A task landed into next by an earlier batch, already in main, is outside base..head: the item does not store it, and its change
// after filing (reopened) moves nothing; the batch of the one member within base..head says yes.
func TestRuleAcceptBatchEarlierLandingOutsideRange(t *testing.T) {
	f := newBatchFixture(t)
	f.land("T-1", "dev", "a.go")
	f.git(f.repo, "merge", "-q", "--ff-only", "next")
	f.land("T-2", "dev", "b.go")
	f.review("T-3", "designer", task.VerdictAccept)

	id := f.decided()

	item := ruleAskOf(t, f.file, id)
	require.NotNil(t, item.Rule.Snapshot)
	require.Len(t, item.Rule.Snapshot.Landed, 1)
	assert.Equal(t, "T-2", item.Rule.Snapshot.Landed[0].Task)

	store := cli.TaskStore(mustCrew(t, f.file))
	t1, err := store.Get("T-1")
	require.NoError(t, err)
	t1.State = task.Open
	require.NoError(t, store.Put(t1))

	rulesPassFake(t, f.file)

	item = ruleAskOf(t, f.file, id)
	assert.Equal(t, asks.AnswerYes, item.Rule.Answer, "failed: %v", failed(item.Rule))
}

// A branch of the same name in another repository (a clone holding the same commits) is not read: its review rejecting next's head
// and its landing under way at a commit of its own do not count for the batch filed in api, which says yes.
func TestRuleAcceptBatchSameBranchInAnotherRepo(t *testing.T) {
	f := newBatchFixture(t)
	f.land("T-1", "dev", "a.go")
	f.review("T-2", "designer", task.VerdictAccept)

	web := filepath.Join(filepath.Dir(f.file), "web")
	f.git(filepath.Dir(f.file), "clone", "-q", f.repo, web)
	f.git(web, "commit", "-q", "--allow-empty", "-m", "web")

	head := f.git(f.next, "rev-parse", "HEAD")
	store := cli.TaskStore(mustCrew(t, f.file))
	_, err := store.Add(task.Task{ID: "T-3", Role: "designer", Asked: "review next", Repo: "web", State: task.Done,
		Closed: &task.Closure{By: "designer", At: time.Now(), State: task.Done},
		Review: &task.Review{Branch: "next", Head: head, Round: 1, Verdict: task.VerdictReject}}, time.Now())
	require.NoError(t, err)
	_, err = store.Add(task.Task{ID: "T-4", Role: "dev", Asked: "slice T-4", Repo: "web", State: task.Open,
		Landing: &task.Landed{Into: "next", Commit: f.git(web, "rev-parse", "HEAD")}}, time.Now())
	require.NoError(t, err)

	id := f.decided()

	item := ruleAskOf(t, f.file, id)
	require.NotNil(t, item.Rule.Snapshot)
	assert.Len(t, item.Rule.Snapshot.Reviews, 1)
	assert.Empty(t, item.Rule.Snapshot.Landings)

	rulesPassFake(t, f.file)

	item = ruleAskOf(t, f.file, id)
	assert.Equal(t, asks.AnswerYes, item.Rule.Answer, "failed: %v", failed(item.Rule))
}
