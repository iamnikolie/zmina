// Command testshard runs go test with one slow package split by test name into shards, each its own process, side by
// side with the rest of the packages: the tests of package cmd cannot run in parallel in one process (they set the
// environment and swap package variables), but each process has a sandbox of its own (cmd's TestMain: HOME, the tmux
// socket dir), so three processes of it run at once safely. make test-fast runs it under the machine's test turn:
//
//	go tool testturn go tool testshard -split ./cmd=3 -weights tools/testshard/cmd.weights -- -timeout=25m ./...
//
// After -- come go test's flags, each in the -name=value form, and the packages; -run, -list and -json are testshard's
// own. The split package's tests are listed with go test -list and given to the shards by weight (the seconds the
// weights file names, half a second for a test it does not name), the heaviest first to the lightest shard; each
// shard runs go test -run '^(A|B|...)$'. The rest of the packages run as one go test, its output as go test prints it;
// a shard's output is the summary line, and the whole output of a failed test or a shard that failed.
//
// The split is checked: every listed test must have run in exactly one shard, and no other test may have run. A test the
// shards missed fails the run, as a failed test does. The exit status is the first failed command's, 1 for a failed check.
//
// -record writes the weights file from this run: every test of the split package that took a second or more.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

const exitUsage = 64

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

type options struct {
	pkg     string // the package to split, as written (./cmd)
	shards  int
	weights string
	record  string
	flags   []string // go test's flags
	pkgs    []string // the packages to test
}

func parse(args []string, stderr io.Writer) (options, error) {
	var o options

	fs := flag.NewFlagSet("testshard", flag.ContinueOnError)
	fs.SetOutput(stderr)

	split := fs.String("split", "", "the package to split and into how many shards: ./cmd=3")
	fs.StringVar(&o.weights, "weights", "", "a file of `<test> <seconds>` lines the shards are balanced by")
	fs.StringVar(&o.record, "record", "", "write the split package's tests of a second or more, with their seconds, to this file")

	if err := fs.Parse(args); err != nil {
		return o, err
	}

	pkg, n, ok := strings.Cut(*split, "=")
	shards, err := strconv.Atoi(n)

	if !ok || pkg == "" || err != nil || shards < 1 {
		return o, fmt.Errorf("-split %q: want <package>=<shards>, as ./cmd=3", *split)
	}

	o.pkg, o.shards = pkg, shards

	for _, a := range fs.Args() {
		switch {
		case !strings.HasPrefix(a, "-"):
			o.pkgs = append(o.pkgs, a)
		case !strings.Contains(a, "="):
			// A boolean flag (-race, -short, -v); a value must come in the same argument, or it would read as a package.
			if slices.Contains([]string{"-timeout", "-count", "-p", "-parallel", "-tags", "-cpu"}, a) {
				return o, fmt.Errorf("%s: write it as %s=<value>", a, a)
			}

			o.flags = append(o.flags, a)
		default:
			o.flags = append(o.flags, a)
		}

		name, _, _ := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if strings.HasPrefix(a, "-") && slices.Contains([]string{"run", "list", "json", "test.run", "test.list"}, name) {
			return o, fmt.Errorf("-%s is testshard's own: it is not passed to go test", name)
		}
	}

	if len(o.pkgs) == 0 {
		return o, errors.New("no packages: give them after the flags (./... for all)")
	}

	return o, nil
}

