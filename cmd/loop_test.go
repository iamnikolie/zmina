package cmd

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/working"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/loophost"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/iamnikolie/zmina/internal/turn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testLoopEnv is the loop's world with real git in the test's repository, and a fake make.
type testLoopEnv struct {
	*loophost.Env
	verify   error
	onVerify func()
	made     []string
	// checked is every done_check run, its command line; check is what each run gives; onCheck runs at each.
	checked []string
	check   error
	onCheck func()
}

func (e *testLoopEnv) DoneCheck(_ context.Context, _ string, s donecheck.Spec) (string, error) {
	e.checked = append(e.checked, s.Run)
	if e.onCheck != nil {
		e.onCheck()
	}

	if e.check != nil {
		return "FAIL\n", e.check
	}

	return "ok\n", nil
}

func (e *testLoopEnv) Make(_ context.Context, dir, target string) (string, error) {
	e.made = append(e.made, target)
	if target == "verify" && e.onVerify != nil {
		e.onVerify()
	}

	if target == "verify" && e.verify != nil {
		return "FAIL\n", e.verify
	}

	return "ok\n", nil
}

// loopCrewFile is a crew with a loop on its repository api, and T-1 for dev done there with a commit, its review T-2 accepting
// that head.
func loopCrewFile(t *testing.T, change string) (string, func(dir string, args ...string) string) {
	t.Helper()

	file, _ := afterMergeCrew(t)

	raw, err := os.ReadFile(file)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file, append(raw, []byte("loop: {repo: api}\n")...), 0o600))

	git := testgit.For(t)

	tk := afterMergeTask(t, file, "T-1")
	if change != "" {
		require.NoError(t, os.WriteFile(filepath.Join(tk.Worktree, "shared"), []byte(change), 0o600))
		git(tk.Worktree, "add", ".")
		git(tk.Worktree, "commit", "-q", "-m", "shared")
	}

	head := git(tk.Worktree, "rev-parse", "HEAD")
	store := cli.TaskStore(mustCrew(t, file))

	tk.State, tk.Closed = task.Done, &task.Closure{By: "dev", At: time.Now().Add(-time.Minute)}
	require.NoError(t, store.Put(tk))

	_, err = store.Add(task.Task{ID: "T-2", Role: "dispatcher", Asked: "review T-1", State: task.Done,
		Closed: &task.Closure{By: "dispatcher", At: time.Now()},
		Review: &task.Review{Of: "T-1", Round: 1, Verdict: task.VerdictAccept, Head: head}}, time.Now())
	require.NoError(t, err)

	return file, git
}

// testLoop is the crew's loop with testLoopEnv, begun an hour ago.
func testLoop(t *testing.T, file string) (*app, *testLoopEnv, *bytes.Buffer) {
	t.Helper()

	var out bytes.Buffer

	c := mustCrew(t, file)
	env := &testLoopEnv{Env: &loophost.Env{C: c, Env: os.Environ(), Tmp: t.TempDir()}}
	a := &app{App: &cli.App{Out: &out, Err: &out, CrewFile: file}}
	a.LoopNew = func(c *crew.Crew) *loop.Loop { return working.LoopWith(a.wired(), c, env) }

	// Main as the test repository has it is known green: a red gate is the task's own, as before a main checked alone.
	main := testgit.Run(t, c.LoopRepo(), "rev-parse", "--verify", "main")

	raw := `{"since": "` + time.Now().Add(-time.Hour).UTC().Format(time.RFC3339) + `", "main_green": "` + main + `"}`
	require.NoError(t, os.WriteFile(c.Layout().Loop(), []byte(raw), 0o600))

	return a, env, &out
}

func loopPass(t *testing.T, a *app) []string {
	t.Helper()

	lines, err := working.Loop(a.wired(), mustCrew(t, a.CrewFile)).Pass(context.Background())
	require.NoError(t, err)

	return lines
}

func loopEvents(t *testing.T, file string) string {
	t.Helper()

	raw, err := os.ReadFile(mustCrew(t, file).Layout().Events())
	require.NoError(t, err)

	return string(raw)
}

