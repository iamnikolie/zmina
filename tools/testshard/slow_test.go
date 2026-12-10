//go:build slow

// The tests that run a real go (go test, go build) or end process groups in real seconds: a loaded machine moves what they
// wait for. They run in make test and make test-slow, not in the fast gate (see AGENTS.md, the slow tag).
//
// Each waits on the condition it needs (a pid file, the run's end), never on a stretch of time, and a run that ends before
// it got there fails the test at once with what it printed. The deadline is a clock the test ends itself (withTimeout).
// The go commands never fetch a toolchain (GOTOOLCHAIN=local), and a test starts its go only once the toolchain is whole
// (goWhole).

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

var (
	wholeMu sync.Mutex
	whole   bool
)

// goWhole waits until the go toolchain the nested go commands use lists its whole standard library. A toolchain still
// being unpacked (right after a bump, or while another run fetches it) fails every go command in it with "cannot find
// package" for a while: the test would fail on that, not on what it proves. Whole, it stays whole.
func goWhole(t *testing.T) {
	t.Helper()

	wholeMu.Lock()
	defer wholeMu.Unlock()

	if whole {
		return
	}

	for deadline := time.Now().Add(2 * time.Minute); ; time.Sleep(time.Second) {
		c := exec.Command("go", "list", "std")
		c.Dir = os.TempDir()
		c.Env = append(os.Environ(), "GOTOOLCHAIN=local", "GOFLAGS=", "GOWORK=off")

		out, err := c.CombinedOutput()
		if err == nil {
			whole = true
			return
		}

		if time.Now().After(deadline) {
			t.Fatalf("the go toolchain is not whole 2 minutes on: %v\n%s", err, out)
		}
	}
}

// The whole tool on a small module: the split package's tests run in three processes beside the rest, a failed test
// fails the run and is printed, the weights are recorded.
func TestRunOnAModule(t *testing.T) {
	goWhole(t)

	dir := t.TempDir()
	write := func(name, body string) {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644))
	}

	write("go.mod", "module example.com/m\n\ngo 1.24\n")
	write("s/s_test.go", `package s

import (
	"os"
	"testing"
)

func TestA(t *testing.T) {}
func TestB(t *testing.T) {}
func TestC(t *testing.T) { t.Run("sub", func(t *testing.T) {}) }
func TestD(t *testing.T) {
	if os.Getenv("FAIL_D") != "" {
		t.Log("D was told to fail")
		t.Fail()
	}
}
func TestE(t *testing.T) {}
func BenchmarkF(b *testing.B) {}
`)
	write("o/o_test.go", "package o\n\nimport \"testing\"\n\nfunc TestO(t *testing.T) {}\n")

	tool := func(env ...string) (string, int) {
		c := toolIn(dir, env, "-split", "./s=3", "-record", filepath.Join(dir, "w"), "--", "-count=1", "./...")
		out, err := c.CombinedOutput()

		return string(out), exitCode(err)
	}

	out, code := tool()
	require.Equal(t, 0, code, out)
	assert.Contains(t, out, "testshard: example.com/m/s: 5 tests listed, 5 ran in 3 shards")
	assert.Contains(t, out, "testshard: shard 3/3: 1 tests")
	assert.Regexp(t, `ok\s+example.com/m/o`, out)

	w, err := readWeights(filepath.Join(dir, "w"))
	require.NoError(t, err)
	assert.Empty(t, w, "no test took a second")

	out, code = tool("FAIL_D=1")
	assert.Equal(t, 1, code, out)
	assert.Contains(t, out, "D was told to fail")
	assert.Contains(t, out, "--- FAIL: TestD")
	assert.NotContains(t, out, "=== RUN   TestA", "a passed test's output is not printed")
}

// TestHelperProcess is the tool for TestRunOnAModule: this test binary run again with its arguments after --.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("TESTSHARD_HELPER") == "" {
		return
	}

	args := os.Args
	for i, a := range args {
		if a == "--" {
			args = args[i+1:]
			break
		}
	}

	if f := os.Getenv("TESTSHARD_PID"); f != "" {
		if err := os.WriteFile(f, fmt.Appendf(nil, "%d\n", os.Getpid()), 0o644); err != nil {
			panic(err)
		}
	}

	os.Exit(run(args, os.Stdout, os.Stderr))
}

