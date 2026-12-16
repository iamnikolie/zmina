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
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/iamnikolie/zmina/internal/txt"
)

// reachedRev is the full name of ref in dir.
func reachedRev(t *testing.T, dir, ref string) string {
	t.Helper()

	return testgit.Run(t, dir, "rev-parse", ref)
}

// reachedDone closes the task id as done in its file, as a close by its role leaves it.
func reachedDone(t *testing.T, file, id string) {
	t.Helper()

	store := cli.TaskStore(mustCrew(t, file))
	tk, err := store.Get(id)
	require.NoError(t, err)

	tk.State, tk.Closed = task.Done, &task.Closure{By: tk.Role, At: time.Now(), State: task.Done}
	require.NoError(t, store.Put(tk))
}

// reachedCommit writes name in dir's checkout and commits it.
func reachedCommit(t *testing.T, git func(string, ...string) string, dir, name string) {
	t.Helper()

	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(name), 0o600))
	git(dir, "add", ".")
	git(dir, "commit", "-q", "-m", name)
}

// A done task whose branch was taken into main rebased (its commits applied again, the branch left where it was) is never an
// ancestor of main; the beat sees it by patch, writes where it landed once, and task show says so.
func TestReachedRecordsARebasedLanding(t *testing.T) {
	file, git := afterMergeCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")
	tk := afterMergeTask(t, file, "T-1")

	reachedCommit(t, git, repo, "other")
	git(repo, "cherry-pick", tk.Fork+".."+tk.Branch)
	reachedDone(t, file, "T-1")

	afterMergeBeatAt(t, file, time.Now())

	r := afterMergeTask(t, file, "T-1").Reached
	require.NotNil(t, r, "the beat records the landing")
	assert.Equal(t, "main", r.Into)
	assert.Equal(t, task.ReachedPatch, r.How)
	assert.Equal(t, reachedRev(t, repo, tk.Branch), r.Head)
	assert.Equal(t, reachedRev(t, repo, "main"), r.Commit)
	assert.Equal(t, "ticker", r.By)

	out, _, err := zm(t, file, "task", "show", "T-1")
	require.NoError(t, err)
	assert.Contains(t, out, "reached: main "+txt.ShortSHA(r.Commit)+" by patch")

	// main moving on changes nothing of a record that covers the branch.
	reachedCommit(t, git, repo, "later")
	afterMergeBeatAt(t, file, time.Now())
	assert.Equal(t, r.Commit, afterMergeTask(t, file, "T-1").Reached.Commit)
}

// A branch stacked on another task's: its base is that task's branch, which never reaches main. Its line is main, past the base,
// and both taken into main rebased, it is found there by patch with the branch under it gone.
func TestReachedFollowsAStackedBranchToMain(t *testing.T) {
	file, git := afterMergeCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")
	parent := afterMergeTask(t, file, "T-1")

	_, _, err := zm(t, file, "task", "new", "dev", "--repo", "api", "--worktree", "--base", parent.Branch, "--title", "More", "more")
	require.NoError(t, err)

	child := afterMergeTask(t, file, "T-2")
	require.Equal(t, parent.Branch, child.Base)
	reachedCommit(t, git, child.Worktree, "more")

	reachedCommit(t, git, repo, "other")
	git(repo, "cherry-pick", parent.Fork+".."+child.Branch)
	git(repo, "worktree", "remove", "--force", parent.Worktree)
	git(repo, "branch", "-D", parent.Branch)
	reachedDone(t, file, "T-2")

	afterMergeBeatAt(t, file, time.Now())

	r := afterMergeTask(t, file, "T-2").Reached
	require.NotNil(t, r)
	assert.Equal(t, "main", r.Into, "the line is main, not the branch it was stacked on")
	assert.Equal(t, task.ReachedPatch, r.How)
	assert.Equal(t, reachedRev(t, repo, child.Branch), r.Head)
}

// A task landed into an integration branch, and the batch taken into main rebased by its lander after the accept item: the record
// says the batch and the item that took it.
func TestReachedRecordsABatchTakenIn(t *testing.T) {
	file, git := afterMergeCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")
	tk := afterMergeTask(t, file, "T-1")
	head := reachedRev(t, repo, tk.Branch)
	base := reachedRev(t, repo, "main")

	git(repo, "branch", "next", head)

	store := cli.TaskStore(mustCrew(t, file))
	tk.Landed = &task.Landed{Into: "next", Commit: head, Prev: base, At: time.Now()}
	require.NoError(t, store.Put(tk))
	reachedDone(t, file, "T-1")

	item, err := cli.AskStore(mustCrew(t, file)).Add(asks.Ask{Kind: asks.Decided, Text: "Took next into local main", Reason: "green",
		Rule: &asks.Rule{Kind: rule.KindAccept, Branch: "next", Head: head, Base: base}}, time.Now())
	require.NoError(t, err)

	reachedCommit(t, git, repo, "other")
	git(repo, "cherry-pick", base+"..next")

	afterMergeBeatAt(t, file, time.Now())

	r := afterMergeTask(t, file, "T-1").Reached
	require.NotNil(t, r)
	assert.Equal(t, task.ReachedBatch, r.How)
	assert.Equal(t, "next", r.Batch)
	assert.Equal(t, item.ID, r.Ask)
	assert.Equal(t, head, r.Head)

	out, _, err := zm(t, file, "task", "show", "T-1")
	require.NoError(t, err)
	assert.Contains(t, out, "by batch next ("+item.ID+")")
}

