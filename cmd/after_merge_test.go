package cmd

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/task"
)

// afterMergeCrew is a crew with a role dev and a repository api under the crew's dir, one commit on main, and a task T-1 for dev with
// its own worktree and a commit on its branch. It returns the crew file and a git runner.
func afterMergeCrew(t *testing.T) (string, func(dir string, args ...string)) {
	t.Helper()

	crewFile := testCrew(t, "  dev:\n  designer:\n")
	repo := filepath.Join(filepath.Dir(crewFile), "api")

	git := func(dir string, args ...string) {
		t.Helper()

		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=t@t", "-c", "user.name=t"}, args...)...).CombinedOutput()
		require.NoError(t, err, string(out))
	}

	require.NoError(t, os.MkdirAll(repo, 0o700))
	git(repo, "init", "-q", "-b", "main")
	git(repo, "commit", "-q", "--allow-empty", "-m", "a")

	_, _, err := zm(t, crewFile, "task", "new", "dev", "--repo", "api", "--worktree", "--title", "Fix the login", "fix the login")
	require.NoError(t, err)

	tk := afterMergeTask(t, crewFile, "T-1")
	require.NoError(t, os.WriteFile(filepath.Join(tk.Worktree, "fix"), []byte("fix"), 0o600))
	git(tk.Worktree, "add", ".")
	git(tk.Worktree, "commit", "-q", "-m", "fix")

	return crewFile, git
}

func afterMergeTask(t *testing.T, file, id string) task.Task {
	t.Helper()

	tk, err := taskStore(mustCrew(t, file)).Get(id)
	require.NoError(t, err)

	return tk
}

// afterMergeBeatAt runs the ticker's after-merge step at now and returns what it printed. Each call is a beat of its own, so the
// marker that spaces the looks is taken away first.
func afterMergeBeatAt(t *testing.T, file string, now time.Time) string {
	t.Helper()

	require.NoError(t, os.RemoveAll(mustCrew(t, file).Layout().AfterMerge()))

	var out bytes.Buffer

	a := &app{out: &out, err: &out, crew: file}
	a.afterMergeBeat(now)

	return out.String()
}

// A check after merge waits for the branch to be merged, then for its window; when it fails the ticker makes a new task for the same
// role, linked both ways, in the same repository with a worktree of its own.
func TestAfterMergeCheckThatFailsMakesALinkedTask(t *testing.T) {
	file, git := afterMergeCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")

	out, _, err := zm(t, file, "task", "after-merge", "T-1", "echo errors: 3; exit 1", "--window", "1h")
	require.NoError(t, err)
	assert.Contains(t, out, "T-1: after merge, 1h after the merge: echo errors: 3; exit 1 · waits for the merge")

	now := time.Now()

	// Not merged: nothing runs, nothing is made.
	afterMergeBeatAt(t, file, now)
	am := afterMergeTask(t, file, "T-1").AfterMerge
	require.NotNil(t, am)
	assert.True(t, am.Merged.IsZero())
	assert.NotEmpty(t, am.Head, "the branch's head is kept, for when the branch is gone")

	// Merged, and the branch deleted: the merge is found by the head kept; the window begins.
	first := afterMergeTask(t, file, "T-1")
	git(repo, "merge", "-q", "--no-ff", "-m", "merge", first.Branch)
	git(repo, "worktree", "remove", "--force", first.Worktree)
	git(repo, "branch", "-D", first.Branch)

	afterMergeBeatAt(t, file, now)
	am = afterMergeTask(t, file, "T-1").AfterMerge
	require.False(t, am.Merged.IsZero())
	assert.Nil(t, am.Ran, "the window has not passed")

	// The window passes: the check runs in the repository, fails, and makes T-2 for dev.
	line := afterMergeBeatAt(t, file, now.Add(61*time.Minute))
	assert.Contains(t, line, "after merge T-1: failed")
	assert.Contains(t, line, "T-2 for dev")

	am = afterMergeTask(t, file, "T-1").AfterMerge
	require.NotNil(t, am.Ran)
	assert.Equal(t, 1, am.Ran.Exit)
	assert.Equal(t, "T-2", am.FollowUp)

	follow := afterMergeTask(t, file, "T-2")
	assert.Equal(t, "dev", follow.Role)
	assert.Equal(t, "T-1", follow.AfterMergeOf)
	assert.Equal(t, first.Repo, follow.Repo)
	assert.NotEmpty(t, follow.Worktree, "a worktree of its own, as the first had")
	assert.Equal(t, "Check after merge of T-1 failed: Fix the login", follow.Title)
	assert.Contains(t, follow.Asked, "The check after merge of T-1 failed: `echo errors: 3; exit 1` exit 1")
	assert.Contains(t, follow.Asked, "errors: 3")

	// It ran once: a later beat does nothing more.
	afterMergeBeatAt(t, file, now.Add(2*time.Hour))
	_, err = taskStore(mustCrew(t, file)).Get("T-3")
	require.Error(t, err)

	out, _, err = zm(t, file, "task", "after-merge", "T-1")
	require.NoError(t, err)
	assert.Contains(t, out, "failed: exit 1, T-2")

	out, _, err = zm(t, file, "task", "show", "T-1")
	require.NoError(t, err)
	assert.Contains(t, out, "after merge, 1h after the merge: echo errors: 3; exit 1 · failed: exit 1, T-2\n")

	out, _, err = zm(t, file, "task", "show", "T-2")
	require.NoError(t, err)
	assert.Contains(t, out, "after merge of T-1: its check failed and made this task\n")
}

