package ledger

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// TestRepoNameIsADirectoryOfTheCrew: another node names a repo here by its directory under the crew's dir, never by a path.
func TestRepoNameIsADirectoryOfTheCrew(t *testing.T) {
	for _, ok := range []string{"api", "group/api", "a.b"} {
		assert.NoError(t, RepoName(ok), ok)
	}

	for _, bad := range []string{"", " ", "/srv/api", "~/api", "~", "..", "../api", "a/../../b", "a/..", "./api", "api/", "a\nb"} {
		assert.Error(t, RepoName(bad), bad)
	}
}

// TestCrewRepoStaysUnderTheCrewsDir: a name whose repository is outside the crew's dir, through a link or a parent's .git,
// is refused; one under it resolves to its top level.
func TestCrewRepoStaysUnderTheCrewsDir(t *testing.T) {
	l, trees := fixture(t, "")

	got, err := l.CrewRepo("api")
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(l.Dir, "api"), got)

	_, err = l.CrewRepo("/etc")
	require.Error(t, err)

	outside := t.TempDir()
	require.NoError(t, os.Symlink(outside, filepath.Join(l.Dir, "link")))

	_, err = l.CrewRepo("link")
	require.ErrorContains(t, err, "is not under the crew's dir")

	// git answers with a repository above the crew's dir (the dir sits in a checkout of another).
	l.Trees = topAt{fakeTrees: trees, top: filepath.Dir(l.Dir)}

	_, err = l.CrewRepo("api")
	require.ErrorContains(t, err, "is not under the crew's dir")
}

type topAt struct {
	*fakeTrees
	top string
}

func (f topAt) TopLevel(string) (string, error) { return f.top, nil }

// TestAddWorktreeTakesAWorktreeMadeAlready: a step cut short after git made the worktree is taken as it is, not made twice;
// one git cannot make leaves the task dropped with why.
func TestAddWorktreeTakesAWorktreeMadeAlready(t *testing.T) {
	l, trees := fixture(t, "")

	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)
	tk, err := l.Store.AddAt(task.Task{ID: "T-7", Role: "dev", Asked: "x", Repo: filepath.Join(l.Dir, "api"), Base: "main"}, now)
	require.NoError(t, err)

	tk, err = l.AddWorktree(tk)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(l.Worktrees, "api-T-7"), tk.Worktree)
	assert.Equal(t, "zmina/t-7", tk.Branch)

	trees.addErr = errors.New("already exists")

	again, err := l.AddWorktree(tk)
	require.NoError(t, err, "a worktree there is not made again")
	assert.Equal(t, tk.Worktree, again.Worktree)

	other, err := l.Store.AddAt(task.Task{ID: "T-8", Role: "dev", Asked: "y", Repo: filepath.Join(l.Dir, "api"), Base: "main"}, now)
	require.NoError(t, err)

	_, err = l.AddWorktree(other)
	require.ErrorContains(t, err, "T-8 recorded as dropped")

	got, err := l.Store.Get("T-8")
	require.NoError(t, err)
	assert.Equal(t, task.Dropped, got.State)
	assert.Contains(t, got.Note, "worktree not made: already exists")
}