// A red merge sends the task back as background work: while its plan is ahead of pace it waits on the pace, not handed, and the beat
// lets it go once background work goes again.
func TestLoopSendBackWaitsForThePace(t *testing.T) {
	file, _ := loopCrewFile(t, "")
	tapSevenDay(t, mustCrew(t, file), 90, 4*24*time.Hour)

	a, env, _ := testLoop(t, file)
	env.verify = errors.New("exit 2")

	lines := loopPass(t, a)
	require.Len(t, lines, 1)
	assert.Contains(t, lines[0], "loop T-1: red, back to dev")

	back := afterMergeTask(t, file, "T-1")
	assert.Equal(t, task.Waiting, back.State)
	assert.Equal(t, task.PacedOn, back.On)
	require.NotNil(t, back.Paced)
	assert.Equal(t, task.Background, back.Paced.As, "a normal task sent back waits as background")
	assert.Contains(t, back.Paced.Why, "background work waits while claude 90%")
	assert.Nil(t, back.Delivery)

	a.wired().Beat("pace", time.Now())
	assert.Equal(t, task.Waiting, afterMergeTask(t, file, "T-1").State, "still ahead")

	tapSevenDay(t, mustCrew(t, file), 30, 4*24*time.Hour+time.Hour)
	a.wired().Beat("pace", time.Now())

	back = afterMergeTask(t, file, "T-1")
	assert.Equal(t, task.Open, back.State)
	assert.Empty(t, back.On)
	assert.Nil(t, back.Paced)
}

// damageTask writes a task file that does not load: a later review the scan cannot read.
func damageTask(t *testing.T, file, id string) string {
	t.Helper()

	path := filepath.Join(cli.TaskStore(mustCrew(t, file)).Dir, id+".json")
	require.NoError(t, os.WriteFile(path, []byte(`{"id": "`+id+`", "review": {"of": "T-1", "round": 2, "verdict": "reject"`), 0o600))

	return path
}

// Through the crew: the accepted task is merged into main with a merge commit of its title; nothing is installed, and task show
// says to install it by hand.
func TestLoopMergesThroughTheCrew(t *testing.T) {
	file, git := loopCrewFile(t, "")
	repo := filepath.Join(filepath.Dir(file), "api")
	a, env, _ := testLoop(t, file)

	lines := loopPass(t, a)
	require.Len(t, lines, 1, "%v", lines)
	assert.Contains(t, lines[0], "loop T-1: merged into main at ")
	assert.Equal(t, []string{"verify"}, env.made, "make verify on the merge, no make install")

	assert.Equal(t, "Merge Fix the login", git(repo, "log", "-1", "--format=%s", "main"))
	assert.Len(t, strings.Fields(git(repo, "rev-list", "--parents", "-n", "1", "main")), 3, "a merge commit with two parents")
	assert.FileExists(t, filepath.Join(repo, "fix"), "main's checkout has the work")

	tk := afterMergeTask(t, file, "T-1")
	require.NotNil(t, tk.Loop)
	assert.Equal(t, git(repo, "rev-parse", "main"), tk.Loop.Merge)
	require.NotNil(t, tk.Reached, "the task records where the loop's merge put its work")
	assert.Equal(t, task.ReachedMerge, tk.Reached.How)
	assert.Equal(t, tk.Loop.Merge, tk.Reached.Commit)
	assert.Equal(t, task.Done, tk.State)
	assert.Contains(t, loopEvents(t, file), `"loop-merged"`)
	assert.Empty(t, loop.ReadRecord(mustCrew(t, file).Layout().Loop()).Phase, "nothing in hand")

	require.NotEmpty(t, tk.Loop.Merge, "the loop recorded no merge")
	out, _, err := zm(t, file, "task", "show", "T-1")
	require.NoError(t, err)
	assert.Contains(t, out, "loop: merged "+tk.Loop.Merge[:10]+" into main (")
	assert.Contains(t, out, "install by hand")

	assert.Empty(t, loopPass(t, a), "taken at that head: not merged again")
}

// The merge is decided holding the ledger: a task reopened while its gate ran is not merged.
func TestLoopTaskReopenedDuringTheGateIsNotMerged(t *testing.T) {
	file, git := loopCrewFile(t, "")
	repo := filepath.Join(filepath.Dir(file), "api")
	before := git(repo, "rev-parse", "main")

	a, env, _ := testLoop(t, file)
	env.onVerify = func() {
		store := cli.TaskStore(mustCrew(t, file))
		tk, err := store.Get("T-1")
		require.NoError(t, err)
		tk.State = task.Open
		require.NoError(t, store.Put(tk))
	}

	lines := loopPass(t, a)
	assert.Equal(t, []string{"loop T-1: green, not merged: it is open, no longer done"}, lines)
	assert.Equal(t, before, git(repo, "rev-parse", "main"))
	assert.Nil(t, afterMergeTask(t, file, "T-1").Loop)
}

