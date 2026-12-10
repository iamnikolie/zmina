package cmd

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/testgit"
)

// branchCrew is a review crew whose api repo has an integration branch next one commit past main; it returns the crew file, the
// repo and a step that puts one more commit on next and gives its new head.
func branchCrew(t *testing.T) (file, repo string, advance func(name string) string) {
	t.Helper()

	file = reviewCrew(t, reviewSeats, "auto_review: on\n")
	repo = filepath.Join(filepath.Dir(file), "api")

	advance = func(name string) string {
		testgit.Run(t, repo, "checkout", "-q", "next")
		commit(t, repo, name)
		testgit.Run(t, repo, "checkout", "-q", "main")

		return testgit.Run(t, repo, "rev-parse", "next")
	}

	testgit.Run(t, repo, "branch", "next")
	advance("slice-1")

	return file, repo, advance
}

// fileBranchReview files a review of next for the reviewer, as the owner's hand, and returns its id.
func fileBranchReview(t *testing.T, file string, args ...string) string {
	t.Helper()

	as(t, "")

	out, errOut, err := zm(t, file, append([]string{"task", "new", "reviewer", "--repo", "api", "--kind", "review", "--branch", "next"},
		append(args, "review the batch")...)...)
	require.NoError(t, err, errOut)

	return strings.Fields(out)[0]
}

// A review of a branch is of the head zmina read when it was filed; closed with its verdict at that head it is told to the
// dispatcher with its verdict, and the review loop, which is about tasks, has nothing to do with it.
func TestABranchReviewIsOfTheHeadItWasFiledAt(t *testing.T) {
	file, repo, _ := branchCrew(t)
	head := testgit.Run(t, repo, "rev-parse", "next")

	id := fileBranchReview(t, file)

	rev := readTask(t, file, id)
	assert.Equal(t, &task.Review{Branch: "next", Head: head, Round: 1}, rev.Review)
	assert.Equal(t, "Review of next at "+head[:12], rev.Title)
	assert.Equal(t, testgit.Run(t, repo, "rev-parse", "--show-toplevel"), rev.Repo)

	out := closeAs(t, file, "reviewer", id, "--verdict", "accept", "--note", "reads well")
	assert.NotContains(t, out, "moved")
	assert.Equal(t, task.VerdictAccept, readTask(t, file, id).Review.Verdict)
	assert.Contains(t, strings.Join(dispatcherLines(t, file), "\n"), id+" done (accept): reads well")
	assert.Contains(t, eventsOf(t, file), "review-verdict")
	assert.Empty(t, reviewBeatOutput(t, file))

	show, _, err := zm(t, file, "task", "show", id)
	require.NoError(t, err)
	assert.Contains(t, show, "review: round 1 of next at "+head[:12]+" · accept")
}

// A branch that moved between the filing and the close has a head the review never read: the close says the review does not
// count for it. A second review of the same batch is round 2; once the batch is merged the next one starts at round 1 again.
func TestABranchReviewDoesNotCountForAHeadTheBranchMovedTo(t *testing.T) {
	file, repo, advance := branchCrew(t)
	x := testgit.Run(t, repo, "rev-parse", "next")

	closeAs(t, file, "reviewer", fileBranchReview(t, file), "--verdict", "reject", "--note", "one finding")

	id := fileBranchReview(t, file)
	assert.Equal(t, &task.Review{Branch: "next", Head: x, Round: 2}, readTask(t, file, id).Review)

	y := advance("fix-1")

	out := closeAs(t, file, "reviewer", id, "--verdict", "accept")
	assert.Contains(t, out, "next moved from "+x[:12]+" to "+y[:12])
	assert.Contains(t, out, "does not count for "+y[:12])
	assert.Equal(t, x, readTask(t, file, id).Review.Head, "the review stays of the head it read")

	assert.Equal(t, 3, readTask(t, file, fileBranchReview(t, file)).Review.Round)

	testgit.Run(t, repo, "merge", "-q", "--ff-only", "next")
	advance("slice-next-batch")
	assert.Equal(t, 1, readTask(t, file, fileBranchReview(t, file)).Review.Round)
}

// --branch is a review's, of no task, of a branch the repo has.
func TestABranchReviewRefusesWhatDoesNotFit(t *testing.T) {
	file, _, _ := branchCrew(t)

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--repo", "api", "--branch", "next"}, "--branch is for --kind review"},
		{[]string{"--repo", "api", "--kind", "review", "--branch", "next", "--of", "T-1"}, "not both"},
		{[]string{"--repo", "api", "--kind", "review", "--branch", "next", "--rereview"}, "counts a branch's rounds itself"},
		{[]string{"--repo", "api", "--kind", "review", "--branch", "gone"}, "has no such branch"},
		{[]string{"--repo", "api", "--kind", "review", "--branch", "a..b"}, "not a plain branch name"},
		{[]string{"--repo", "api", "--kind", "review"}, "or --branch <name>"},
	} {
		_, _, err := zm(t, file, append(append([]string{"task", "new", "reviewer"}, c.args...), "review")...)
		require.Error(t, err, c.args)
		assert.Contains(t, err.Error(), c.want, c.args)
	}

	assert.Equal(t, 0, taskCount(t, file))
}

// A branch review put away and taken from the later list is the same review: of the branch at the head it was filed at, its round.
func TestAParkedBranchReviewKeepsItsBranchAndHead(t *testing.T) {
	file, repo, advance := branchCrew(t)
	x := testgit.Run(t, repo, "rev-parse", "next")
	id := fileBranchReview(t, file)

	as(t, "reviewer")
	_, errOut, err := zm(t, file, "task", "park", id, "--note", "half read")
	as(t, "")
	require.NoError(t, err, errOut)

	advance("slice-2")

	out, errOut, err := zm(t, file, "later", "take", "L-1", "reviewer")
	require.NoError(t, err, errOut)

	taken := readTask(t, file, strings.Fields(out)[0])
	assert.Equal(t, &task.Review{Branch: "next", Head: x, Round: 1}, taken.Review)
	assert.Equal(t, "Review of next at "+x[:12], taken.Title)
	assert.Equal(t, testgit.Run(t, repo, "rev-parse", "--show-toplevel"), taken.Repo)
	assert.Empty(t, reviewBeatOutput(t, file))
}
