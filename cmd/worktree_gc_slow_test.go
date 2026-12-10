//go:build slow

// Sweeps and collections run against a git that is slow, or hangs, on purpose: a stand-in git first in PATH sleeps at
// one call, and the tests look at what the sweep does meanwhile, in real seconds (worktree.Timeout, shift.LockWait). A
// loaded machine moves those seconds, so they run in make test and make test-slow, not in the fast gate (see AGENTS.md,
// the slow tag).

package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// slowGit puts a git first in PATH that, at its first show-ref, runs slow (a shell command) before the real one;
// the file started appears when it does.
func slowGit(t *testing.T, slow string) (started string) {
	t.Helper()

	return slowGitOn(t, `[ "$3" = show-ref ]`, slow)
}

// slowGitOn is slowGit at the first git call that matches on (a shell test of its arguments: $1 $2 are -C and the
// directory, $3 on the command).
func slowGitOn(t *testing.T, on, slow string) (started string) {
	t.Helper()

	real, err := exec.LookPath("git")
	require.NoError(t, err)

	dir := t.TempDir()
	started = filepath.Join(dir, "started")

	script := `#!/bin/sh
if ` + on + ` && [ ! -e '` + started + `' ]; then
  touch '` + started + `'
  ` + slow + `
fi
exec '` + real + `' "$@"
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o700))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	return started
}

// The sweep's pass holds no state lock: while git is slow in it, every other zmina can take the lock.
func TestSweepPassHoldsNoStateLockWhileGitReads(t *testing.T) {
	sc := newSweepCrew(t, "worktree_gc: daily\n")

	c, err := crew.Load(sc.file)
	require.NoError(t, err)

	started := slowGit(t, "sleep 3")

	was := shift.LockWait
	shift.LockWait = time.Second

	t.Cleanup(func() { shift.LockWait = was })

	done := make(chan error, 1)

	go func() {
		_, _, err := zm(t, sc.file, "_worktree-sweep")
		done <- err
	}()

	require.Eventually(t, func() bool { _, err := os.Stat(started); return err == nil }, 20*time.Second,
		20*time.Millisecond, "the pass never began")

	l, err := shift.Lock(c.StateDir())
	require.NoError(t, err, "the pass holds the state lock while git reads")
	l.Release()

	select {
	case err := <-done:
		t.Fatalf("the pass ended (%v) before git did: the test proved nothing", err)
	default:
	}

	require.NoError(t, <-done)
	assert.False(t, sc.exists("T-1"), "the pass went on to the end")
}

func TestTaskGCLetsTheLockGoBetweenRemovals(t *testing.T) {
	sc := newSweepCrew(t, "")

	c, err := crew.Load(sc.file)
	require.NoError(t, err)

	// T-2 merged too: two removals, and git is slow at the first read of the second.
	testgit.Run(t, sc.repo, "merge", "-q", "--no-ff", "-m", "merge T-2", sc.branch["T-2"])

	started := slowGitOn(t, `[ "$3" = show-ref ] && [ "$6" = 'refs/heads/`+sc.branch["T-2"]+`' ]`, "sleep 3")

	was := shift.LockWait
	shift.LockWait = time.Second

	t.Cleanup(func() { shift.LockWait = was })

	type result struct {
		out string
		err error
	}

	done := make(chan result, 1)

	go func() {
		out, _, err := zm(t, sc.file, "task", "gc")
		done <- result{out, err}
	}()

	require.Eventually(t, func() bool { _, err := os.Stat(started); return err == nil }, 20*time.Second,
		20*time.Millisecond, "gc never reached the second task")

	assert.False(t, sc.exists("T-1"), "the first removal is behind")

	l, err := shift.TryLockAs(c.StateDir(), shift.LockOpts{})
	require.NoError(t, err, "task gc holds the state lock between removals")
	l.Release()

	_, _, err = zm(t, sc.file, "task", "set", "T-4", "--note", "while gc runs")
	require.NoError(t, err, "a command that takes the lock runs meanwhile")

	select {
	case r := <-done:
		t.Fatalf("gc ended (%v) before git did: the test proved nothing", r.err)
	default:
	}

	r := <-done
	require.NoError(t, r.err)
	assert.False(t, sc.exists("T-2"), "the collection went on to the end")
	assert.False(t, sc.hasBranch(t, "T-2"))
	assert.True(t, sc.exists("T-3"), "uncommitted changes")
	assert.True(t, sc.exists("T-4"), "an open task")
}

// A task is reopened either before task gc judges it again under the lock (it keeps its worktree) or after its removal
// is over, never in between: the removal holds the lock, and a reopen asked meanwhile waits for it.
func TestTaskGCRemovalAndAReopenDoNotCross(t *testing.T) {
	sc := newSweepCrew(t, "")

	c, err := crew.Load(sc.file)
	require.NoError(t, err)

	started := slowGitOn(t, `[ "$3" = worktree ] && [ "$4" = remove ]`, "sleep 3")

	done := make(chan error, 1)

	go func() {
		_, _, err := zm(t, sc.file, "task", "gc")
		done <- err
	}()

	require.Eventually(t, func() bool { _, err := os.Stat(started); return err == nil }, 20*time.Second,
		20*time.Millisecond, "gc never began a removal")

	_, err = shift.TryLockAs(c.StateDir(), shift.LockOpts{})
	require.ErrorIs(t, err, shift.ErrLockHeld, "a removal under way holds the lock")

	_, _, err = zm(t, sc.file, "task", "set", "T-1", "open")
	require.NoError(t, err)
	assert.False(t, sc.exists("T-1"), "the reopen went through only once the removal was over")

	require.NoError(t, <-done)

	out, _, err := zm(t, sc.file, "task", "show", "T-1")
	require.NoError(t, err)
	assert.Contains(t, out, "· open ·")
}

// A pass has no deadline of its own: a git call that hangs (a process it started holds its pipes) ends after its own
// timeout, its task is kept with git's words, and the pass goes on to the end.
func TestSweepPassGoesOnPastAHungGitCall(t *testing.T) {
	sc := newSweepCrew(t, "worktree_gc: daily\n")

	testgit.Run(t, sc.repo, "merge", "-q", "--no-ff", "-m", "merge T-2", sc.branch["T-2"])

	// Every git call of the pass has this timeout, the hung one and the plain ones alike, and the hung one costs all of it. So it is
	// long enough that a plain git call is never cut by it, whatever the machine is doing (the load that stalled the whole pass for
	// 3 s cut every call at once), and short against the hang (a minute).
	was := worktree.Timeout
	worktree.Timeout = 15 * time.Second

	t.Cleanup(func() { worktree.Timeout = was })

	// The first task's first show-ref: a child of git that outlives it holding the pipes.
	slowGit(t, "sleep 60")

	begin := time.Now()

	out, _, err := zm(t, sc.file, "_worktree-sweep")
	require.NoError(t, err, "a pass fails nothing")
	assert.Less(t, time.Since(begin), 40*time.Second, "the hung call ended by its own timeout")
	assert.Contains(t, out, "worktree sweep: kept T-1: git show-ref")
	assert.Contains(t, out, "worktree sweep: removed 1, kept 2 (1 uncommitted changes, 1 failed)\n")
	assert.True(t, sc.exists("T-1"), "what git could not say is kept")
	assert.False(t, sc.exists("T-2"), "the pass went on past it")
	assert.True(t, sc.exists("T-3"))
}
