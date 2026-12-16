package cmd

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/delivery"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// afterMergeCrew is a crew with a role dev and a repository api under the crew's dir, one commit on main, and a task T-1 for dev with
// its own worktree and a commit on its branch. It returns the crew file and a git runner.
func afterMergeCrew(t *testing.T) (string, func(dir string, args ...string) string) {
	t.Helper()

	crewFile := testCrew(t, "  dev:\n  designer:\n")
	repo := filepath.Join(filepath.Dir(crewFile), "api")

	git := testgit.For(t)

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

	tk, err := cli.TaskStore(mustCrew(t, file)).Get(id)
	require.NoError(t, err)

	return tk
}

// afterMergeBeatAt runs the ticker's after-merge step at now and returns what it printed. Each call is a beat of its own, so the
// marker that spaces the looks is taken away first.
func afterMergeBeatAt(t *testing.T, file string, now time.Time) string {
	t.Helper()

	require.NoError(t, os.RemoveAll(mustCrew(t, file).Layout().AfterMerge()))

	var out bytes.Buffer

	a := &app{App: &cli.App{Out: &out, Err: &out, CrewFile: file}}
	a.wired().Beat("after-merge", now)

	return out.String()
}

// afterMergeChildEnv names the crew file a child of TestAfterMergeSignalEndsTheCheck runs one beat of.
const afterMergeChildEnv = "ZMINA_TEST_AFTER_MERGE_CHILD"

// The session that holds the task's hand-out sets its check after merge; an earlier session of the role, or a copy of it, does
// not: refused as late, exit 5, the task unchanged. The owner and the dispatcher still may.
func TestAfterMergeIsRefusedToAStaleSession(t *testing.T) {
	file, _ := afterMergeCrew(t)
	c := mustCrew(t, file)

	tk := afterMergeTask(t, file, "T-1")
	tk.Delivery = &task.Delivery{ID: "pkt-a", Role: "dev", Gen: 2, Session: "new-session", QueuedAt: time.Now().UTC()}
	require.NoError(t, cli.TaskStore(c).Put(tk))

	asSession(t, "dev", "old-session")

	_, _, err := zm(t, file, "task", "after-merge", "T-1", "true")
	require.Error(t, err)
	assert.Equal(t, delivery.ExitLate, exitCodeOf(t, err))
	assert.Nil(t, afterMergeTask(t, file, "T-1").AfterMerge)

	asSession(t, "dev", "new-session")

	_, _, err = zm(t, file, "task", "after-merge", "T-1", "true")
	require.NoError(t, err)

	asSession(t, "dev", "old-session")

	_, _, err = zm(t, file, "task", "after-merge", "T-1", "--clear")
	require.Error(t, err)
	assert.Equal(t, delivery.ExitLate, exitCodeOf(t, err))
	assert.NotNil(t, afterMergeTask(t, file, "T-1").AfterMerge)

	asSession(t, "dev#2", "other-session")

	_, _, err = zm(t, file, "task", "after-merge", "T-1", "--clear")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "only the task's role (dev)")

	asSession(t, "", "")

	_, _, err = zm(t, file, "task", "after-merge", "T-1", "--clear")
	require.NoError(t, err, "the owner")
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
	_, err = cli.TaskStore(mustCrew(t, file)).Get("T-3")
	require.Error(t, err)

	out, _, err = zm(t, file, "task", "after-merge", "T-1")
	require.NoError(t, err)
	assert.Contains(t, out, "failed: exit 1, T-2")

	out, _, err = zm(t, file, "task", "show", "T-1")
	require.NoError(t, err)
	assert.Contains(t, out, "after merge, 1h after the merge: echo errors: 3; exit 1 · failed: exit 1, T-2 · set by the owner\n")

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
	_, _, err = zm(t, file, "task", "deployed", "web")
	require.NoError(t, err)

	git(repo, "merge", "-q", "--no-ff", "-m", "merge", afterMergeTask(t, file, "T-1").Branch)

	now := time.Now()
	afterMergeBeatAt(t, file, now)

	am := afterMergeTask(t, file, "T-1").AfterMerge
	require.False(t, am.Merged.IsZero())
	assert.True(t, am.Deployed.IsZero())
	assert.Nil(t, am.Ran)
	assert.Contains(t, am.State(time.UTC), "merged, waits for the deploy web")

	// The mark is taken now, at or after the merge's moment (the first mark at or after the merge starts the window), and the
	// clock does not run back: nothing to wait for.
	out, _, err := zm(t, file, "task", "deployed", "web")
	require.NoError(t, err)
	assert.Contains(t, out, "deployed web at ")

	line := afterMergeBeatAt(t, file, time.Now())
	assert.Contains(t, line, "after merge T-1: passed (test -f fix)")

	am = afterMergeTask(t, file, "T-1").AfterMerge
	require.NotNil(t, am.Ran)
	assert.True(t, am.Ran.Passed())
	assert.Empty(t, am.FollowUp)

	_, err = cli.TaskStore(mustCrew(t, file)).Get("T-2")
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

