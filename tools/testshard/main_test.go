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

// TestMain runs this test binary as a go command's guard when testshard, run in this process, starts it as its own
// executable; else the tests.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == guardArg {
		os.Exit(guard(os.Args[2:]))
	}

	os.Exit(m.Run())
}

func TestAssignGivesEveryNameToOneShard(t *testing.T) {
	var names []string
	for i := range 100 {
		names = append(names, fmt.Sprintf("Test%03d", i))
	}

	weights := map[string]float64{"Test007": 30, "Test042": 20, "Test099": 12}
	shards := assign(names, weights, 3)
	require.Len(t, shards, 3)

	var all []string

	loads := make([]float64, 3)

	for i, s := range shards {
		all = append(all, s...)

		for _, n := range s {
			if w, ok := weights[n]; ok {
				loads[i] += w
			} else {
				loads[i] += unnamed
			}
		}
	}

	slices.Sort(all)
	assert.Equal(t, names, all, "each name in exactly one shard")

	// 30, 20+..., 12+...: the heavy three go to three shards and the light ones even them out.
	for i := range shards {
		assert.InDelta(t, (30+20+12+97*unnamed)/3, loads[i], 10.5, "shard %d is balanced: %v", i+1, loads)
	}

	reversed := slices.Clone(names)
	slices.Reverse(reversed)
	assert.Equal(t, shards, assign(reversed, weights, 3), "the split does not depend on the list's order")
}

func TestAssignMoreShardsThanNames(t *testing.T) {
	shards := assign([]string{"TestA"}, nil, 3)
	assert.Equal(t, [][]string{{"TestA"}, nil, nil}, shards)
}

func TestRunPatternMatchesExactlyItsNames(t *testing.T) {
	re := regexp.MustCompile(runPattern([]string{"TestA", "TestA_B", "ExampleX"}))

	for _, n := range []string{"TestA", "TestA_B", "ExampleX"} {
		assert.True(t, re.MatchString(n), n)
	}

	for _, n := range []string{"TestAB", "TestA_", "XTestA", "TestA_BC", "Example"} {
		assert.False(t, re.MatchString(n), n)
	}
}

func TestParse(t *testing.T) {
	var errb bytes.Buffer

	o, err := parse([]string{"-split", "./cmd=3", "-weights", "w", "--", "-race", "-timeout=25m", "./..."}, &errb)
	require.NoError(t, err)
	assert.Equal(t, options{pkg: "./cmd", shards: 3, weights: "w", flags: []string{"-race", "-timeout=25m"},
		pkgs: []string{"./..."}}, o)

	for args, want := range map[string]string{
		"-split ./cmd -- ./...":            "want <package>=<shards>",
		"-split ./cmd=0 -- ./...":          "want <package>=<shards>",
		"-split ./cmd=3 -- -timeout 25m .": "write it as -timeout=<value>",
		"-split ./cmd=3 -- -run=X ./...":   "-run is testshard's own",
		"-split ./cmd=3 -- -json ./...":    "-json is testshard's own",
		"-split ./cmd=3 -- -race":          "no packages",
	} {
		_, err := parse(strings.Fields(args), &errb)
		assert.ErrorContains(t, err, want, args)
	}
}

func TestReadEndsTopLevelTestsOnly(t *testing.T) {
	var r shardRun

	r.results, r.output = map[string]result{}, map[string][]string{}
	r.read(strings.NewReader(strings.Join([]string{
		`{"Action":"run","Package":"p","Test":"TestA"}`,
		`{"Action":"output","Package":"p","Test":"TestA","Output":"=== RUN   TestA\n"}`,
		`{"Action":"output","Package":"p","Test":"TestA/sub","Output":"in a subtest\n"}`,
		`{"Action":"fail","Package":"p","Test":"TestA/sub","Elapsed":0.5}`,
		`{"Action":"fail","Package":"p","Test":"TestA","Elapsed":1.5}`,
		`{"Action":"skip","Package":"p","Test":"TestB","Elapsed":0}`,
		`{"Action":"output","Package":"p","Output":"FAIL\tp\t2.0s\n"}`,
		`not json`,
	}, "\n")))

	assert.Equal(t, map[string]result{"TestA": {action: "fail", elapsed: 1.5}, "TestB": {action: "skip"}}, r.results)
	assert.Equal(t, []string{"=== RUN   TestA\n", "in a subtest\n"}, r.output["TestA"])
	assert.Equal(t, []string{"FAIL\tp\t2.0s\n", "not json\n"}, r.pkgOut)
}

func ran(names ...string) shardRun {
	r := shardRun{names: names, results: map[string]result{}}
	for _, n := range names {
		r.results[n] = result{action: "pass", elapsed: 1}
	}

	return r
}

