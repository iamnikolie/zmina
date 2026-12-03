package ledger

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/task"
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
