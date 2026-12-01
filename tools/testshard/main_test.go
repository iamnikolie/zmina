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
)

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

	os.Exit(run(args, os.Stdout, os.Stderr))
}