func TestCheckHoldsTheShardsToTheList(t *testing.T) {
	names := []string{"TestA", "TestB", "TestC"}
	shards := [][]string{{"TestA"}, {"TestB", "TestC"}}

	got, err := check(names, shards, []shardRun{ran("TestA"), ran("TestB", "TestC")})
	require.NoError(t, err)
	assert.Len(t, got, 3)
	assert.Equal(t, 2, got["TestC"].shard)

	_, err = check(names, shards, []shardRun{ran("TestA"), ran("TestB")})
	assert.EqualError(t, err, "the split is not complete: 1 ran in no shard: TestC")

	_, err = check(names, shards, []shardRun{ran("TestA", "TestB"), ran("TestB", "TestC")})
	assert.EqualError(t, err, "the split is not complete: 1 ran in two shards: TestB")

	_, err = check(names, shards, []shardRun{ran("TestA", "TestD"), ran("TestB", "TestC")})
	assert.EqualError(t, err, "the split is not complete: 1 ran but were not listed: TestD")

	_, err = check(names, [][]string{{"TestA"}, {"TestB"}}, []shardRun{ran("TestA"), ran("TestB", "TestC")})
	assert.EqualError(t, err, "the split is not complete: 3 tests listed, 2 given to the shards")
}

// A shard that leaves out a test fails the run, though every test it ran passed.
func TestATestNoShardRanFailsTheRun(t *testing.T) {
	defer func(l func([]string, string) ([]string, []byte, error), r func([]string, string, []string) shardRun) {
		lister, shardRunner = l, r
	}(lister, shardRunner)

	lister = func([]string, string) ([]string, []byte, error) {
		return []string{"TestA", "TestB", "TestC", "TestD"}, nil, nil
	}

	drop := ""
	shardRunner = func(_ []string, _ string, names []string) shardRun {
		return ran(slices.DeleteFunc(slices.Clone(names), func(n string) bool { return n == drop })...)
	}

	var out, errb bytes.Buffer

	code, _ := runShards(options{shards: 3}, "p", nil, &out, &errb)
	assert.Equal(t, 0, code, errb.String())
	assert.Contains(t, out.String(), "testshard: p: 4 tests listed, 4 ran in 3 shards")

	drop = "TestC"
	out.Reset()

	code, _ = runShards(options{shards: 3}, "p", nil, &out, &errb)
	assert.Equal(t, 1, code)
	assert.Contains(t, out.String(), "testshard: p: 4 tests listed, 3 ran in 3 shards")
	assert.Contains(t, errb.String(), "the split is not complete: 1 ran in no shard: TestC")
}

// After the shard lines come the package's slowest tests, the slowest first, with their seconds and shard; a test that
// did not pass says so.
func TestTheSlowestTestsFollowTheShardLines(t *testing.T) {
	defer func(l func([]string, string) ([]string, []byte, error), r func([]string, string, []string) shardRun) {
		lister, shardRunner = l, r
	}(lister, shardRunner)

	var names []string
	for i := range 12 {
		names = append(names, fmt.Sprintf("Test%02d", i))
	}

	lister = func([]string, string) ([]string, []byte, error) { return names, nil, nil }
	shardRunner = func(_ []string, _ string, names []string) shardRun {
		r := ran(names...)
		for _, n := range names {
			var i int
			_, _ = fmt.Sscanf(n, "Test%d", &i)
			r.results[n] = result{action: "pass", elapsed: float64(i) / 4}
		}

		if _, ok := r.results["Test07"]; ok {
			r.results["Test07"] = result{action: "fail", elapsed: 1.75}
			r.code = 1
		}

		return r
	}

	var out, errb bytes.Buffer

	code, _ := runShards(options{shards: 2}, "p", nil, &out, &errb)
	assert.Equal(t, 1, code)

	got := out.String()
	_, tail, ok := strings.Cut(got, "testshard: p: 12 tests listed, 12 ran in 2 shards\n")
	require.True(t, ok, got)

	lines := strings.Split(strings.TrimSuffix(tail, "\n"), "\n")
	require.Len(t, lines, 11, tail)
	assert.Equal(t, "testshard: p: the 10 slowest tests:", lines[0])
	assert.Regexp(t, `^testshard: +2\.75s  Test11 \(shard [12]\)$`, lines[1])
	assert.Regexp(t, `^testshard: +1\.75s  Test07 \(shard [12], fail\)$`, lines[5])
	assert.Regexp(t, `^testshard: +0\.50s  Test02 \(shard [12]\)$`, lines[10])
	assert.NotContains(t, tail, "Test01")
}