// A merge that conflicts with main sends the task back to dev: reopened with why, main as it was.
func TestLoopConflictReopensTheTaskForItsAuthor(t *testing.T) {
	file, git := loopCrewFile(t, "the task's")
	repo := filepath.Join(filepath.Dir(file), "api")

	require.NoError(t, os.WriteFile(filepath.Join(repo, "shared"), []byte("main's"), 0o600))
	git(repo, "add", ".")
	git(repo, "commit", "-q", "-m", "main's")
	before := git(repo, "rev-parse", "main")

	a, env, _ := testLoop(t, file)

	lines := loopPass(t, a)
	require.Len(t, lines, 1)
	assert.Contains(t, lines[0], "loop T-1: conflict, back to dev: the merge with main conflicts in shared")
	assert.Empty(t, env.made, "no make verify on a merge that did not build")
	assert.Equal(t, before, git(repo, "rev-parse", "main"))
	assert.Empty(t, git(repo, "status", "--porcelain"), "the checkout is as it was")
	assert.NotContains(t, git(repo, "worktree", "list"), "zmina-loop-", "the gate's worktree is gone")

	tk := afterMergeTask(t, file, "T-1")
	assert.Equal(t, task.Open, tk.State)
	assert.Contains(t, tk.Note, "The merge loop did not merge it: the merge with main conflicts in shared")
	assert.Equal(t, task.GateConflict, tk.Loop.Gate)

	out, _, err := zm(t, file, "task", "show", "T-1")
	require.NoError(t, err)
	assert.Contains(t, out, "loop: gate conflict at ")
}

// A red make verify sends it back the same way.
func TestLoopRedGateReopensTheTask(t *testing.T) {
	file, git := loopCrewFile(t, "")
	repo := filepath.Join(filepath.Dir(file), "api")
	before := git(repo, "rev-parse", "main")

	a, env, _ := testLoop(t, file)
	env.verify = &loop.Failed{Err: errors.New("exit 2"), Lines: "--- FAIL: TestOne (0.01s)\n    one_test.go:3: want 1\nFAIL\tacme/one\t0.1s"}

	lines := loopPass(t, a)
	require.Len(t, lines, 1)
	assert.Contains(t, lines[0], "loop T-1: red, back to dev")
	assert.Equal(t, before, git(repo, "rev-parse", "main"))

	back := afterMergeTask(t, file, "T-1")
	assert.Equal(t, task.Open, back.State)
	assert.Contains(t, back.Note, "make verify on the merge with main failed: exit 2")
	assert.Contains(t, back.Note, "\nWhat failed:\n--- FAIL: TestOne (0.01s)\n    one_test.go:3: want 1\nFAIL\tacme/one\t0.1s")
	assert.Contains(t, loopEvents(t, file), `"event":"loop-reopened","task":"T-1","by":"ticker","detail":"The merge loop did not merge `+
		`it: make verify on the merge with main failed: exit 2: FAIL. Make it merge with local main and pass make verify, then close it again."}`,
		"the loop's event keeps the one line")
}

// make verify that fails says what failed from its whole output: the failing tests' lines, though the tail ends in make's own.
func TestLoopMakeSaysWhatFailed(t *testing.T) {
	machineTurn(t)

	dir := t.TempDir()
	mk := "verify:\n\t@echo '--- FAIL: TestOne (0.01s)'\n\t@echo '    one_test.go:3: want 1'\n\t@printf 'FAIL\\tacme/one\\t0.1s\\n'\n" +
		"\t@for i in $$(seq 1 60); do echo ok acme/p$$i; done\n\t@exit 1\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Makefile"), []byte(mk), 0o600))

	out, err := loophost.New(nil, os.Environ()).Make(context.Background(), dir, "verify")
	assert.NotContains(t, out, "TestOne", "the tail alone misses it")

	var failed *loop.Failed
	require.ErrorAs(t, err, &failed)
	assert.Equal(t, "exit 2", err.Error())
	assert.Equal(t, "--- FAIL: TestOne (0.01s)\n    one_test.go:3: want 1\nFAIL\tacme/one\t0.1s", failed.Lines)
}