func run(args []string, stdout, stderr io.Writer) int {
	o, err := parse(args, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "testshard:", err)
		return exitUsage
	}

	ctx, stop := signal.NotifyContext(context.Background(), unix.SIGINT, unix.SIGTERM, unix.SIGHUP)
	defer stop()

	if d := timeout(o.flags); d > 0 {
		var cancel context.CancelFunc

		ctx, cancel = context.WithTimeout(ctx, d+buildTime)
		defer cancel()
	}

	runCtx = ctx

	split, err := golist(o.pkg)
	if err != nil || len(split) != 1 {
		fmt.Fprintf(stderr, "testshard: -split %s names %d packages (%v): want one\n", o.pkg, len(split), err)
		return exitUsage
	}

	all, err := golist(o.pkgs...)
	if err != nil {
		fmt.Fprintln(stderr, "testshard:", err)
		return exitUsage
	}

	rest := slices.DeleteFunc(all, func(p string) bool { return p == split[0] })
	if len(rest) == len(all) {
		fmt.Fprintf(stderr, "testshard: %s is not among the packages %v\n", split[0], o.pkgs)
		return exitUsage
	}

	weights := map[string]float64{}
	if o.weights != "" {
		if weights, err = readWeights(o.weights); err != nil {
			fmt.Fprintln(stderr, "testshard:", err)
			return exitUsage
		}
	}

	// The rest runs from the start, its output as it comes; the split package is listed meanwhile, then its shards run.
	var restCode int

	var wg sync.WaitGroup

	if len(rest) > 0 {
		wg.Go(func() {
			restCode = gotest(append(slices.Clone(o.flags), rest...), stdout, stderr)
		})
	}

	code, results := runShards(o, split[0], weights, stdout, stderr)

	wg.Wait()

	if o.record != "" && code == 0 {
		if err := writeWeights(o.record, results); err != nil {
			fmt.Fprintln(stderr, "testshard:", err)
		}
	}

	if restCode != 0 {
		return restCode
	}

	return code
}

// runShards lists the package's tests, runs them in o.shards processes and checks the split. It returns the exit status
// and every test's result.
func runShards(o options, pkg string, weights map[string]float64, stdout, stderr io.Writer) (int, map[string]result) {
	names, out, err := lister(o.flags, pkg)
	if err != nil {
		fmt.Fprintf(stderr, "testshard: go test -list %s: %v\n%s", pkg, err, out)
		return 1, nil
	}

	shards := assign(names, weights, o.shards)
	runs := make([]shardRun, len(shards))

	var wg sync.WaitGroup

	for i, names := range shards {
		wg.Go(func() {
			runs[i] = shardRunner(o.flags, pkg, names)
		})
	}

	wg.Wait()

	var code int

	for i, r := range runs {
		r.report(stdout, i+1, len(runs))

		if r.code != 0 && code == 0 {
			code = r.code
		}
	}

	results, err := check(names, shards, runs)
	fmt.Fprintf(stdout, "testshard: %s: %d tests listed, %d ran in %d shards\n", pkg, len(names), len(results), len(runs))

	if err != nil {
		fmt.Fprintf(stderr, "testshard: %s: %v\n", pkg, err)

		if code == 0 {
			code = 1
		}
	}

	return code, results
}

// runCtx ends every go command: on a signal that ends this run, or once go test's -timeout and buildTime are over (go
// test ends a test binary at its -timeout; this ends what outlives it).
var runCtx = context.Background()

// buildTime is what a go command gets past go test's -timeout: the build before the tests and the dump after a timeout.
const buildTime = 5 * time.Minute

// timeout is go test's -timeout in the flags, its 10m when they name none, 0 (none) for -timeout=0.
func timeout(flags []string) time.Duration {
	d := 10 * time.Minute

	for _, f := range flags {
		if v, ok := strings.CutPrefix(f, "-timeout="); ok {
			d, _ = time.ParseDuration(v)
		}
	}

	return d
}

// goCmd is a go command under runCtx: its end interrupts it, and kills it 10 s on.
func goCmd(args ...string) *exec.Cmd {
	c := exec.CommandContext(runCtx, "go", args...)
	c.Cancel = func() error { return c.Process.Signal(os.Interrupt) }
	c.WaitDelay = 10 * time.Second

	return c
}

// golist names the packages the patterns match.
func golist(patterns ...string) ([]string, error) {
	out, err := goCmd(append([]string{"list"}, patterns...)...).Output()
	if err != nil {
		return nil, fmt.Errorf("go list %s: %w", strings.Join(patterns, " "), err)
	}

	return strings.Fields(string(out)), nil
}

func gotest(args []string, stdout, stderr io.Writer) int {
	c := goCmd(append([]string{"test"}, args...)...)
	c.Stdout, c.Stderr = stdout, stderr

	return exitCode(c.Run())
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}

	if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() > 0 {
		return ee.ExitCode()
	}

	return 1
}