// The whole tool on a small module: the split package's tests run in three processes beside the rest, a failed test
// fails the run and is printed, the weights are recorded.
func TestRunOnAModule(t *testing.T) {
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
		c := exec.Command(os.Args[0], "-test.run=^TestHelperProcess$")
		c.Dir = dir
		c.Env = append(os.Environ(), append(env, "TESTSHARD_HELPER=1", "GOFLAGS=-mod=mod")...)
		c.Args = append(c.Args, "--", "-split", "./s=3", "-record", filepath.Join(dir, "w"), "--", "-count=1", "./...")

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
	c.Env = append(os.Environ(), append(env, "TESTSHARD_HELPER=1", "GOFLAGS=-mod=mod")...)
	c.Args = append(append(c.Args, "--"), args...)

	return c
}

// A package that only a -tags tag takes in is tested, among the rest or as the split one: the packages are listed with
// go test's build flags, so its failing test fails the run.
func TestRunWithATagTestsThePackagesOnlyTheTagTakesIn(t *testing.T) {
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
func stubbornPIDs(t *testing.T, file string, ended <-chan struct{}) []int {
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
			require.FailNow(t, "the run ended before TestStubborn started")
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// assertGone holds that none of the pids runs; one that does is killed, so the test leaves nothing behind.
func assertGone(t *testing.T, pids []int, why string) {
	t.Helper()

	for _, pid := range pids {
		if err := unix.Kill(pid, 0); !errors.Is(err, unix.ESRCH) {
			assert.Fail(t, "a process of the run outlived it", "pid %d (%v) still runs when %s", pid, err, why)
			_ = unix.Kill(pid, unix.SIGKILL)
		}
	}
}

// A signal that ends the run ends every process it started, go test and its test binary alike, before the tool returns:
// a test binary that ignores the signal is killed, and so outlives neither the tool nor the test turn it holds.
func TestASignalEndsTheRunsProcessesBeforeItReturns(t *testing.T) {
	dir := module(t, stubborn)
	pidFile := filepath.Join(dir, "pids")

	c := toolIn(dir, []string{"PIDS=" + pidFile}, "-split", "./s=2", "--", "-count=1", "./...")

	var out bytes.Buffer

	c.Stdout, c.Stderr = &out, &out
	require.NoError(t, c.Start())

	ended := make(chan struct{})

	var code int

	go func() { code = exitCode(c.Wait()); close(ended) }()

	pids := stubbornPIDs(t, pidFile, ended)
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

// The run's deadline ends its processes the same way: none of them is left when the tool returns.
func TestTheDeadlineEndsTheRunsProcessesBeforeItReturns(t *testing.T) {
	dir := module(t, stubborn)
	pidFile := filepath.Join(dir, "pids")

	t.Chdir(dir)
	t.Setenv("PIDS", pidFile)
	t.Setenv("GOFLAGS", "-mod=mod")

	// The test binaries built first, so the deadline falls while the tests run, not in their build.
	warm, err := exec.Command("go", "test", "-count=1", "-run=^$", "./...").CombinedOutput()
	require.NoError(t, err, "%s", warm)

	defer func(d func([]string) time.Duration, ctx context.Context) { deadline, runCtx = d, ctx }(deadline, runCtx)

	deadline = func([]string) time.Duration { return 5 * time.Second }

	// run writes from the rest's copy goroutine and from the shards at once: the buffer takes one write at a time.
	var out lockedBuffer

	ended := make(chan struct{})

	var code int

	go func() { code = run([]string{"-split", "./s=2", "--", "-count=1", "./..."}, &out, &out); close(ended) }()

	pids := stubbornPIDs(t, pidFile, ended)

	select {
	case <-ended:
	case <-time.After(time.Minute):
		assertGone(t, pids, "the tool did not end a minute after the deadline")
		require.FailNow(t, "the tool did not end a minute after its deadline")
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

// The go commands are not told the test turn's slot nor the session's ids: go keys a package's cached result on the
// variables its tests looked up, and cmd's look these up, so a second run at the same commit missed the cache.
func TestGoCommandsAreNotToldTheTurnOrTheSession(t *testing.T) {
	for _, name := range []string{"ZMINA_TEST_TURN", "ZMINA_ROLE", "CLAUDE_CODE_SESSION_ID", "CLAUDECODE", "TMUX",
		"TMUX_PANE", "CODEX_THREAD_ID"} {
		t.Setenv(name, "x")
	}

	t.Setenv("GOFLAGS", "-mod=mod")

	c := newGoCmd("version")

	got := map[string]bool{}
	for _, kv := range c.Env {
		name, _, _ := strings.Cut(kv, "=")
		got[name] = true
	}

	for _, name := range []string{"ZMINA_TEST_TURN", "ZMINA_ROLE", "CLAUDE_CODE_SESSION_ID", "CLAUDECODE", "TMUX",
		"TMUX_PANE", "CODEX_THREAD_ID"} {
		if got[name] {
			t.Errorf("%s reaches the go command", name)
		}
	}

	for _, name := range []string{"PATH", "HOME", "GOFLAGS"} {
		if !got[name] {
			t.Errorf("%s does not reach the go command", name)
		}
	}
}

// A run dir moved to a commit whose fixture changed, to the same size, fails the run: go keeps a test result while each
// file the test read has the mtime and size it had, and git writes the changed file anew, so the run is never a pass
// cached at the other commit. The second run at a commit is cached, so the cache is in play. No file time is set but
// as git would have set it, the checkout long enough ago for go to keep a result (it keeps none for a file under 2 s old).
func TestAChangedFixtureIsNeverACachedPass(t *testing.T) {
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
	dir := module(t, stubborn)
	pidFile, selfFile := filepath.Join(dir, "pids"), filepath.Join(dir, "self")

	testturn := filepath.Join(t.TempDir(), "testturn")
	built, err := exec.Command("go", "build", "-o", testturn, "../testturn").CombinedOutput()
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
	c.Env = append(env, "TESTSHARD_HELPER=1", "GOFLAGS=-mod=mod", "PIDS="+pidFile, "TESTSHARD_PID="+selfFile,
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

	pids := stubbornPIDs(t, pidFile, ended)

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

// startGuard starts this test binary as a guard of sh running script, in a process group of its own, the pipe's read
// end on its fd 3; the write end returned stands for testshard. The guard is killed at the end of the test.
func startGuard(t *testing.T, env []string, script string, args ...string) (*exec.Cmd, *os.File) {
	t.Helper()

	r, w, err := os.Pipe()
	require.NoError(t, err)

	c := exec.Command(os.Args[0], append([]string{guardArg, "sh", "-c", script}, args...)...)
	c.Env = append(slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(kv, "ZMINA_TEST_GROUPS=")
	}), env...)
	c.ExtraFiles = []*os.File{r}
	c.SysProcAttr = &unix.SysProcAttr{Setpgid: true}

	t.Cleanup(func() { _ = w.Close() })

	return c, w
}

// waitGone waits up to 2 s for pid to be gone, reaped by whoever its parent is now: TestStubborn and the sleeps the
// tests start run a minute, so one gone in that time was killed.
func waitGone(t *testing.T, pid int) {
	t.Helper()

	for end := time.Now().Add(2 * time.Second); !errors.Is(unix.Kill(pid, 0), unix.ESRCH); {
		if time.Now().After(end) {
			_ = unix.Kill(pid, unix.SIGKILL)
			require.FailNow(t, "a process of the guard's group outlived the testshard that started it", "pid %d", pid)
		}

		time.Sleep(20 * time.Millisecond)
	}
}

// testshard gone at any moment after it started a guard, before the guard started go or while go runs, leaves no
// process of the group running: the kernel closes testshard's end of the pipe however it dies, and the guard reads
// that end. No id of a group is kept anywhere to go stale.
func TestAGuardEndsItsGroupWhenTestshardIsGone(t *testing.T) {
	t.Run("before the command started", func(t *testing.T) {
		pidFile := filepath.Join(t.TempDir(), "pid")

		c, w := startGuard(t, nil, `echo $$ >"$0"; exec sleep 60`, pidFile)
		require.NoError(t, w.Close())
		require.NoError(t, c.Start())

		err := c.Wait()
		_ = c.ExtraFiles[0].Close()

		assert.Equal(t, 1, exitCode(err))
		assert.NoFileExists(t, pidFile, "the guard started its command with testshard gone")
	})

	t.Run("while the command runs", func(t *testing.T) {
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
		case <-time.After(10 * time.Second):
			_ = c.Process.Kill()
			require.FailNow(t, "the guard did not end 10 s after testshard was gone")
		}

		waitGone(t, sleep)
	})
}

// Under testturn, a guard does not start its command once testturn waits for the guards to end and gives the turn
// back: what it would start would outlive the turn.
func TestAGuardStartsNothingOnceTestturnGivesTheTurnBack(t *testing.T) {
	dir := t.TempDir()
	guards, pidFile := filepath.Join(dir, "guards"), filepath.Join(dir, "pid")
	require.NoError(t, os.WriteFile(guards, nil, 0o600))

	f, err := os.Open(guards)
	require.NoError(t, err)

	defer func() { _ = f.Close() }()

	require.NoError(t, unix.Flock(int(f.Fd()), unix.LOCK_EX))

	c, _ := startGuard(t, []string{"ZMINA_TEST_GROUPS=" + guards}, `echo $$ >"$0"`, pidFile)

	out, err := c.CombinedOutput()
	assert.Equal(t, 1, exitCode(err), "%s", out)
	assert.Contains(t, string(out), "giving the turn back")
	assert.NoFileExists(t, pidFile)
}