// The ticker's step spawns a pass only when the crew has a loop and the pass has something to look at.
func TestLoopBeatSpawnsOnlyWhenDue(t *testing.T) {
	file, _ := loopCrewFile(t, "")

	var spawned int

	a := &app{App: &cli.App{Out: &bytes.Buffer{}, Err: &bytes.Buffer{}, CrewFile: file, LoopSpawn: func(*crew.Crew) error { spawned++; return nil }}}

	a.wired().Beat("loop", time.Now())
	assert.Equal(t, 1, spawned, "the first pass, to note when the loop began")

	c := mustCrew(t, file)
	require.NoError(t, os.WriteFile(c.Layout().Loop(), []byte(`{"since": "`+time.Now().Add(time.Hour).UTC().Format(time.RFC3339)+`"}`), 0o600))
	a.wired().Beat("loop", time.Now())
	assert.Equal(t, 1, spawned, "nothing accepted since")

	require.NoError(t, os.WriteFile(c.Layout().Loop(), []byte(`{"since": "`+time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)+`"}`), 0o600))
	a.wired().Beat("loop", time.Now())
	assert.Equal(t, 2, spawned, "T-1 accepted")

	// A pass that runs holds the lock: no second one.
	unlock, err := cli.TryLockFile(c.Layout().LoopLock())
	require.NoError(t, err)
	a.wired().Beat("loop", time.Now())
	unlock()
	assert.Equal(t, 2, spawned)

	// No loop in the crew file: nothing.
	off, _ := afterMergeCrew(t)
	a = &app{App: &cli.App{Out: &bytes.Buffer{}, Err: &bytes.Buffer{}, CrewFile: off, LoopSpawn: func(*crew.Crew) error { spawned++; return nil }}}
	a.wired().Beat("loop", time.Now())
	assert.Equal(t, 2, spawned)
}

// A later review that does not read may be the one that rejects: the pass takes nothing and says so once, naming the file;
// main stays where it was. Once the file reads again (here: gone), the accepted task is merged as before.
func TestLoopTakesNothingFromAPartlyReadLedger(t *testing.T) {
	file, git := loopCrewFile(t, "")
	repo := filepath.Join(filepath.Dir(file), "api")
	before := git(repo, "rev-parse", "main")
	damaged := damageTask(t, file, "T-3")

	a, env, out := testLoop(t, file)

	require.NoError(t, working.LoopPass(a.wired()))
	assert.Equal(t, 1, strings.Count(out.String(), "\n"), "one line: %s", out)
	assert.Contains(t, out.String(), "loop: nothing taken: the ledger does not all read: task T-3.json")
	assert.Equal(t, before, git(repo, "rev-parse", "main"), "nothing merged")
	assert.Empty(t, env.made, "no gate run")
	assert.Nil(t, afterMergeTask(t, file, "T-1").Loop)
	assert.NotContains(t, loopEvents(t, file), `"loop-merged"`)

	require.NoError(t, os.Remove(damaged))
	out.Reset()

	require.NoError(t, working.LoopPass(a.wired()))
	assert.Contains(t, out.String(), "loop T-1: merged into main at ")
	assert.NotContains(t, out.String(), "nothing taken")
	assert.NotEqual(t, before, git(repo, "rev-parse", "main"))
}

// The merge reads the ledger again holding it: a file that stops reading while the gate ran keeps main where it was, and the
// merge stays in hand for the next pass.
func TestLoopMergeTakesNothingFromAPartlyReadLedger(t *testing.T) {
	file, git := loopCrewFile(t, "")
	repo := filepath.Join(filepath.Dir(file), "api")
	before := git(repo, "rev-parse", "main")

	a, env, out := testLoop(t, file)
	env.onVerify = func() { damageTask(t, file, "T-3") }

	require.NoError(t, working.LoopPass(a.wired()))
	assert.Equal(t, 1, strings.Count(out.String(), "\n"), "one line: %s", out)
	assert.Contains(t, out.String(), "loop: nothing taken: the ledger does not all read: task T-3.json")
	assert.Equal(t, before, git(repo, "rev-parse", "main"), "nothing merged")
	assert.Nil(t, afterMergeTask(t, file, "T-1").Loop)
	assert.Equal(t, loop.Merging, loop.ReadRecord(mustCrew(t, file).Layout().Loop()).Phase, "the merge waits in hand")
}