// A check that passes makes nothing; one that waits for a named deploy starts its window at the first mark after the merge.
func TestAfterMergeCheckWaitsForTheDeployAndPasses(t *testing.T) {
	file, git := afterMergeCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")

	_, _, err := zm(t, file, "task", "after-merge", "T-1", "test -f fix", "--window", "0s", "--deploy", "web")
	require.NoError(t, err)

	// A deploy marked before the merge is not this change's.
	_, _, err = zm(t, file, "deployed", "web")
	require.NoError(t, err)

	git(repo, "merge", "-q", "--no-ff", "-m", "merge", afterMergeTask(t, file, "T-1").Branch)

	now := time.Now()
	afterMergeBeatAt(t, file, now)

	am := afterMergeTask(t, file, "T-1").AfterMerge
	require.False(t, am.Merged.IsZero())
	assert.True(t, am.Deployed.IsZero())
	assert.Nil(t, am.Ran)
	assert.Contains(t, am.State(time.UTC), "merged, waits for the deploy web")

	time.Sleep(10 * time.Millisecond)

	out, _, err := zm(t, file, "deployed", "web")
	require.NoError(t, err)
	assert.Contains(t, out, "deployed web at ")

	line := afterMergeBeatAt(t, file, time.Now())
	assert.Contains(t, line, "after merge T-1: passed (test -f fix)")

	am = afterMergeTask(t, file, "T-1").AfterMerge
	require.NotNil(t, am.Ran)
	assert.True(t, am.Ran.Passed())
	assert.Empty(t, am.FollowUp)

	_, err = taskStore(mustCrew(t, file)).Get("T-2")
	require.Error(t, err, "a passed check makes no task")
}

// Who may set it, and on what: the task's role, the dispatcher or the owner; a task with a branch of its own; a check that makes sense.
func TestAfterMergeCheckIsSetByTheAuthor(t *testing.T) {
	file, _ := afterMergeCrew(t)

	t.Setenv("ZMINA_ROLE", "designer")

	_, _, err := zm(t, file, "task", "after-merge", "T-1", "true")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "only the task's role (dev), the dispatcher or the owner")

	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err = zm(t, file, "task", "after-merge", "T-1", "true", "--window", "40d")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "at most")

	_, _, err = zm(t, file, "task", "after-merge", "T-1", "true", "--timeout", "20m")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "at most 5m")

	_, _, err = zm(t, file, "task", "after-merge", "T-1", "true", "--deploy", "web prod")
	require.Error(t, err)

	out, _, err := zm(t, file, "task", "after-merge", "T-1", "true", "--window", "2d")
	require.NoError(t, err)
	assert.Contains(t, out, "2d after the merge")
	assert.Equal(t, "dev", afterMergeTask(t, file, "T-1").AfterMerge.By)

	out, _, err = zm(t, file, "task", "after-merge", "T-1", "--clear")
	require.NoError(t, err)
	assert.Contains(t, out, "cleared")
	assert.Nil(t, afterMergeTask(t, file, "T-1").AfterMerge)

	t.Setenv("ZMINA_ROLE", "")

	_, _, err = zm(t, file, "task", "new", "dev", "no branch")
	require.NoError(t, err)

	_, _, err = zm(t, file, "task", "after-merge", "T-2", "true")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no branch of its own")
}

// A dropped task's check will never run: the beat ends it.
func TestAfterMergeCheckOfADroppedTaskEnds(t *testing.T) {
	file, _ := afterMergeCrew(t)

	_, _, err := zm(t, file, "task", "after-merge", "T-1", "true")
	require.NoError(t, err)

	_, _, err = zm(t, file, "task", "drop", "T-1", "--force")
	require.NoError(t, err)

	afterMergeBeatAt(t, file, time.Now())

	am := afterMergeTask(t, file, "T-1").AfterMerge
	assert.Equal(t, "the task was dropped", am.Ended)
	assert.False(t, am.Pending())
}

func TestAfterMergeWindowReadsDays(t *testing.T) {
	for in, want := range map[string]time.Duration{"": 24 * time.Hour, "90m": 90 * time.Minute, "2d": 48 * time.Hour, "0s": 0} {
		got, err := task.ParseWindow(in)
		require.NoError(t, err, in)
		assert.Equal(t, want, got, in)
	}

	for _, in := range []string{"-1h", "soon", "31d", "xd"} {
		_, err := task.ParseWindow(in)
		require.Error(t, err, in)
	}
}
