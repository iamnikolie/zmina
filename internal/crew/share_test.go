package crew

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/testgit"
)

// otherClone is a second clone of the clone's remote: another node of the crew.
func otherClone(t *testing.T, clone string) string {
	t.Helper()

	other := filepath.Join(t.TempDir(), "other")
	testgit.Run(t, clone, "clone", "-q", testgit.Run(t, clone, "remote", "get-url", "origin"), other)

	return other
}

func commitFile(t *testing.T, dir, name, body, msg string) {
	t.Helper()

	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644))
	testgit.Run(t, dir, "add", name)
	testgit.Run(t, dir, "commit", "-q", "-m", msg)
}

// A commit of the crew file alone is pushed to the branch the clone follows, and nothing else is done.
func TestShareSourcePushesCommitsOfTheCrewFile(t *testing.T) {
	clone := newClone(t)
	commitFile(t, clone, "README.md", "office, placed\n", "crew: analyst: placed on beta too")

	src := ReadSource(filepath.Join(clone, "README.md"))
	require.True(t, src.Pending())

	res := ShareSource(src)
	require.True(t, res.Pushed, "%+v", res)
	require.Equal(t, 1, res.N)
	require.False(t, res.Rebased)
	require.Equal(t, testgit.Run(t, clone, "rev-parse", "HEAD"), testgit.Run(t, clone, "rev-parse", "origin/main"))

	other := otherClone(t, clone)
	require.Equal(t, "office, placed\n", readmeOf(t, other), "the other node gets it from the remote")

	again := ReadSource(filepath.Join(clone, "README.md"))
	require.False(t, again.Pending())
	require.Equal(t, Shared{}, ShareSource(again), "nothing to push is nothing to say")
}

// Every commit of the clone goes, the crew file's and the work beside it: the owner's clone is pushed as he would push it.
func TestShareSourcePushesEveryCommitOfTheClone(t *testing.T) {
	clone := newClone(t)

	commitFile(t, clone, "README.md", "office, placed\n", "crew: placed")
	commitFile(t, clone, "notes.md", "mine\n", "my own work")

	res := ShareSource(ReadSource(filepath.Join(clone, "README.md")))
	require.True(t, res.Pushed, "%+v", res)
	require.Equal(t, 2, res.N)
	require.Equal(t, testgit.Run(t, clone, "rev-parse", "HEAD"), testgit.Run(t, clone, "rev-parse", "origin/main"))
}

// A clone behind the remote branch has its commits put on top of the remote's, then pushed: both changes are there.
func TestShareSourceRebasesOntoTheRemoteFirst(t *testing.T) {
	clone := newClone(t)
	other := otherClone(t, clone)

	commitFile(t, other, "notes.md", "theirs\n", "work on another node")
	testgit.Run(t, other, "push", "-q")

	commitFile(t, clone, "README.md", "office, placed\n", "crew: placed")

	res := ShareSource(ReadSource(filepath.Join(clone, "README.md")))
	require.True(t, res.Pushed, "%+v", res)
	require.True(t, res.Rebased)

	testgit.Run(t, other, "pull", "-q", "--ff-only")
	require.Equal(t, "office, placed\n", readmeOf(t, other))

	raw, err := os.ReadFile(filepath.Join(clone, "notes.md"))
	require.NoError(t, err)
	require.Equal(t, "theirs\n", string(raw))
}

// The same edit made on two nodes (a move writes the file on both): the second finds the remote holds it already, and is left
// level with it, with nothing pushed and nothing refused.
func TestShareSourceOfAnEditTheRemoteHasIsLevel(t *testing.T) {
	clone := newClone(t)
	other := otherClone(t, clone)

	commitFile(t, other, "README.md", "office, moved\n", "crew: moved (on the other node)")
	testgit.Run(t, other, "push", "-q")
	commitFile(t, clone, "README.md", "office, moved\n", "crew: moved (here)")

	res := ShareSource(ReadSource(filepath.Join(clone, "README.md")))
	require.Empty(t, res.Refused, "%+v", res)
	require.Empty(t, res.Unsure, "%+v", res)
	require.False(t, res.Pushed)
	require.True(t, res.Rebased)
	require.Equal(t, testgit.Run(t, clone, "rev-parse", "origin/main"), testgit.Run(t, clone, "rev-parse", "HEAD"))
}

// Two changes of one place in the file are a hand's to merge: the rebase is undone whole, the clone as it was.
func TestShareSourceUndoesARebaseThatStops(t *testing.T) {
	clone := newClone(t)
	other := otherClone(t, clone)

	commitFile(t, other, "README.md", "office, theirs\n", "crew: theirs")
	testgit.Run(t, other, "push", "-q")
	commitFile(t, clone, "README.md", "office, mine\n", "crew: mine")

	head := testgit.Run(t, clone, "rev-parse", "HEAD")

	res := ShareSource(ReadSource(filepath.Join(clone, "README.md")))
	require.False(t, res.Pushed)
	require.Contains(t, res.Refused, "a hand merges them")
	require.Equal(t, head, testgit.Run(t, clone, "rev-parse", "HEAD"))
	require.Empty(t, gitBusy(clone), "no rebase left half way")
	require.Equal(t, "office, mine\n", readmeOf(t, clone))
}

