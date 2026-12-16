package cmd

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/testgit"
)

// sweepInBeat runs the sweep's pass in the beat that claims it, for the package's tests (see TestMain).
func sweepInBeat(a *app, _ *crew.Crew) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	a.PrintTick(a.worktreeSweepPass(ctx))

	return nil
}

// sweepCrew is a crew with an api repo and four tasks that have worktrees: T-1 done and merged, T-2 done with a
// commit main does not have, T-3 done with changes left in its worktree, T-4 still open.
type sweepCrew struct {
	file, repo string
	wt         map[string]string // worktree of T-1 … T-4
	branch     map[string]string
}

// newSweepCrew makes the crew; key is a line of the crew file ("worktree_gc: daily\n", or nothing).
func newSweepCrew(t *testing.T, key string) *sweepCrew {
	t.Helper()

	crewFile := testCrew(t, "  dev:\n")

	raw := mustRead(t, crewFile)
	require.NoError(t, os.WriteFile(crewFile, []byte(strings.Replace(string(raw), "roles:\n", key+"roles:\n", 1)), 0o600))

	repo := filepath.Join(filepath.Dir(crewFile), "api")
	require.NoError(t, os.MkdirAll(repo, 0o700))
	testgit.Run(t, repo, "init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "a"), []byte("a"), 0o600))
	testgit.Run(t, repo, "add", ".")
	testgit.Run(t, repo, "commit", "-q", "-m", "a")

	sc := &sweepCrew{file: crewFile, repo: repo, wt: map[string]string{}, branch: map[string]string{}}

	for _, id := range []string{"T-1", "T-2", "T-3", "T-4"} {
		out, _, err := zm(t, crewFile, "task", "new", "dev", "--work", "-", "--repo", "api", "--worktree", "work "+id)
		require.NoError(t, err)

		sc.wt[id] = strings.Fields(strings.SplitN(out, "worktree ", 2)[1])[0]
		sc.branch[id] = testgit.Run(t, sc.wt[id], "rev-parse", "--abbrev-ref", "HEAD")
	}

	commit := func(id string) {
		require.NoError(t, os.WriteFile(filepath.Join(sc.wt[id], "b-"+id), []byte(id), 0o600))
		testgit.Run(t, sc.wt[id], "add", ".")
		testgit.Run(t, sc.wt[id], "commit", "-q", "-m", id)
	}

	commit("T-1")
	testgit.Run(t, repo, "merge", "-q", "--ff-only", sc.branch["T-1"])
	_, _, err := zm(t, crewFile, "task", "done", "T-1")
	require.NoError(t, err)

	commit("T-2")
	_, _, err = zm(t, crewFile, "task", "done", "T-2")
	require.NoError(t, err)

	require.NoError(t, os.WriteFile(filepath.Join(sc.wt["T-3"], "left"), []byte("x"), 0o600))
	_, _, err = zm(t, crewFile, "task", "done", "T-3", "--force")
	require.NoError(t, err)

	return sc
}

func (sc *sweepCrew) exists(id string) bool {
	_, err := os.Stat(sc.wt[id])

	return err == nil
}

func (sc *sweepCrew) hasBranch(t *testing.T, id string) bool {
	t.Helper()

	return testgit.Run(t, sc.repo, "branch", "--list", sc.branch[id]) != ""
}

// sweptAt is when the ticker last began its sweep, from the saved state.
func (sc *sweepCrew) sweptAt(t *testing.T) time.Time {
	t.Helper()

	c, err := crew.Load(sc.file)
	require.NoError(t, err)

	st, err := shift.Read(c.StateDir())
	require.NoError(t, err)

	return st.WorktreeGCAt
}

// setSweptAt writes the time of the last sweep, as an older beat would have left it.
func (sc *sweepCrew) setSweptAt(t *testing.T, at time.Time) {
	t.Helper()

	c, err := crew.Load(sc.file)
	require.NoError(t, err)

	l, err := shift.Lock(c.StateDir())
	require.NoError(t, err)

	l.WorktreeGCAt = at
	require.NoError(t, l.Save())
}

// With worktree_gc: daily the ticker removes a merged closed task's worktree and branch, and leaves an unmerged one,
// one with changes and an open task's; it does so once, and again only when a day has passed.
func TestTickSweepsMergedClosedWorktreesOnceADay(t *testing.T) {
	sc := newSweepCrew(t, "worktree_gc: daily\n")

	require.True(t, sc.sweptAt(t).IsZero())

	before := time.Now()

	out, _, err := zm(t, sc.file, "tick")
	require.NoError(t, err)
	assert.Contains(t, out, "worktree sweep: removed 1")

	assert.False(t, sc.exists("T-1"), "merged and clean: gone")
	assert.False(t, sc.hasBranch(t, "T-1"))
	assert.True(t, sc.exists("T-2"), "its branch is not merged")
	assert.True(t, sc.hasBranch(t, "T-2"))
	assert.True(t, sc.exists("T-3"), "uncommitted changes")
	assert.True(t, sc.exists("T-4"), "an open task")
	assert.FileExists(t, filepath.Join(sc.wt["T-3"], "left"))

	started := sc.sweptAt(t)
	assert.False(t, started.Before(before.Add(-time.Second)), "the sweep's start is remembered")

	out, _, err = zm(t, sc.file, "log", "--task", "1")
	require.NoError(t, err)
	assert.Contains(t, out, "by ticker  worktree removed: ", "an event for the removal, the beat's own")

	// T-2 is merged now, but the sweep has run today.
	testgit.Run(t, sc.repo, "merge", "-q", "--no-ff", "-m", "merge T-2", sc.branch["T-2"])

	out, _, err = zm(t, sc.file, "tick")
	require.NoError(t, err)
	assert.NotContains(t, out, "worktree sweep")
	assert.True(t, sc.exists("T-2"), "not swept again within the day")
	assert.True(t, started.Equal(sc.sweptAt(t)), "and the day is still counted from the first sweep")

	sc.setSweptAt(t, time.Now().Add(-23*time.Hour))

	_, _, err = zm(t, sc.file, "tick")
	require.NoError(t, err)
	assert.True(t, sc.exists("T-2"), "23 hours is not a day")

	sc.setSweptAt(t, time.Now().Add(-25*time.Hour))

	out, _, err = zm(t, sc.file, "tick")
	require.NoError(t, err)
	assert.Contains(t, out, "worktree sweep: removed 1")
	assert.False(t, sc.exists("T-2"), "merged by now: gone with the next day's sweep")
	assert.True(t, sc.exists("T-3"), "changes are never swept, however many days")
	assert.True(t, sc.exists("T-4"))
	assert.True(t, sc.sweptAt(t).After(started))
}

// Without the key, or with it off, the ticker sweeps nothing and remembers nothing.
func TestTickSweepsNothingUnlessAsked(t *testing.T) {
	for _, key := range []string{"", "worktree_gc: off\n"} {
		sc := newSweepCrew(t, key)

		out, _, err := zm(t, sc.file, "tick")
		require.NoError(t, err, key)
		assert.NotContains(t, out, "worktree sweep", key)

		assert.True(t, sc.exists("T-1"), "merged and closed, but nobody asked: "+key)
		assert.True(t, sc.sweptAt(t).IsZero(), key)
	}

	_, _, err := zm(t, newSweepCrew(t, "").file, "task", "gc")
	require.NoError(t, err, "plain task gc is as it was")
}

// The beat only claims the sweep and starts its pass off the beat, once a day; the pass, started on its own, does the
// work and counts what it removed and kept and why.
func TestTheBeatClaimsTheSweepAndItsPassRunsOffTheBeat(t *testing.T) {
	sc := newSweepCrew(t, "worktree_gc: daily\n")

	var started []string

	worktreeSweepStart = func(_ *app, c *crew.Crew) error { started = append(started, c.Path); return nil }

	t.Cleanup(func() { worktreeSweepStart = sweepInBeat })

	out, _, err := zm(t, sc.file, "tick")
	require.NoError(t, err)
	assert.Equal(t, []string{sc.file}, started, "the pass was started for the crew")
	assert.NotContains(t, out, "worktree sweep", "the beat itself sweeps nothing")
	assert.True(t, sc.exists("T-1"))
	assert.False(t, sc.sweptAt(t).IsZero(), "claimed")

	_, _, err = zm(t, sc.file, "tick")
	require.NoError(t, err)
	assert.Len(t, started, 1, "a beat that comes while it is claimed starts none")

	out, _, err = zm(t, sc.file, "_worktree-sweep")
	require.NoError(t, err)
	assert.Contains(t, out, "worktree sweep: removed 1, kept 2 (1 not merged, 1 uncommitted changes)\n")
	assert.False(t, sc.exists("T-1"))
	assert.True(t, sc.exists("T-2"))
	assert.True(t, sc.exists("T-3"))

	out, _, err = zm(t, sc.file, "log")
	require.NoError(t, err)
	assert.Contains(t, out, "worktree-sweep  by ticker  removed 1, kept 2 (1 not merged, 1 uncommitted changes)")

	// A beat whose start failed says so and fails nothing.
	worktreeSweepStart = func(*app, *crew.Crew) error { return errors.New("no binary") }

	sc.setSweptAt(t, time.Now().Add(-25*time.Hour))

	out, _, err = zm(t, sc.file, "tick")
	require.NoError(t, err)
	assert.Contains(t, out, "worktree sweep: not started: no binary")
}

// Two passes never run side by side: one that finds another's lock does nothing.
func TestSweepPassIsOneAtATime(t *testing.T) {
	sc := newSweepCrew(t, "worktree_gc: daily\n")

	c, err := crew.Load(sc.file)
	require.NoError(t, err)

	unlock, err := cli.TryLockFile(c.Layout().WorktreeSweepLock())
	require.NoError(t, err)

	out, _, err := zm(t, sc.file, "_worktree-sweep")
	require.NoError(t, err)
	assert.Contains(t, out, "worktree sweep: another pass is running, this one does nothing")
	assert.True(t, sc.exists("T-1"))

	unlock()

	out, _, err = zm(t, sc.file, "_worktree-sweep")
	require.NoError(t, err)
	assert.Contains(t, out, "worktree sweep: removed 1")
	assert.False(t, sc.exists("T-1"))
}

// A sweep that cannot read the tasks says so in the beat's output and fails nothing.
func TestTickSweepFailureIsALineNotAnError(t *testing.T) {
	crewFile := testCrew(t, "")

	raw := mustRead(t, crewFile)
	require.NoError(t, os.WriteFile(crewFile, []byte(strings.Replace(string(raw), "roles:\n", "worktree_gc: daily\nroles:\n", 1)), 0o600))

	c, err := crew.Load(crewFile)
	require.NoError(t, err)

	// Where the tasks are is a file: they cannot be listed.
	require.NoError(t, os.MkdirAll(c.StateDir(), 0o700))
	require.NoError(t, os.WriteFile(c.Layout().Tasks(), []byte("not a directory"), 0o600))

	out, _, err := zm(t, crewFile, "tick")
	require.NoError(t, err)
	assert.Contains(t, out, "worktree sweep: task:")
}

// stackedTask makes a task whose worktree starts on a branch of its own (a task started on another task's branch), commits in
// it, merges the task's branch into main when merged is set, closes the task, and then removes the base branch, as the sweep of
// the task it stood for does once that one is merged. It returns the task's id, worktree and branch.
func (sc *sweepCrew) stackedTask(t *testing.T, name string, merged bool) (id, worktree, branch string) {
	t.Helper()

	git := testgit.In(t, sc.repo)
	base := "base-" + name

	git("branch", base, "main")
	testgit.Run(t, sc.repo, "checkout", "-q", base)
	require.NoError(t, os.WriteFile(filepath.Join(sc.repo, base), []byte(base), 0o600))
	git("add", ".")
	git("commit", "-q", "-m", base)
	git("checkout", "-q", "main")

	out, _, err := zm(t, sc.file, "task", "new", "dev", "--work", "-", "--repo", "api", "--worktree", "--base", base, "stacked "+name)
	require.NoError(t, err)

	id = strings.Fields(out)[0]
	worktree = strings.Fields(strings.SplitN(out, "worktree ", 2)[1])[0]
	branch = testgit.Run(t, worktree, "rev-parse", "--abbrev-ref", "HEAD")

	require.NoError(t, os.WriteFile(filepath.Join(worktree, "own-"+name), []byte(name), 0o600))
	testgit.Run(t, worktree, "add", ".")
	testgit.Run(t, worktree, "commit", "-q", "-m", "own "+name)

	if merged {
		git("merge", "-q", "--ff-only", branch)
	}

	_, _, err = zm(t, sc.file, "task", "done", id)
	require.NoError(t, err)

	git("branch", "-D", base)

	return id, worktree, branch
}

// The sweep failed every day on a task started on another task's branch once that base was merged and removed: git cannot
// judge against a branch that is not there (merge-base, exit 128), and the task was kept with that error each day. Its branch
// is judged by main instead: in main, its worktree and branch go; in none, they stay, and the sweep says once that it needs a
// hand, never again, and counts it.
func TestSweepJudgesATaskWhoseBaseIsGoneByMain(t *testing.T) {
	sc := newSweepCrew(t, "worktree_gc: daily\n")

	inMain, inMainTree, inMainBranch := sc.stackedTask(t, "in-main", true)
	apart, apartTree, apartBranch := sc.stackedTask(t, "apart", false)

	// The case: git cannot judge a branch against a base that is not there.
	var exit *exec.ExitError

	err := exec.Command("git", "-C", sc.repo, "merge-base", "--is-ancestor", apartBranch, "base-apart").Run()
	require.ErrorAs(t, err, &exit)
	require.Equal(t, 128, exit.ExitCode())

	out, _, err := zm(t, sc.file, "_worktree-sweep")
	require.NoError(t, err)
	assert.NotContains(t, out, "exit status 128", "no git failure")
	assert.NotContains(t, out, "kept "+inMain, "the task in main is not kept")

	_, statErr := os.Stat(inMainTree)
	assert.True(t, os.IsNotExist(statErr), "in main: its worktree went")
	assert.Empty(t, testgit.Run(t, sc.repo, "branch", "--list", inMainBranch), "and its branch")

	assert.DirExists(t, apartTree, "in no main line: untouched")
	assert.NotEmpty(t, testgit.Run(t, sc.repo, "branch", "--list", apartBranch))
	assert.FileExists(t, filepath.Join(apartTree, "own-apart"))

	line := "worktree sweep: kept " + apart + ": branch " + apartBranch + " is not merged: its base base-apart is gone, and the branch is not in main; it needs a hand"
	assert.Equal(t, 1, strings.Count(out, line), out)
	assert.Contains(t, out, "(1 not merged, 1 base gone, 1 uncommitted changes)", "counted: "+out)

	log, _, err := zm(t, sc.file, "log")
	require.NoError(t, err)
	assert.Contains(t, log, "base gone, work in no main line, kept for a hand: "+apart)

	// The next day's sweep keeps it as quietly as any unmerged one: counted, not said.
	out, _, err = zm(t, sc.file, "_worktree-sweep")
	require.NoError(t, err)
	assert.NotContains(t, out, "kept "+apart, out)
	assert.NotContains(t, out, "exit status 128")
	assert.Contains(t, out, "1 base gone", out)
	assert.DirExists(t, apartTree)

	log, _, err = zm(t, sc.file, "log")
	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(log, "kept for a hand: "+apart), "one event, not one a day")

	// It reaches main by a hand: the next sweep takes it as any merged one.
	testgit.Run(t, sc.repo, "merge", "-q", "--ff-only", apartBranch)

	out, _, err = zm(t, sc.file, "_worktree-sweep")
	require.NoError(t, err)
	assert.NotContains(t, out, "base gone")
	assert.NoDirExists(t, apartTree)
}