// TestAddWorktreeTakesOnlyAFinishedWorktree: a task that recorded its worktree's path finds there an empty directory git does
// not list (cut short before git began): it is made there; a directory with something in it, or a worktree git has not finished
// (locked), is an error, and the task stays as it was, not dropped.
func TestAddWorktreeTakesOnlyAFinishedWorktree(t *testing.T) {
	l, trees := fixture(t, "")

	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)
	repo := filepath.Join(l.Dir, "api")

	recorded := func(id string) task.Task {
		t.Helper()

		tk, err := l.Store.AddAt(task.Task{ID: id, Role: "dev", Asked: "x", Repo: repo, Base: "main"}, now)
		require.NoError(t, err)

		tk.Worktree = filepath.Join(l.Worktrees, "api-"+id)
		require.NoError(t, l.Store.Put(tk))
		require.NoError(t, os.MkdirAll(tk.Worktree, 0o700))

		return tk
	}

	empty := recorded("T-1")

	got, err := l.AddWorktree(empty)
	require.NoError(t, err, "an empty directory git does not list is made a worktree")
	assert.True(t, trees.branches["zmina/t-1"], "the worktree is made")
	assert.Equal(t, task.Open, got.State)

	busy := recorded("T-2")
	require.NoError(t, os.WriteFile(filepath.Join(busy.Worktree, "work"), []byte("w"), 0o600))

	_, err = l.AddWorktree(busy)
	require.ErrorContains(t, err, "left as it is")
	assert.False(t, trees.branches["zmina/t-2"], "nothing is made over it")
	assert.FileExists(t, filepath.Join(busy.Worktree, "work"))

	kept, err := l.Store.Get("T-2")
	require.NoError(t, err)
	assert.Equal(t, task.Open, kept.State, "not dropped: the step is tried again")

	trees.checkErr = errors.New("locked (initializing)")
	half := recorded("T-3")

	_, err = l.AddWorktree(half)
	require.ErrorContains(t, err, "locked (initializing)")

	kept, err = l.Store.Get("T-3")
	require.NoError(t, err)
	assert.Equal(t, task.Open, kept.State)
}

// TestAddWorktreeRecoversWithRealGit is the same against git: an empty directory is made the worktree, a worktree git keeps
// locked (as it does while it makes one) is refused, and a finished one is taken.
func TestAddWorktreeRecoversWithRealGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}

	dir := t.TempDir()
	repo := filepath.Join(dir, "api")
	require.NoError(t, os.MkdirAll(repo, 0o700))

	run := func(d string, args ...string) {
		t.Helper()

		out, err := exec.Command("git", append([]string{"-C", d, "-c", "user.email=t@t", "-c", "user.name=t"}, args...)...).CombinedOutput()
		require.NoError(t, err, string(out))
	}

	run(repo, "init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "a"), []byte("a"), 0o600))
	run(repo, "add", ".")
	run(repo, "commit", "-q", "-m", "a")

	now := time.Now()
	l := &Ledger{Store: &task.Store{Dir: filepath.Join(dir, "tasks")}, Trees: Git{}, Dir: dir,
		Worktrees: filepath.Join(dir, "wt"), Now: func() time.Time { return now }}

	recorded := func(id string) task.Task {
		t.Helper()

		tk, err := l.Store.AddAt(task.Task{ID: id, Role: "dev", Asked: "x", Repo: repo, Base: "main"}, now)
		require.NoError(t, err)

		tk.Worktree = filepath.Join(l.Worktrees, "api-"+id)
		require.NoError(t, l.Store.Put(tk))

		return tk
	}

	empty := recorded("T-1")
	require.NoError(t, os.MkdirAll(empty.Worktree, 0o700))

	got, err := l.AddWorktree(empty)
	require.NoError(t, err)
	require.NoError(t, worktree.Check(repo, got.Worktree, "zmina/t-1"))
	assert.FileExists(t, filepath.Join(got.Worktree, "a"), "checked out")
	assert.NotEmpty(t, got.Fork)

	again, err := l.AddWorktree(got)
	require.NoError(t, err, "a finished worktree is taken as it is")
	assert.Equal(t, got.Worktree, again.Worktree)

	half := recorded("T-2")
	run(repo, "worktree", "add", "-q", "--lock", "--reason", "initializing", "-b", "zmina/t-2", half.Worktree, "main")

	_, err = l.AddWorktree(half)
	require.ErrorContains(t, err, "is locked (initializing)")

	kept, err := l.Store.Get("T-2")
	require.NoError(t, err)
	assert.Equal(t, task.Open, kept.State, "not dropped")

	plain := recorded("T-3")
	require.NoError(t, os.MkdirAll(plain.Worktree, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(plain.Worktree, "notes"), []byte("n"), 0o600))

	_, err = l.AddWorktree(plain)
	require.ErrorIs(t, err, worktree.ErrNotAWorktree)
	assert.FileExists(t, filepath.Join(plain.Worktree, "notes"))
}