// module writes a module example.com/m of the files given to a new directory and returns it.
func module(t *testing.T, files map[string]string) string {
	t.Helper()

	dir := t.TempDir()
	files["go.mod"] = "module example.com/m\n\ngo 1.24\n"

	for name, body := range files {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644))
	}

	return dir
}

// toolIn is the tool run in dir with the arguments: this test binary again (TestHelperProcess), its environment and env.
func toolIn(dir string, env []string, args ...string) *exec.Cmd {
	c := exec.Command(os.Args[0], "-test.run=^TestHelperProcess$")
	c.Dir = dir
	c.Env = append(os.Environ(), append(env, "TESTSHARD_HELPER=1", "GOFLAGS=-mod=mod", "GOTOOLCHAIN=local")...)
	c.Args = append(append(c.Args, "--"), args...)

	return c
}

// A package that only a -tags tag takes in is tested, among the rest or as the split one: the packages are listed with
// go test's build flags, so its failing test fails the run.
func TestRunWithATagTestsThePackagesOnlyTheTagTakesIn(t *testing.T) {
	goWhole(t)

	dir := module(t, map[string]string{
		"s/s_test.go": "package s\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\nfunc TestB(t *testing.T) {}\n",
		"tagged/tagged_test.go": "//go:build sometag\n\npackage tagged\n\nimport \"testing\"\n\n" +
			"func TestTagged(t *testing.T) { t.Fatal(\"the tagged package ran\") }\nfunc TestOther(t *testing.T) {}\n",
	})

	out, err := toolIn(dir, nil, "-split", "./s=2", "--", "-count=1", "-tags=sometag", "./...").CombinedOutput()
	assert.Equal(t, 1, exitCode(err), "%s", out)
	assert.Contains(t, string(out), "the tagged package ran")
	assert.Contains(t, string(out), "testshard: example.com/m/s: 2 tests listed, 2 ran in 2 shards")

	out, err = toolIn(dir, nil, "-split", "./tagged=2", "--", "-count=1", "-tags=sometag", "./...").CombinedOutput()
	assert.Equal(t, 1, exitCode(err), "%s", out)
	assert.Contains(t, string(out), "the tagged package ran")
	assert.Contains(t, string(out), "testshard: example.com/m/tagged: 2 tests listed, 2 ran in 2 shards")
}

// stubborn is a package whose TestStubborn ignores the signals that end a run, writes its pid and its parent's (the go
// test that runs it) to the file $PIDS names, and sleeps a minute.
var stubborn = map[string]string{
	"s/s_test.go": `package s

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"testing"
	"time"
)

func TestStubborn(t *testing.T) {
	signal.Ignore(syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT)

	pids := os.Getenv("PIDS")
	if err := os.WriteFile(pids+".new", []byte(fmt.Sprintf("%d %d", os.Getpid(), os.Getppid())), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.Rename(pids+".new", pids); err != nil {
		t.Fatal(err)
	}

	time.Sleep(time.Minute)
}

func TestQuick(t *testing.T) {}
`,
	"o/o_test.go": "package o\n\nimport \"testing\"\n\nfunc TestO(t *testing.T) {}\n",
}

