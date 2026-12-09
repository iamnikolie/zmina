package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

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

// testshard gone before its guard started go: the guard starts nothing, and ends 1. The kernel closes testshard's end of
// the pipe however it dies, and the guard reads that end.
func TestAGuardStartsNothingWhenTestshardIsAlreadyGone(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")

	c, w := startGuard(t, nil, `echo $$ >"$0"; exec sleep 60`, pidFile)
	require.NoError(t, w.Close())
	require.NoError(t, c.Start())

	err := c.Wait()
	_ = c.ExtraFiles[0].Close()

	assert.Equal(t, 1, exitCode(err))
	assert.NoFileExists(t, pidFile, "the guard started its command with testshard gone")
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