// A clone behind with a change in a tracked file is not rebased.
func TestShareSourceDoesNotRebaseAChangedTree(t *testing.T) {
	clone := newClone(t)
	other := otherClone(t, clone)

	commitFile(t, clone, "notes.md", "start\n", "notes")
	testgit.Run(t, clone, "push", "-q")
	testgit.Run(t, other, "pull", "-q")
	commitFile(t, other, "notes.md", "theirs\n", "theirs")
	testgit.Run(t, other, "push", "-q")

	commitFile(t, clone, "README.md", "office, placed\n", "crew: placed")
	require.NoError(t, os.WriteFile(filepath.Join(clone, "notes.md"), []byte("being written\n"), 0o644))

	res := ShareSource(ReadSource(filepath.Join(clone, "README.md")))
	require.False(t, res.Pushed)
	require.Contains(t, res.Refused, "changed file")
}

// A commit of the crew file carries the ask to start a role's copy as its trailer, and UpRequests reads it back from the commits
// a node took, and from no other.
func TestUpRequestsReadTheTrailerOfTheCrewFileCommits(t *testing.T) {
	clone := newClone(t)
	path := filepath.Join(clone, "README.md")
	from := testgit.Run(t, clone, "rev-parse", "HEAD")

	saved, err := HistoryOf(path).CommitWith(path, []byte("office, placed\n"), "owner", "zmina seat place add", UpLine("analyst", "beta"))
	require.NoError(t, err)
	require.True(t, saved.Committed, "%v", saved.SourceErr)
	require.Contains(t, testgit.Run(t, clone, "log", "-1", "--format=%B"), "\n\nZmina-Up: analyst@beta")

	// A commit of another file that says the same is not the crew file's: not read.
	require.NoError(t, os.WriteFile(filepath.Join(clone, "notes.md"), []byte("x\n"), 0o644))
	testgit.Run(t, clone, "add", "notes.md")
	testgit.Run(t, clone, "commit", "-q", "-m", "notes\n\nZmina-Up: critic@beta")

	to := testgit.Run(t, clone, "rev-parse", "HEAD")

	reqs, err := UpRequests(clone, "README.md", from, to)
	require.NoError(t, err)
	require.Len(t, reqs, 1)
	require.Equal(t, "analyst", reqs[0].Role)
	require.Equal(t, "beta", reqs[0].Node)
	require.False(t, reqs[0].At.IsZero())

	none, err := UpRequests(clone, "README.md", to, to)
	require.NoError(t, err)
	require.Empty(t, none, "nothing new")

	// A from that is not in the history (a branch rewritten): nothing is read, nothing old started on a guess.
	testgit.Run(t, clone, "checkout", "-q", "--orphan", "fresh")
	testgit.Run(t, clone, "commit", "-q", "-m", "fresh")

	none, err = UpRequests(clone, "README.md", to, testgit.Run(t, clone, "rev-parse", "HEAD"))
	require.NoError(t, err)
	require.Empty(t, none)
}

// A merge of the clone's own is not flattened by a rebase: behind the remote with one, the clone waits for a hand.
func TestShareRepoDoesNotRebaseAMerge(t *testing.T) {
	clone := newClone(t)
	other := otherClone(t, clone)

	commitFile(t, other, "theirs.md", "theirs\n", "theirs")
	testgit.Run(t, other, "push", "-q")

	testgit.Run(t, clone, "checkout", "-q", "-b", "side")
	commitFile(t, clone, "side.md", "side\n", "side")
	testgit.Run(t, clone, "checkout", "-q", "main")
	commitFile(t, clone, "mine.md", "mine\n", "mine")
	testgit.Run(t, clone, "merge", "-q", "--no-ff", "-m", "merge side", "side")

	res := ShareRepo(clone, "")
	require.False(t, res.Pushed)
	require.Contains(t, res.Refused, "is a merge")
}

// Work left uncommitted and untouched for the while is committed, a file changed lately makes it wait, and what looks like a
// secret, or is named like one, is never committed.
func TestCommitLeftovers(t *testing.T) {
	clone := newClone(t)
	now := time.Now()
	old := now.Add(-2 * time.Hour)

	write := func(name, body string, at time.Time) {
		t.Helper()

		full := filepath.Join(clone, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(body), 0o644))
		require.NoError(t, os.Chtimes(full, at, at))
	}

	require.Equal(t, Left{}, CommitLeftovers(clone, "", "alpha", LeftoverIdle, now), "nothing left: nothing to say")

	write("README.md", "office, edited\n", old)
	write("docs/plan.md", "a plan\n", now.Add(-5*time.Minute))

	l := CommitLeftovers(clone, "", "alpha", LeftoverIdle, now)
	require.Contains(t, l.Waiting, "docs/plan.md changed")
	require.Empty(t, l.Committed)

	write("docs/plan.md", "a plan\n", old)

	write(".env", "X=1\n", old)
	l = CommitLeftovers(clone, "", "alpha", LeftoverIdle, now)
	require.Contains(t, l.Refused, ".env is named like a file of secrets")
	require.NoError(t, os.Remove(filepath.Join(clone, ".env")))

	write("docs/keys.md", "token glpat-abcdefghijklmnopqrstuv\n", old)
	l = CommitLeftovers(clone, "", "alpha", LeftoverIdle, now)
	require.Contains(t, l.Refused, "docs/keys.md looks like it holds a key or a token")
	require.NoError(t, os.Remove(filepath.Join(clone, "docs", "keys.md")))

	l = CommitLeftovers(clone, "", "alpha", LeftoverIdle, now)
	require.NotEmpty(t, l.Committed, "%+v", l)
	require.ElementsMatch(t, []string{"README.md", "docs/plan.md"}, l.Files)
	require.Empty(t, testgit.Run(t, clone, "status", "--porcelain"))
	require.Contains(t, testgit.Run(t, clone, "log", "-1", "--format=%B"), "work left uncommitted on alpha, committed by zmina")

	res := ShareRepo(clone, "")
	require.True(t, res.Pushed, "%+v", res)
}