// The checks write their temporary files in the machine's temp dir, the gate builds in the user's cache dir, both with their links
// resolved (macOS's /var is /private/var), the paths git and the code under test give. The gate's worktree is not in the temp dir,
// which macOS clears of what was not touched for about 3 days.
func TestLoopEnvResolvesTheTempDir(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "tmp")
	require.NoError(t, os.Symlink(real, link))
	real, err := filepath.EvalSymlinks(real)
	require.NoError(t, err)
	t.Setenv("TMPDIR", link)

	home := t.TempDir()
	homeLink := filepath.Join(t.TempDir(), "home")
	require.NoError(t, os.Symlink(home, homeLink))
	t.Setenv("HOME", homeLink)
	t.Setenv("XDG_CACHE_HOME", "")

	cacheDir, err := os.UserCacheDir()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(cacheDir, 0o700))
	cacheDir, err = filepath.EvalSymlinks(cacheDir)
	require.NoError(t, err)

	e := loophost.New(nil, []string{"HOME=/home/alex", "TMPDIR=" + link})
	assert.Equal(t, []string{"HOME=/home/alex", "TMPDIR=" + real}, e.Env, "the checks' TMPDIR stays the temp dir")

	repo := t.TempDir()
	dir, release, err := e.GateDir(repo)
	require.NoError(t, err)
	defer release()
	assert.Equal(t, filepath.Join(cacheDir, "zmina", "gate"), filepath.Dir(dir), "the gate is in the user's cache dir, links resolved")
	assert.Equal(t, filepath.Join(cacheDir, loop.GateDirName, loophost.GateName(repo)), dir)
	assert.NoDirExists(t, filepath.Join(real, loop.TempGateDirName), "nothing of the gate in the temp dir")

	// Held, the next gate gets a directory of its own in the temp dir, and takes it away.
	fresh, releaseFresh, err := e.GateDir(repo)
	require.NoError(t, err)
	assert.Equal(t, real, filepath.Dir(fresh))
	assert.DirExists(t, fresh)
	releaseFresh()
	assert.NoDirExists(t, fresh)
}

// With no user cache dir ($HOME not set), or one a folder cannot be made in, the gate is kept where it was before: in the temp dir,
// as zmina-gate/<name>.
func TestLoopGateDirFallsBackToTheTempDir(t *testing.T) {
	repo := t.TempDir()
	tmp := t.TempDir()
	realTmp, err := filepath.EvalSymlinks(tmp)
	require.NoError(t, err)

	t.Setenv("TMPDIR", tmp)
	t.Setenv("HOME", "")
	t.Setenv("XDG_CACHE_HOME", "")

	_, err = os.UserCacheDir()
	require.Error(t, err, "the case: no user cache dir")

	e := loophost.New(nil, os.Environ())
	assert.Empty(t, e.Cache)

	dir, release, err := e.GateDir(repo)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(realTmp, loop.TempGateDirName, loophost.GateName(repo)), dir)
	release()

	// A cache dir that is a file: no folder is made in it.
	file := filepath.Join(t.TempDir(), "cache")
	require.NoError(t, os.WriteFile(file, []byte("x"), 0o600))

	e = &loophost.Env{Tmp: realTmp, Cache: file}
	dir, release, err = e.GateDir(repo)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(realTmp, loop.TempGateDirName, loophost.GateName(repo)), dir)
	release()
}