// listed is a name go test -list prints that go test runs with -run: a test, a fuzz test (its seed corpus) or an
// example. Benchmarks run only with -bench.
var listed = regexp.MustCompile(`^(Test|Fuzz|Example)[^\s]*$`)

// lister lists a package's tests; the tests replace it.
var lister = list

// list names the package's tests, built with the flags the shards are (so the build is shared with them).
func list(flags []string, pkg string) ([]string, []byte, error) {
	args := append(append([]string{"test"}, flags...), "-list=.", pkg)

	out, err := goCmd(args...).CombinedOutput()
	if err != nil {
		return nil, out, err
	}

	var names []string

	for line := range strings.Lines(string(out)) {
		if name := strings.TrimSpace(line); listed.MatchString(name) {
			names = append(names, name)
		}
	}

	if len(names) == 0 {
		return nil, out, fmt.Errorf("no tests listed")
	}

	return names, out, nil
}

// unnamed is the weight of a test the weights file does not name: it lists those of a second or more.
const unnamed = 0.5

// assign gives every name to one of n shards: the heaviest first, each to the shard with the least weight so far (ties
// to the lower shard).
func assign(names []string, weights map[string]float64, n int) [][]string {
	weight := func(name string) float64 {
		if w, ok := weights[name]; ok {
			return w
		}

		return unnamed
	}

	order := slices.Clone(names)
	sort.SliceStable(order, func(i, j int) bool {
		wi, wj := weight(order[i]), weight(order[j])
		if wi != wj {
			return wi > wj
		}

		return order[i] < order[j]
	})

	shards := make([][]string, n)
	loads := make([]float64, n)

	for _, name := range order {
		least := 0

		for i := range loads {
			if loads[i] < loads[least] {
				least = i
			}
		}

		shards[least] = append(shards[least], name)
		loads[least] += weight(name)
	}

	for _, s := range shards {
		sort.Strings(s)
	}

	return shards
}

// runPattern matches exactly the names given, at the top level.
func runPattern(names []string) string {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = regexp.QuoteMeta(n)
	}

	return "^(" + strings.Join(quoted, "|") + ")$"
}

// event is a line of go test -json.
type event struct {
	Action  string
	Package string
	Test    string
	Output  string
	Elapsed float64
}

type result struct {
	action  string // pass, fail, skip
	elapsed float64
	shard   int
}

type shardRun struct {
	names   []string
	code    int
	elapsed time.Duration
	results map[string]result   // the top-level tests that ended
	output  map[string][]string // each top-level test's output, subtests included
	pkgOut  []string            // the output that is no test's: the package's own lines, build errors
	stderr  string
}

// shardRunner runs a shard; the tests replace it.
var shardRunner = runShard

func runShard(flags []string, pkg string, names []string) shardRun {
	r := shardRun{names: names, results: map[string]result{}, output: map[string][]string{}}
	if len(names) == 0 {
		return r
	}

	args := append(append([]string{"test"}, flags...), "-json", "-run="+runPattern(names), pkg)
	c := goCmd(args...)

	var errb bytes.Buffer

	c.Stderr = &errb

	stdout, err := c.StdoutPipe()
	if err != nil {
		r.code, r.stderr = 1, err.Error()
		return r
	}

	start := time.Now()

	if err := c.Start(); err != nil {
		r.code, r.stderr = 1, err.Error()
		return r
	}

	r.read(stdout)
	r.code = exitCode(c.Wait())
	r.elapsed = time.Since(start)
	r.stderr = errb.String()

	return r
}

func (r *shardRun) read(in io.Reader) {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)

	for sc.Scan() {
		var e event
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			r.pkgOut = append(r.pkgOut, sc.Text()+"\n")
			continue
		}

		top, _, _ := strings.Cut(e.Test, "/")

		switch {
		case e.Test == "":
			if e.Output != "" {
				r.pkgOut = append(r.pkgOut, e.Output)
			}
		case e.Action == "output":
			r.output[top] = append(r.output[top], e.Output)
		case top == e.Test && (e.Action == "pass" || e.Action == "fail" || e.Action == "skip"):
			r.results[e.Test] = result{action: e.Action, elapsed: e.Elapsed}
		}
	}
}