// A squash is no landing git can show: the beat records nothing, and the lander records it by hand with the commit of main that
// holds it, not again over a record; a commit main does not hold is refused.
func TestReachedBySquashIsRecordedByHand(t *testing.T) {
	file, git := afterMergeCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")
	tk := afterMergeTask(t, file, "T-1")

	// Two commits: a squash of one is that commit's patch, which git cherry finds.
	reachedCommit(t, git, tk.Worktree, "second")
	git(repo, "merge", "-q", "--squash", tk.Branch)
	git(repo, "commit", "-q", "-m", "squash")
	reachedDone(t, file, "T-1")

	afterMergeBeatAt(t, file, time.Now())
	require.Nil(t, afterMergeTask(t, file, "T-1").Reached, "a squash is not seen")

	_, _, err := zm(t, file, "task", "reached", "T-1", reachedRev(t, repo, tk.Branch))
	require.Error(t, err, "the branch's head is not in main")
	assert.Contains(t, err.Error(), "is not in main")

	squash := reachedRev(t, repo, "main")
	out, _, err := zm(t, file, "task", "reached", "T-1", squash[:10])
	require.NoError(t, err)
	assert.Contains(t, out, "T-1 reached: main "+txt.ShortSHA(squash)+" by hand")

	r := afterMergeTask(t, file, "T-1").Reached
	require.NotNil(t, r)
	assert.Equal(t, task.ReachedHand, r.How)
	assert.Equal(t, squash, r.Commit)
	assert.Equal(t, reachedRev(t, repo, tk.Branch), r.Head)

	_, _, err = zm(t, file, "task", "reached", "T-1", squash)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not written over by hand")
}

// The check after merge reads the landing: a rebased merge, never an ancestor of main, starts its window, and the landing it saw is
// the task's record.
func TestAfterMergeStartsOnARebasedMerge(t *testing.T) {
	file, git := afterMergeCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")
	tk := afterMergeTask(t, file, "T-1")

	_, _, err := zm(t, file, "task", "after-merge", "T-1", "true")
	require.NoError(t, err)

	afterMergeBeatAt(t, file, time.Now())
	require.True(t, afterMergeTask(t, file, "T-1").AfterMerge.Merged.IsZero(), "not merged yet")

	reachedCommit(t, git, repo, "other")
	git(repo, "cherry-pick", tk.Fork+".."+tk.Branch)

	afterMergeBeatAt(t, file, time.Now())

	got := afterMergeTask(t, file, "T-1")
	assert.False(t, got.AfterMerge.Merged.IsZero(), "the rebased merge starts the window")
	require.NotNil(t, got.Reached)
	assert.Equal(t, task.ReachedPatch, got.Reached.How)
}

// A landing recorded by hand is what the check after merge reads: a squash starts its window on the next look.
func TestAfterMergeReadsALandingRecordedByHand(t *testing.T) {
	file, git := afterMergeCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")
	tk := afterMergeTask(t, file, "T-1")

	_, _, err := zm(t, file, "task", "after-merge", "T-1", "true")
	require.NoError(t, err)

	// Two commits: a squash of one is that commit's patch, which git cherry finds.
	reachedCommit(t, git, tk.Worktree, "second")
	git(repo, "merge", "-q", "--squash", tk.Branch)
	git(repo, "commit", "-q", "-m", "squash")

	afterMergeBeatAt(t, file, time.Now())
	require.True(t, afterMergeTask(t, file, "T-1").AfterMerge.Merged.IsZero(), "a squash is not seen")

	_, _, err = zm(t, file, "task", "reached", "T-1", "main")
	require.NoError(t, err)

	afterMergeBeatAt(t, file, time.Now())
	assert.False(t, afterMergeTask(t, file, "T-1").AfterMerge.Merged.IsZero())
}