// A deploy marked after the merge and before the ticker's first look is the deploy of this change: zmina deployed looks in git
// itself, and the check's window starts at its mark.
func TestAfterMergeDeployBeforeTheFirstLookStartsTheWindow(t *testing.T) {
	file, git := afterMergeCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")

	_, _, err := zm(t, file, "task", "after-merge", "T-1", "test -f fix", "--window", "0s", "--deploy", "web")
	require.NoError(t, err)

	git(repo, "merge", "-q", "--no-ff", "-m", "merge", afterMergeTask(t, file, "T-1").Branch)

	_, _, err = zm(t, file, "task", "deployed", "web")
	require.NoError(t, err)

	am := afterMergeTask(t, file, "T-1").AfterMerge
	require.False(t, am.Merged.IsZero(), "the deploy found the merge")
	require.False(t, am.Deployed.IsZero(), "and started the window")

	line := afterMergeBeatAt(t, file, time.Now())
	assert.Contains(t, line, "after merge T-1: passed (test -f fix)")
}

// The branch's head is kept when the check is set, so a branch merged and deleted before the ticker first looks is still found
// merged; a branch the ticker saw that got more commits before it was merged and deleted is found by the head it saw.
func TestAfterMergeFindsTheMergeOfABranchGoneBeforeTheFirstLook(t *testing.T) {
	t.Run("gone before the first look", func(t *testing.T) {
		file, git := afterMergeCrew(t)
		repo := filepath.Join(filepath.Dir(file), "api")

		_, _, err := zm(t, file, "task", "after-merge", "T-1", "true")
		require.NoError(t, err)

		tk := afterMergeTask(t, file, "T-1")
		assert.NotEmpty(t, tk.AfterMerge.Head, "the head is kept when the check is set")

		git(repo, "merge", "-q", "--no-ff", "-m", "merge", tk.Branch)
		git(repo, "worktree", "remove", "--force", tk.Worktree)
		git(repo, "branch", "-D", tk.Branch)

		afterMergeBeatAt(t, file, time.Now())
		assert.False(t, afterMergeTask(t, file, "T-1").AfterMerge.Merged.IsZero())
	})

	t.Run("commits after a look", func(t *testing.T) {
		file, git := afterMergeCrew(t)
		repo := filepath.Join(filepath.Dir(file), "api")

		_, _, err := zm(t, file, "task", "after-merge", "T-1", "true")
		require.NoError(t, err)

		afterMergeBeatAt(t, file, time.Now())

		tk := afterMergeTask(t, file, "T-1")
		require.NoError(t, os.WriteFile(filepath.Join(tk.Worktree, "more"), []byte("more"), 0o600))
		git(tk.Worktree, "add", ".")
		git(tk.Worktree, "commit", "-q", "-m", "more")

		git(repo, "merge", "-q", "--no-ff", "-m", "merge", tk.Branch)
		git(repo, "worktree", "remove", "--force", tk.Worktree)
		git(repo, "branch", "-D", tk.Branch)

		afterMergeBeatAt(t, file, time.Now())
		assert.False(t, afterMergeTask(t, file, "T-1").AfterMerge.Merged.IsZero())
	})
}