// stubbornPIDs waits for the file TestStubborn writes and returns the pids in it: the test binary's and its go test's.
// A run that ends first fails the test at once, with what it said.
func stubbornPIDs(t *testing.T, file string, ended <-chan struct{}, said func() string) []int {
	t.Helper()

	for {
		if b, err := os.ReadFile(file); err == nil {
			var test, goTest int

			_, err := fmt.Sscan(string(b), &test, &goTest)
			require.NoError(t, err, "%s", b)

			return []int{test, goTest}
		}

		select {
		case <-ended:
			require.FailNow(t, "the run ended before TestStubborn started", "it said:\n%s", said())
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// reaped is how long a process killed has to be gone: its parent is gone too, so init reaps it, and until it has a
// killed process still answers kill(pid, 0). The processes the tests start run a minute: one gone in this time was
// killed.
const reaped = 10 * time.Second

// assertGone holds that none of the pids runs; one that does is killed, so the test leaves nothing behind.
func assertGone(t *testing.T, pids []int, why string) {
	t.Helper()

	for _, pid := range pids {
		if !goneWithin(pid, reaped) {
			assert.Fail(t, "a process of the run outlived it", "pid %d still runs when %s", pid, why)
			_ = unix.Kill(pid, unix.SIGKILL)
		}
	}
}

// goneWithin says whether pid is gone, waiting for that up to within.
func goneWithin(pid int, within time.Duration) bool {
	for end := time.Now().Add(within); ; time.Sleep(20 * time.Millisecond) {
		if errors.Is(unix.Kill(pid, 0), unix.ESRCH) {
			return true
		}

		if time.Now().After(end) {
			return false
		}
	}
}

// A signal that ends the run ends every process it started, go test and its test binary alike, before the tool returns:
// a test binary that ignores the signal is killed, and so outlives neither the tool nor the test turn it holds.
func TestASignalEndsTheRunsProcessesBeforeItReturns(t *testing.T) {
	goWhole(t)

	dir := module(t, stubborn)
	pidFile := filepath.Join(dir, "pids")

	c := toolIn(dir, []string{"PIDS=" + pidFile}, "-split", "./s=2", "--", "-count=1", "./...")

	var out lockedBuffer

	c.Stdout, c.Stderr = &out, &out
	require.NoError(t, c.Start())

	ended := make(chan struct{})

	var code int

	go func() { code = exitCode(c.Wait()); close(ended) }()

	pids := stubbornPIDs(t, pidFile, ended, out.String)
	require.NoError(t, c.Process.Signal(unix.SIGINT))

	select {
	case <-ended:
	case <-time.After(time.Minute):
		_ = c.Process.Kill()
		<-ended
		assertGone(t, pids, "the tool was killed")
		require.FailNow(t, "the tool did not end a minute after SIGINT", "%s", out.String())
	}

	assertGone(t, pids, "the tool returned")
	assert.NotEqual(t, 0, code, "%s", out.String())
}

// The run's deadline ends its processes the same way: none of them is left when the tool returns. The deadline falls
// once TestStubborn runs, by the test's own clock (withTimeout): a deadline of seconds would fall in the build of the
// tests, or before the go commands started, on a loaded machine.
func TestTheDeadlineEndsTheRunsProcessesBeforeItReturns(t *testing.T) {
	goWhole(t)

	dir := module(t, stubborn)
	pidFile := filepath.Join(dir, "pids")

	t.Chdir(dir)
	t.Setenv("PIDS", pidFile)
	t.Setenv("GOFLAGS", "-mod=mod")
	t.Setenv("GOTOOLCHAIN", "local")

	defer func(d func([]string) time.Duration, w func(context.Context, time.Duration) (context.Context, context.CancelFunc),
		ctx context.Context) {
		deadline, withTimeout, runCtx = d, w, ctx
	}(deadline, withTimeout, runCtx)

	fall := make(chan context.CancelCauseFunc, 1)

	deadline = func([]string) time.Duration { return time.Hour }
	withTimeout = func(parent context.Context, _ time.Duration) (context.Context, context.CancelFunc) {
		ctx, cancel := context.WithCancelCause(parent)
		fall <- cancel

		return ctx, func() { cancel(nil) }
	}

	// run writes from the rest's copy goroutine and from the shards at once: the buffer takes one write at a time.
	var out lockedBuffer

	ended := make(chan struct{})

	var code int

	go func() { code = run([]string{"-split", "./s=2", "--", "-count=1", "./..."}, &out, &out); close(ended) }()

	pids := stubbornPIDs(t, pidFile, ended, out.String)

	(<-fall)(context.DeadlineExceeded)

	select {
	case <-ended:
	case <-time.After(time.Minute):
		assertGone(t, pids, "the tool did not end a minute after the deadline")
		require.FailNow(t, "the tool did not end a minute after its deadline", "%s", out.String())
	}

	assertGone(t, pids, "the tool returned")
	assert.NotEqual(t, 0, code, "%s", out.String())
}

// lockedBuffer is a bytes.Buffer that more goroutines may write and read.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

// A run dir moved to a commit whose fixture changed, to the same size, fails the run: go keeps a test result while each
// file the test read has the mtime and size it had, and git writes the changed file anew, so the run is never a pass
// cached at the other commit. The second run at a commit is cached, so the cache is in play. No file time is set but
// as git would have set it, the checkout long enough ago for go to keep a result (it keeps none for a file under 2 s old).
func TestAChangedFixtureIsNeverACachedPass(t *testing.T) {
	goWhole(t)

	const pass, fail = "fixture-00034616\n", "fixture-00042917\n"

	reads := func(pkg string) string {
		return "package " + pkg + `

import (
	"os"
	"testing"
)

func TestFixture(t *testing.T) {
	b, err := os.ReadFile("../fixture.txt")
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "` + strings.TrimSuffix(pass, "\n") + `\n" {
		t.Fatalf("fixture is %q", b)
	}
}
`
	}

	repo := module(t, map[string]string{"s/s_test.go": reads("s"), "o/o_test.go": reads("o"), "fixture.txt": pass})
	git := func(dir string, args ...string) string {
		t.Helper()

		c := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=alex", "-c", "user.email=alex@acme.test",
			"-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
		c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		out, err := c.CombinedOutput()
		require.NoError(t, err, "git %v: %s", args, out)

		return strings.TrimSpace(string(out))
	}

	git(repo, "init", "-q")
	git(repo, "add", "-A")
	git(repo, "commit", "-q", "-m", "a")
	a := git(repo, "rev-parse", "HEAD")

	require.NoError(t, os.WriteFile(filepath.Join(repo, "fixture.txt"), []byte(fail), 0o644))
	git(repo, "commit", "-q", "-am", "b")
	b := git(repo, "rev-parse", "HEAD")

	wd := filepath.Join(t.TempDir(), "run")

	// checkout moves wd to sha and dates what git wrote (each file or dir changed since it began) ago before now.
	checkout := func(sha string, ago time.Duration) {
		t.Helper()

		began := time.Now().Add(-time.Second)
		if _, err := os.Stat(wd); err != nil {
			git(repo, "worktree", "add", "-q", "--detach", wd, sha)
		} else {
			git(wd, "checkout", "-q", "--detach", sha)
		}

		at := time.Now().Add(-ago)
		require.NoError(t, filepath.WalkDir(wd, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.Name() == ".git" {
				return err
			}

			if fi, err := d.Info(); err != nil || fi.ModTime().Before(began) {
				return err
			}

			return os.Chtimes(path, at, at)
		}))
	}

	tool := func() (string, int) {
		out, err := toolIn(wd, nil, "-split", "./s=1", "--", "-timeout=5m", "./...").CombinedOutput()

		return string(out), exitCode(err)
	}

	cached := regexp.MustCompile(`ok\s+example.com/m/[so]\s+\(cached\)`)

	checkout(a, 3*time.Hour)

	out, code := tool()
	require.Equal(t, 0, code, out)

	out, code = tool()
	require.Equal(t, 0, code, out)
	assert.Len(t, cached.FindAllString(out, -1), 2, "the second run at a commit is cached:\n%s", out)

	checkout(b, 2*time.Hour)

	out, code = tool()
	assert.Equal(t, 1, code, out)
	assert.Empty(t, cached.FindAllString(out, -1), "a changed fixture is not a cached pass:\n%s", out)
	assert.Contains(t, out, "--- FAIL: TestFixture", "the split package ran and failed")
	assert.Regexp(t, `FAIL\s+example.com/m/o`, out, "the rest ran and failed")

	checkout(a, time.Hour)

	out, code = tool()
	assert.Equal(t, 0, code, out)
}

// testshard killed under testturn, before it can end its go commands, leaves their process groups to testturn: none of
// them outlives testturn, nor the test turn it holds.
func TestTheGroupsOfAKilledRunAreEndedByTestturn(t *testing.T) {
	goWhole(t)

	dir := module(t, stubborn)
	pidFile, selfFile := filepath.Join(dir, "pids"), filepath.Join(dir, "self")

	testturn := filepath.Join(t.TempDir(), "testturn")
	build := exec.Command("go", "build", "-o", testturn, "../testturn")
	build.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	built, err := build.CombinedOutput()
	require.NoError(t, err, "%s", built)

	// The environment without a turn passed down (the one this suite may run under is not this run's) and without CI,
	// under which testturn takes no turn.
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return strings.HasPrefix(name, "ZMINA_TEST_") || name == "CI"
	})

	c := exec.Command(testturn, os.Args[0], "-test.run=^TestHelperProcess$", "--", "-split", "./s=2", "--",
		"-count=1", "./...")
	c.Dir = dir
	c.Env = append(env, "TESTSHARD_HELPER=1", "GOFLAGS=-mod=mod", "GOTOOLCHAIN=local", "PIDS="+pidFile,
		"TESTSHARD_PID="+selfFile,
		"ZMINA_TEST_LOCK="+filepath.Join(dir, "turn"), "ZMINA_TEST_WAIT=10s")

	// A file, not a pipe: Wait would wait for every process that holds a pipe's end, the ones left running too.
	out, err := os.Create(filepath.Join(dir, "out"))
	require.NoError(t, err)

	defer func() { _ = out.Close() }()

	said := func() string {
		b, _ := os.ReadFile(out.Name())
		return string(b)
	}

	c.Stdout, c.Stderr = out, out
	require.NoError(t, c.Start())

	ended := make(chan struct{})

	go func() { _ = c.Wait(); close(ended) }()

	pids := stubbornPIDs(t, pidFile, ended, said)

	b, err := os.ReadFile(selfFile)
	require.NoError(t, err)

	var self int

	_, err = fmt.Sscan(string(b), &self)
	require.NoError(t, err, "%s", b)
	require.NoError(t, unix.Kill(self, unix.SIGKILL))

	select {
	case <-ended:
	case <-time.After(time.Minute):
		_ = c.Process.Kill()
		<-ended
		assertGone(t, pids, "testturn was killed")
		require.FailNow(t, "testturn did not end a minute after testshard was killed", "%s", said())
	}

	// The guard sent its group SIGKILL before its end let testturn give the turn back: by then no process of the group
	// runs any more, and its parent, init now, reaps it at once.
	for _, pid := range pids {
		waitGone(t, pid)
	}
}