// A repository's gate directory is named by its last name and 8 hex of its resolved path's hash: one path one directory (a link to
// it too), two repositories of one name two.
func TestLoopGateDirIsOnePerRepository(t *testing.T) {
	a, b := filepath.Join(t.TempDir(), "acme"), filepath.Join(t.TempDir(), "acme")
	require.NoError(t, os.MkdirAll(a, 0o700))
	require.NoError(t, os.MkdirAll(b, 0o700))

	link := filepath.Join(t.TempDir(), "to-acme")
	require.NoError(t, os.Symlink(a, link))

	assert.Regexp(t, `^acme-[0-9a-f]{8}$`, loophost.GateName(a))
	assert.Equal(t, loophost.GateName(a), loophost.GateName(a))
	assert.Equal(t, loophost.GateName(a), loophost.GateName(link))
	assert.NotEqual(t, loophost.GateName(a), loophost.GateName(b))
	assert.Regexp(t, `^repo-[0-9a-f]{8}$`, loophost.GateName("/"))
	assert.Regexp(t, `^my_repo-[0-9a-f]{8}$`, loophost.GateName("/srv/my repo"))

	e := &loophost.Env{Tmp: t.TempDir()}
	dirA, relA, err := e.GateDir(a)
	require.NoError(t, err)
	dirB, relB, err := e.GateDir(b)
	require.NoError(t, err)
	assert.NotEqual(t, dirA, dirB, "two repositories do not hold each other's directory")
	assert.Equal(t, loophost.GateName(a), filepath.Base(dirA))
	assert.Equal(t, loophost.GateName(b), filepath.Base(dirB))
	relA()
	relB()

	again, relAgain, err := e.GateDir(a)
	require.NoError(t, err)
	defer relAgain()
	assert.Equal(t, dirA, again, "released, the directory is the next gate's")
}

// The gate's worktree stays between runs: the second run, on a new base, finds it, takes away what the first left (an untracked
// file, an ignored one, a merge left undone) and builds there; nothing is made again.
func TestLoopGateReusesItsWorktree(t *testing.T) {
	git := testgit.For(t)
	repo := t.TempDir()
	write := func(dir, name, text string) {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600))
	}

	git(repo, "init", "-q", "-b", "main")
	write(repo, ".gitignore", "*.o\n")
	write(repo, "shared", "one\n")
	git(repo, "add", ".")
	git(repo, "commit", "-q", "-m", "base")
	base1 := git(repo, "rev-parse", "main")

	git(repo, "checkout", "-q", "-b", "feature-1")
	write(repo, "one", "1\n")
	git(repo, "add", ".")
	git(repo, "commit", "-q", "-m", "one")
	head1 := git(repo, "rev-parse", "HEAD")

	git(repo, "checkout", "-q", "-b", "feature-2", "main")
	write(repo, "shared", "two\n")
	git(repo, "add", ".")
	git(repo, "commit", "-q", "-m", "two")
	head2 := git(repo, "rev-parse", "HEAD")

	git(repo, "checkout", "-q", "main")
	write(repo, "shared", "main\n")
	git(repo, "commit", "-q", "-am", "main moves")
	base2 := git(repo, "rev-parse", "main")

	cache := t.TempDir()
	e := &loophost.Env{Tmp: t.TempDir(), Cache: cache, Env: append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")}

	real, err := filepath.EvalSymlinks(cache)
	require.NoError(t, err)

	dir := filepath.Join(real, loop.GateDirName, loophost.GateName(repo))
	ctx := context.Background()

	// Run one writes what a build leaves: an untracked file, an ignored one, a folder of them.
	one := loop.GateWith(ctx, e, repo, base1, head1, "Merge one", loop.Check{Name: "build", Run: func(_ context.Context, d string) (string, error) {
		assert.Equal(t, dir, d)
		write(d, "stray.txt", "x")
		write(d, "obj/main.o", "x")
		write(d, "out/deep/log", "x")

		return "", nil
	}})
	require.Equal(t, task.GateGreen, one.Gate, one.Why)
	assert.Equal(t, one.Merge, git(dir, "rev-parse", "HEAD"), "the worktree stands at the merge")
	assert.Equal(t, base1, git(dir, "rev-parse", "HEAD^1"))

	// A mark inside the worktree's own git folder: a worktree made again has none.
	admin := git(dir, "rev-parse", "--absolute-git-dir")
	write(admin, "kept", "mark")
	write(dir, "note.txt", "x") // untracked, taken away as the rest

	// A killed run's leftover: a merge half done, with a conflict.
	git(dir, "checkout", "-q", "--detach", base2)
	cmd := exec.Command("git", "-C", dir, "merge", "--no-ff", "--no-commit", head2)
	cmd.Env = e.Env
	require.Error(t, cmd.Run(), "a conflict, left undone")
	require.FileExists(t, filepath.Join(admin, "MERGE_HEAD"))

	var seen []string

	two := loop.GateWith(ctx, e, repo, base2, head1, "Merge two", loop.Check{Name: "build", Run: func(_ context.Context, d string) (string, error) {
		assert.Equal(t, dir, d)

		for _, gone := range []string{"stray.txt", "note.txt", "obj/main.o", "obj", "out/deep/log", "out"} {
			_, err := os.Lstat(filepath.Join(d, gone))
			assert.ErrorIs(t, err, os.ErrNotExist, "%s was left by an earlier run: gone", gone)
		}

		seen = append(seen, git(d, "status", "--porcelain", "--ignored"))
		assert.NoFileExists(t, filepath.Join(admin, "MERGE_HEAD"))

		return "", nil
	}})
	require.Equal(t, task.GateGreen, two.Gate, two.Why)
	assert.Equal(t, []string{""}, seen, "the merge is the only change: nothing untracked or ignored")
	assert.FileExists(t, filepath.Join(admin, "kept"), "the worktree was reset in place, not made again")
	assert.Equal(t, two.Merge, git(dir, "rev-parse", "HEAD"))
	assert.Equal(t, base2, git(dir, "rev-parse", "HEAD^1"), "built on the new base")
	assert.Equal(t, head1, git(dir, "rev-parse", "HEAD^2"))
	assert.NotEqual(t, one.Merge, two.Merge)

	// One entry for the gate in the repository's worktree list, however many runs.
	assert.Equal(t, 1, strings.Count(git(repo, "worktree", "list", "--porcelain"), "worktree "+dir+"\n"))

	// A directory that is no worktree (leftovers of an earlier zmina, a folder made by hand) is made again.
	require.NoError(t, os.RemoveAll(admin))
	write(dir, "foreign", "x")

	three := loop.GateWith(ctx, e, repo, base2, head1, "Merge three", loop.Check{})
	require.Equal(t, task.GateGreen, three.Gate, three.Why)
	assert.NoFileExists(t, filepath.Join(dir, "foreign"))
	assert.Equal(t, three.Merge, git(dir, "rev-parse", "HEAD"))
	assert.Equal(t, 1, strings.Count(git(repo, "worktree", "list", "--porcelain"), "worktree "+dir+"\n"))
}