// report prints the shard as go test prints a package: the failed tests' output, then the package's own lines.
func (r shardRun) report(w io.Writer, i, n int) {
	if r.code == 0 {
		fmt.Fprintf(w, "testshard: shard %d/%d: %d tests, %s\n", i, n, len(r.names), r.elapsed.Round(time.Second))

		for _, line := range r.pkgOut {
			if strings.HasPrefix(line, "ok") {
				fmt.Fprint(w, line)
			}
		}

		return
	}

	fmt.Fprintf(w, "testshard: shard %d/%d: %d tests, exit %d after %s\n", i, n, len(r.names), r.code,
		r.elapsed.Round(time.Second))

	for _, name := range r.names {
		if res, ok := r.results[name]; ok && res.action != "fail" {
			continue
		}

		// A failed test, or one that never ended (the shard panicked or timed out in it).
		for _, line := range r.output[name] {
			fmt.Fprint(w, line)
		}
	}

	for _, line := range r.pkgOut {
		fmt.Fprint(w, line)
	}

	fmt.Fprint(w, r.stderr)
}

// check holds the shards to the list: each listed test ran in the one shard it was given, and no other test ran. It
// returns every test that ran, with its shard.
func check(names []string, shards [][]string, runs []shardRun) (map[string]result, error) {
	ran := map[string]result{}

	var twice, unlisted []string

	want := map[string]bool{}
	for _, n := range names {
		want[n] = true
	}

	for i, r := range runs {
		for name, res := range r.results {
			if _, ok := ran[name]; ok {
				twice = append(twice, name)
			}

			if !want[name] {
				unlisted = append(unlisted, name)
			}

			res.shard = i + 1
			ran[name] = res
		}
	}

	var missing []string

	for _, n := range names {
		if _, ok := ran[n]; !ok {
			missing = append(missing, n)
		}
	}

	assigned := 0
	for _, s := range shards {
		assigned += len(s)
	}

	var errs []string

	if assigned != len(names) {
		errs = append(errs, fmt.Sprintf("%d tests listed, %d given to the shards", len(names), assigned))
	}

	for _, set := range []struct {
		what  string
		names []string
	}{{"ran in no shard", missing}, {"ran in two shards", twice}, {"ran but were not listed", unlisted}} {
		if len(set.names) > 0 {
			sort.Strings(set.names)
			errs = append(errs, fmt.Sprintf("%d %s: %s", len(set.names), set.what, clip(set.names, 10)))
		}
	}

	if len(errs) > 0 {
		return ran, fmt.Errorf("the split is not complete: %s", strings.Join(errs, "; "))
	}

	return ran, nil
}

func clip(names []string, n int) string {
	if len(names) <= n {
		return strings.Join(names, " ")
	}

	return strings.Join(names[:n], " ") + fmt.Sprintf(" and %d more", len(names)-n)
}

func readWeights(path string) (map[string]float64, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	w := map[string]float64{}

	for n, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		f := strings.Fields(line)
		if len(f) != 2 {
			return nil, fmt.Errorf("%s:%d: want <test> <seconds>", path, n+1)
		}

		s, err := strconv.ParseFloat(f[1], 64)
		if err != nil || s < 0 {
			return nil, fmt.Errorf("%s:%d: %q is not seconds", path, n+1, f[1])
		}

		w[f[0]] = s
	}

	return w, nil
}

func writeWeights(path string, results map[string]result) error {
	var b strings.Builder

	b.WriteString("# The tests of the split package that took a second or more, from a run of go tool testshard -record:\n")
	b.WriteString("# testshard balances its shards by them. A test not named here weighs half a second.\n")

	names := make([]string, 0, len(results))

	for name, res := range results {
		if res.elapsed >= 1 {
			names = append(names, name)
		}
	}

	sort.Strings(names)

	for _, name := range names {
		fmt.Fprintf(&b, "%s %.1f\n", name, results[name].elapsed)
	}

	return os.WriteFile(path, []byte(b.String()), 0o644)
}