// A record says where the work it saw went; it is no word on work done since. A task reopened loses it and is looked for again;
// a branch that went on past the record's head (no reopen) is judged by its new head. Either way the check after merge waits for
// the new work, and the record is written again once that lands.
func TestReachedIsLookedForAgainForNewWork(t *testing.T) {
	newWork := func(t *testing.T, reopen bool) {
		file, git := afterMergeCrew(t)
		repo := filepath.Join(filepath.Dir(file), "api")
		tk := afterMergeTask(t, file, "T-1")

		git(repo, "merge", "-q", "--no-ff", "-m", "merge", tk.Branch)
		reachedDone(t, file, "T-1")
		afterMergeBeatAt(t, file, time.Now())

		first := afterMergeTask(t, file, "T-1").Reached
		require.NotNil(t, first)
		assert.Equal(t, task.ReachedMerge, first.How)

		if reopen {
			_, _, err := zm(t, file, "task", "set", "T-1", "open")
			require.NoError(t, err)
			require.Nil(t, afterMergeTask(t, file, "T-1").Reached, "a reopen takes the record away")
		}

		reachedCommit(t, git, tk.Worktree, "again")
		reachedDone(t, file, "T-1")

		_, _, err := zm(t, file, "task", "after-merge", "T-1", "true")
		require.NoError(t, err)

		afterMergeBeatAt(t, file, time.Now())
		require.True(t, afterMergeTask(t, file, "T-1").AfterMerge.Merged.IsZero(), "the new work is not in main")

		git(repo, "merge", "-q", "--no-ff", "-m", "merge again", tk.Branch)
		afterMergeBeatAt(t, file, time.Now())

		got := afterMergeTask(t, file, "T-1")
		assert.False(t, got.AfterMerge.Merged.IsZero())
		require.NotNil(t, got.Reached)
		assert.Equal(t, reachedRev(t, repo, tk.Branch), got.Reached.Head, "written again for the new head")
	}

	t.Run("reopened", func(t *testing.T) { newWork(t, true) })
	t.Run("branch went on", func(t *testing.T) { newWork(t, false) })
}

// A branch stacked on another task's whose own commits did not go in: the one under it landed rebased, and nothing is recorded.
func TestReachedRecordsNothingForAStackedBranchWhoseOwnWorkIsOut(t *testing.T) {
	file, git := afterMergeCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")
	parent := afterMergeTask(t, file, "T-1")

	_, _, err := zm(t, file, "task", "new", "dev", "--repo", "api", "--worktree", "--base", parent.Branch, "--title", "More", "more")
	require.NoError(t, err)

	child := afterMergeTask(t, file, "T-2")
	reachedCommit(t, git, child.Worktree, "more")

	reachedCommit(t, git, repo, "other")
	git(repo, "cherry-pick", parent.Fork+".."+parent.Branch)
	reachedDone(t, file, "T-2")

	afterMergeBeatAt(t, file, time.Now())
	assert.Nil(t, afterMergeTask(t, file, "T-2").Reached)
}

// A task landed into next twice: the batch taken in holds its first landing, the newer batch holds its new work and is not in
// main. The older accept item never stands in for the newer one.
func TestReachedBatchIsTheNewestThatHoldsTheLanding(t *testing.T) {
	file, git := afterMergeCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")
	tk := afterMergeTask(t, file, "T-1")
	first := reachedRev(t, repo, tk.Branch)
	base := reachedRev(t, repo, "main")
	c := mustCrew(t, file)

	_, err := cli.AskStore(c).Add(asks.Ask{Kind: asks.Decided, Text: "Took next", Reason: "green",
		Rule: &asks.Rule{Kind: rule.KindAccept, Branch: "next", Head: first, Base: base,
			Snapshot: &asks.Snapshot{Repo: repo, Landed: []asks.LandedTask{{Task: "T-1", Commit: first}}}}}, time.Now().Add(-time.Hour))
	require.NoError(t, err)

	git(repo, "merge", "-q", "--no-ff", "-m", "batch", first)

	reachedCommit(t, git, tk.Worktree, "again")
	second := reachedRev(t, repo, tk.Branch)
	git(repo, "branch", "next", second)

	store := cli.TaskStore(c)
	tk = afterMergeTask(t, file, "T-1")
	tk.Landed = &task.Landed{Into: "next", Commit: second, At: time.Now()}
	require.NoError(t, store.Put(tk))
	reachedDone(t, file, "T-1")

	_, err = cli.AskStore(c).Add(asks.Ask{Kind: asks.Decided, Text: "Took next", Reason: "green",
		Rule: &asks.Rule{Kind: rule.KindAccept, Branch: "next", Head: second, Base: reachedRev(t, repo, "main"),
			Snapshot: &asks.Snapshot{Repo: repo, Landed: []asks.LandedTask{{Task: "T-1", Commit: second}}}}}, time.Now())
	require.NoError(t, err)

	afterMergeBeatAt(t, file, time.Now())
	assert.Nil(t, afterMergeTask(t, file, "T-1").Reached, "the batch with the new work is not in main")
}