// The gate takes the machine's test turn for the whole of make verify, waiting for it in the queue; a turn it does not get in the
// wait is the machine's fault (loop.ErrEnv), not a red gate, and nothing ran.
func TestLoopMakeThatGetsNoTurnIsTheEnvs(t *testing.T) {
	prefix := machineTurn(t)

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Makefile"), []byte("verify:\n\ttouch ran\n"), 0o600))

	holdSlot(t, prefix+".1")

	e := loophost.New(nil, os.Environ())
	e.TurnWait = 100 * time.Millisecond

	started := time.Now()
	out, err := e.Make(context.Background(), dir, "verify")

	assert.Empty(t, out)
	require.ErrorIs(t, err, loop.ErrEnv)
	require.ErrorIs(t, err, turn.ErrNoTurn)
	assert.ErrorContains(t, err, "the machine's test turn")
	assert.NoFileExists(t, filepath.Join(dir, "ran"))
	assert.Less(t, time.Since(started), 30*time.Second)
}

// Through the crew: a gate red on a main that fails make verify alone files one fix for the task's role, and sends nothing back.
func TestLoopRedMainFilesAFixThroughTheCrew(t *testing.T) {
	file, _ := loopCrewFile(t, "")
	a, env, _ := testLoop(t, file)
	env.verify = &loop.Failed{Err: errors.New("exit 2"), Lines: "--- FAIL: TestOne (0.01s)"}

	c := mustCrew(t, file)
	raw := `{"since": "` + time.Now().Add(-time.Hour).UTC().Format(time.RFC3339) + `"}`
	require.NoError(t, os.WriteFile(c.Layout().Loop(), []byte(raw), 0o600))

	lines := loopPass(t, a)
	require.Len(t, lines, 1)
	assert.Contains(t, lines[0], "fails alone")

	assert.Equal(t, task.Done, afterMergeTask(t, file, "T-1").State, "not sent back")

	fix := afterMergeTask(t, file, "T-3")
	assert.Equal(t, "Main fails make verify on this machine: TestOne", fix.Title)
	assert.Equal(t, "dev", fix.Role)
	assert.Equal(t, task.Urgent, fix.Class)
	assert.Contains(t, loopEvents(t, file), `"event":"loop-main-red"`)

	loopPass(t, a)
	_, err := os.Stat(filepath.Join(c.Layout().Tasks(), "T-4.json"))
	assert.True(t, os.IsNotExist(err), "filed once")
}