// A collection leaves the branch of a task whose check after merge has not yet seen the merge: the ticker finds the merge by it.
// Once seen, the branch goes.
func TestAfterMergeKeepsTheBranchFromACollectionUntilTheMergeIsSeen(t *testing.T) {
	file, git := afterMergeCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")

	_, _, err := zm(t, file, "task", "after-merge", "T-1", "true", "--window", "1h")
	require.NoError(t, err)

	_, _, err = zm(t, file, "task", "done", "T-1")
	require.NoError(t, err)

	tk := afterMergeTask(t, file, "T-1")
	git(repo, "merge", "-q", "--no-ff", "-m", "merge", tk.Branch)

	_, _, err = zm(t, file, "task", "gc")
	require.NoError(t, err)

	_, err = os.Stat(tk.Worktree)
	require.NoError(t, err, "kept: the check has not seen the merge")

	afterMergeBeatAt(t, file, time.Now())
	require.False(t, afterMergeTask(t, file, "T-1").AfterMerge.Merged.IsZero())

	_, _, err = zm(t, file, "task", "gc")
	require.NoError(t, err)

	_, err = os.Stat(tk.Worktree)
	assert.True(t, os.IsNotExist(err), "the merge seen, the worktree goes")
}

// Two beats that overlap run a check once: the pass that runs it holds a lock of its own until it has recorded the run.
func TestAfterMergeChecksRunOnceWhenBeatsOverlap(t *testing.T) {
	file, git := afterMergeCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")
	ran := filepath.Join(t.TempDir(), "ran")

	_, _, err := zm(t, file, "task", "after-merge", "T-1", "printf x >> '"+ran+"'; sleep 1", "--window", "0s")
	require.NoError(t, err)

	git(repo, "merge", "-q", "--no-ff", "-m", "merge", afterMergeTask(t, file, "T-1").Branch)
	afterMergeBeatAt(t, file, time.Now()) // finds the merge, and runs it: the window is 0s

	raw, err := os.ReadFile(ran)
	require.NoError(t, err)
	require.Equal(t, "x", string(raw))

	// Set again: pending once more; two beats at once run it once.
	_, _, err = zm(t, file, "task", "after-merge", "T-1", "printf y >> '"+ran+"'; sleep 1", "--window", "0s")
	require.NoError(t, err)

	done := make(chan struct{}, 2)

	for range 2 {
		go func() {
			defer func() { done <- struct{}{} }()

			var out bytes.Buffer

			a := &app{App: &cli.App{Out: &out, Err: &out, CrewFile: file}}
			a.wired().Beat("after-merge", time.Now())
		}()
	}

	<-done
	<-done

	raw, err = os.ReadFile(ran)
	require.NoError(t, err)
	assert.Equal(t, "xy", string(raw), "the check ran once")
}

// A beat held by another pass runs nothing.
func TestAfterMergeBeatWaitsForThePassThatRuns(t *testing.T) {
	file, git := afterMergeCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")

	_, _, err := zm(t, file, "task", "after-merge", "T-1", "true", "--window", "0s")
	require.NoError(t, err)

	git(repo, "merge", "-q", "--no-ff", "-m", "merge", afterMergeTask(t, file, "T-1").Branch)

	unlock, err := cli.TryLockFile(mustCrew(t, file).Layout().AfterMergeLock())
	require.NoError(t, err)

	afterMergeBeatAt(t, file, time.Now())
	assert.True(t, afterMergeTask(t, file, "T-1").AfterMerge.Merged.IsZero(), "the other pass looks")

	unlock()

	afterMergeBeatAt(t, file, time.Now())
	assert.NotNil(t, afterMergeTask(t, file, "T-1").AfterMerge.Ran)
}

// TestAfterMergeChild is the child: one beat of the crew file it is given, nothing when it is given none.
func TestAfterMergeChild(t *testing.T) {
	file := os.Getenv(afterMergeChildEnv)
	if file == "" {
		t.Skip("run by TestAfterMergeSignalEndsTheCheck")
	}

	var out bytes.Buffer

	a := &app{App: &cli.App{Out: &out, Err: &out, CrewFile: file}}
	a.wired().Beat("after-merge", time.Now())
}