// waitGone waits for pid to be gone, reaped by whoever its parent is now (reaped is how long): TestStubborn and the
// sleeps the tests start run a minute, so one gone in that time was killed.
func waitGone(t *testing.T, pid int) {
	t.Helper()

	if !goneWithin(pid, reaped) {
		_ = unix.Kill(pid, unix.SIGKILL)
		require.FailNow(t, "a process of the guard's group outlived the testshard that started it", "pid %d", pid)
	}
}

// testshard gone while go runs leaves no process of the group running: the kernel closes testshard's end of the pipe
// however it dies, and the guard reads that end. No id of a group is kept anywhere to go stale. (The guard that finds
// testshard gone before it starts go is TestAGuardStartsNothingWhenTestshardIsAlreadyGone.)
func TestAGuardEndsItsGroupWhenTestshardIsGone(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")

	c, w := startGuard(t, nil, `sleep 60 & echo $! >"$0"; wait`, pidFile)
	require.NoError(t, c.Start())
	require.NoError(t, c.ExtraFiles[0].Close())

	ended := make(chan struct{})

	go func() { _ = c.Wait(); close(ended) }()

	var sleep int

	for {
		if b, err := os.ReadFile(pidFile); err == nil && strings.HasSuffix(string(b), "\n") {
			_, err := fmt.Sscan(string(b), &sleep)
			require.NoError(t, err)

			break
		}

		select {
		case <-ended:
			require.FailNow(t, "the guard ended before its command ran")
		case <-time.After(20 * time.Millisecond):
		}
	}

	require.NoError(t, w.Close())

	select {
	case <-ended:
	case <-time.After(30 * time.Second):
		_ = c.Process.Kill()
		require.FailNow(t, "the guard did not end 30 s after testshard was gone")
	}

	waitGone(t, sleep)
}