// A signal to the ticker ends the check it runs, its whole process group, and then the ticker: nothing of the check goes on, and
// it is not recorded as run, so the next beat runs it. The check cannot end by itself while the test runs: a process of its group
// waits for a release file only the test could make (or for its directory to go at cleanup), so a loaded machine changes how long
// the test takes, not what it shows.
func TestAfterMergeSignalEndsTheCheck(t *testing.T) {
	file, git := afterMergeCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")
	dir := t.TempDir()
	pidFile, started := filepath.Join(dir, "pid"), filepath.Join(dir, "started")
	release, escaped := filepath.Join(dir, "release"), filepath.Join(dir, "escaped")

	waiter := `echo $$ > "` + pidFile + `"; touch "` + started + `"; ` +
		`while [ -d "` + dir + `" ] && [ ! -e "` + release + `" ]; do sleep 0.05; done; touch "` + escaped + `"`
	_, _, err := zm(t, file, "task", "after-merge", "T-1", "sh -c '"+waiter+"' & wait", "--window", "0s")
	require.NoError(t, err)

	git(repo, "merge", "-q", "--no-ff", "-m", "merge", afterMergeTask(t, file, "T-1").Branch)

	child := exec.Command(os.Args[0], "-test.run=^TestAfterMergeChild$")
	child.Env = append(os.Environ(), afterMergeChildEnv+"="+file)
	require.NoError(t, child.Start())

	require.Eventually(t, func() bool { _, err := os.Stat(started); return err == nil }, 60*time.Second, 20*time.Millisecond,
		"the check did not start")

	raw, err := os.ReadFile(pidFile)
	require.NoError(t, err)

	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	require.NoError(t, err)

	require.NoError(t, child.Process.Signal(syscall.SIGTERM))

	err = child.Wait()
	require.Error(t, err)

	ws, ok := child.ProcessState.Sys().(syscall.WaitStatus)
	require.True(t, ok)
	assert.True(t, ws.Signaled(), "the ticker ends by the signal: %v", err)
	assert.Equal(t, syscall.SIGTERM, ws.Signal())

	require.Eventually(t, func() bool { return syscall.Kill(pid, 0) != nil }, 60*time.Second, 20*time.Millisecond,
		"the check's waiter %d outlived the ticker", pid)

	require.NoError(t, os.WriteFile(release, nil, 0o600))

	_, err = os.Stat(escaped)
	assert.True(t, os.IsNotExist(err), "nothing of the check went on")

	am := afterMergeTask(t, file, "T-1").AfterMerge
	assert.Nil(t, am.Ran, "cut short: not a result")
	assert.False(t, am.Merged.IsZero(), "what the look found is kept")
	assert.True(t, am.Pending())
}

// A failed check after merge of a worker's task (a role with lead:) makes its task for the lead, which hands it on: zmina's own
// machinery files no work past the lead.
func TestAfterMergeFailedForAWorkerGoesToItsLead(t *testing.T) {
	file, git := afterMergeCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")

	_, _, err := zm(t, file, "task", "after-merge", "T-1", "exit 1", "--window", "1h")
	require.NoError(t, err)

	body := string(mustRead(t, file))
	require.Contains(t, body, "  dev:\n")
	require.NoError(t, os.WriteFile(file, []byte(strings.Replace(body, "  dev:\n", "  dev:\n    lead: designer\n", 1)), 0o600))

	first := afterMergeTask(t, file, "T-1")
	git(repo, "merge", "-q", "--no-ff", "-m", "merge", first.Branch)

	now := time.Now()
	afterMergeBeatAt(t, file, now)

	line := afterMergeBeatAt(t, file, now.Add(61*time.Minute))
	assert.Contains(t, line, "T-2 for designer")

	follow := afterMergeTask(t, file, "T-2")
	assert.Equal(t, "designer", follow.Role)
	assert.Contains(t, follow.Asked, "(This is work for dev, which works under you: hand it on with zmina task new dev, or do it "+
		"yourself.)")
}

// A task file that does not read may hold a check after merge: the deploy is marked all the same and names the file, and the
// beat's pass names it once in its lines. A ledger that reads whole adds no line to either.
func TestAfterMergeSaysWhatItDidNotRead(t *testing.T) {
	file, _ := afterMergeCrew(t)

	_, _, err := zm(t, file, "task", "after-merge", "T-1", "test -f fix", "--deploy", "web")
	require.NoError(t, err)

	out, _, err := zm(t, file, "task", "deployed", "web")
	require.NoError(t, err)
	assert.NotContains(t, out, "not read")
	assert.NotContains(t, afterMergeBeatAt(t, file, time.Now()), "not read")

	damageTask(t, file, "T-5")

	out, _, err = zm(t, file, "task", "deployed", "web")
	require.NoError(t, err, "the deploy happened")
	assert.Contains(t, out, "deployed web at ")
	assert.Contains(t, out, "not read, so their checks after merge are not in this deploy: task T-5.json\n")

	line := afterMergeBeatAt(t, file, time.Now())
	assert.Equal(t, 1, strings.Count(line, "after merge: not read, their checks not looked at: task T-5.json"), line)
}
