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
// The packages are listed with go test's flags that choose what a build takes in (-tags, -race and the like).
//
// A signal (SIGINT, SIGTERM, SIGHUP, SIGQUIT) or the deadline (go test's -timeout and five minutes) ends the run: each go
// command leads a process group of its own, go and its test binaries, which is sent the signal (SIGINT for the deadline),
// killed if any of it is left 2 s later, and waited for, so nothing the run started outlives it or the test turn it holds.
// A group is led by its guard, testshard run again, which ends it when testshard dies before it could (killed, by
// testturn's own SIGKILL or the kernel's); under testturn the guard holds testturn's guards file (ZMINA_TEST_GROUPS)
// while it runs, so testturn gives the turn back only once every group is over.
//
// After its shard lines testshard names the split package's 10 slowest tests, with their seconds and shard: go test
// -json's per-test times, which the shards' output does not print.
//
// -record writes the weights file from this run: every test of the split package that took a second or more.
package main

import (
	"bufio"
	"bytes"
	"cmp"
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
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iamnikolie/zmina/internal/turn"
)

const exitUsage = 64

func main() {
	if len(os.Args) > 1 && os.Args[1] == guardArg {
		os.Exit(guard(os.Args[2:]))
	}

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

	// A signal that ends the run ends runCtx with it as the cause: endGroup passes it on to the go commands' groups.
	ctx, end := context.WithCancelCause(context.Background())
	defer end(nil)

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, unix.SIGINT, unix.SIGTERM, unix.SIGHUP, unix.SIGQUIT)

	defer signal.Stop(sigs)

	// The goroutine gets the cancel context's done channel, not the variable ctx, which the deadline reassigns below.
	go func(done <-chan struct{}) {
		select {
		case s := <-sigs:
			end(endedBy{s.(unix.Signal)})
		case <-done:
		}
	}(ctx.Done())

	if d := deadline(o.flags); d > 0 {
		var cancel context.CancelFunc

		ctx, cancel = withTimeout(ctx, d)
		defer cancel()
	}

	runCtx = ctx

	split, err := golist(o.flags, o.pkg)
	if err != nil || len(split) != 1 {
		fmt.Fprintf(stderr, "testshard: -split %s names %d packages (%v): want one\n", o.pkg, len(split), err)
		return exitUsage
	}

	all, err := golist(o.flags, o.pkgs...)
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
	printSlowest(stdout, pkg, results, slowest)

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

// deadline is how long the go commands have: go test's -timeout and buildTime, none for -timeout=0; the tests replace it.
var deadline = func(flags []string) time.Duration {
	if d := timeout(flags); d > 0 {
		return d + buildTime
	}

	return 0
}

// withTimeout is the deadline's clock: a context that ends with context.DeadlineExceeded after d. The tests replace it
// with one they end themselves, so the deadline falls when they say and not when a loaded machine has used d up.
var withTimeout = context.WithTimeout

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

// stopGrace is how long a go command's process group has between the interrupt and the kill when runCtx ends it, and
// then how long its end is waited for. Both together are under testturn's grace (5 s), after which testturn kills this
// process's group, which the go commands' groups are not part of: their guards end those (see guard).
const stopGrace = 2 * time.Second

// runEnv is env without what the test turn, a role's session or its tmux pane set: ZMINA_* (ZMINA_TEST_TURN among
// them), CLAUDE_CODE_*, CLAUDECODE, CLAUDE_CONFIG_DIR, CODEX_THREAD_ID, CODEX_HOME, TMUX and TMUX_PANE. go keeps a
// package's test result under the values its go command has for every variable the tests looked up, and cmd's tests
// look these up (its TestMain drops them before any test runs, so no test sees them): ZMINA_TEST_TURN names whichever
// turn slot testturn got, a session's ids change, so a second run at the same commit missed the cache. No go command
// of the run takes the turn again; testturn passes it down to this process, not to them.
func runEnv(env []string) []string {
	return slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")

		switch name {
		case "CLAUDECODE", "CLAUDE_CONFIG_DIR", "CODEX_THREAD_ID", "CODEX_HOME", "TMUX", "TMUX_PANE":
			return true
		}

		return strings.HasPrefix(name, "ZMINA_") || strings.HasPrefix(name, "CLAUDE_CODE_")
	})
}

// goCmd is a go command under runCtx, run by its guard (testshard again, guardArg): the guard leads a process group
// of its own, it, go and every test binary go starts. When runCtx ends, endGroup ends the whole group; start it with
// start and wait for it with wait, which waits for that end too, so no process of the command outlives the run, nor
// the test turn it holds. When testshard dies before it can (killed, by testturn's SIGKILL or the kernel's), the guard
// ends the group itself: see guard.
type goCmd struct {
	*exec.Cmd
	parent   *os.File // the pipe's end the guard watches: open while this process lives
	ended    chan struct{}
	stopping atomic.Bool
}

func newGoCmd(args ...string) *goCmd {
	g := &goCmd{ended: make(chan struct{})}

	self, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "testshard: %v: go runs without a guard\n", err)

		g.Cmd = exec.CommandContext(runCtx, "go", args...)
	} else {
		g.Cmd = exec.CommandContext(runCtx, self, append([]string{guardArg, "go"}, args...)...)
	}

	g.Env = runEnv(os.Environ())
	g.SysProcAttr = &unix.SysProcAttr{Setpgid: true}
	g.WaitDelay = 2 * stopGrace

	g.Cancel = func() error {
		g.stopping.Store(true)

		go func() { endGroup(g.Process.Pid); close(g.ended) }()

		return nil
	}

	return g
}

// start starts the command, its guard given the read end of a pipe whose write end only this process holds: the
// kernel closes it when this process ends, however it ends, and the guard reads that.
func (g *goCmd) start() error {
	if len(g.Args) > 1 && g.Args[1] == guardArg {
		r, w, err := os.Pipe()
		if err != nil {
			return err
		}

		defer func() { _ = r.Close() }()

		g.ExtraFiles, g.parent = []*os.File{r}, w
	}

	if err := g.Start(); err != nil {
		g.closeParent()
		return err
	}

	return nil
}

func (g *goCmd) closeParent() {
	if g.parent != nil {
		_ = g.parent.Close()
	}
}

// wait waits for the command, and for endGroup when runCtx ended it.
func (g *goCmd) wait() error {
	defer g.closeParent()

	err := g.Wait()

	if g.stopping.Load() {
		<-g.ended
	}

	return err
}

func (g *goCmd) run() error {
	if err := g.start(); err != nil {
		return err
	}

	return g.wait()
}

// guardArg runs testshard as a go command's guard: testshard -guard command [args...], the pipe it watches on fd 3.
const guardArg = "-guard"

// guard runs the command in its own process group, which it leads, and returns its exit status (1 when a signal ended
// it). It ends the group, itself included, with SIGKILL once the pipe on fd 3 reads its end: the testshard that started
// it is gone, however it went, and cannot end the group itself. The group is signalled as kill(0), while its leader runs,
// so its number names no other group. The signals that end a run reach the whole group from the testshard that sent
// them, and the guard stays for go's end, which endGroup's SIGKILL bounds. Under testturn the guard holds the guards
// file (turn.Guard) while it runs, so testturn gives the turn back only once the group is over; when testturn already
// waits for that, or testshard is gone before the command started, the command does not start.
func guard(args []string) int {
	parent := os.NewFile(3, "testshard")
	if len(args) == 0 || parent == nil {
		fmt.Fprintln(os.Stderr, "testshard: -guard: want a command and the pipe on fd 3")
		return exitUsage
	}

	unix.CloseOnExec(3)

	held, err := turn.Guard()
	if err != nil {
		fmt.Fprintln(os.Stderr, "testshard: guard:", err)
		return 1
	}

	defer func() {
		if held != nil {
			_ = held.Close()
		}
	}()

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, unix.SIGINT, unix.SIGTERM, unix.SIGHUP, unix.SIGQUIT)

	orphaned := make(chan struct{})

	go func() { _, _ = io.Copy(io.Discard, parent); close(orphaned) }()

	// Nothing is written to the pipe, so it is ready to read only at its end: testshard is gone already.
	if n, _ := unix.Poll([]unix.PollFd{{Fd: 3, Events: unix.POLLIN}}, 0); n > 0 {
		return 1
	}

	c := exec.Command(args[0], args[1:]...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr

	if err := c.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "testshard: guard:", err)
		return 1
	}

	exited := make(chan struct{})

	go func() { _ = c.Wait(); close(exited) }()

	for {
		select {
		case <-sigs:
		case <-orphaned:
			_ = unix.Kill(0, unix.SIGKILL)
		case <-exited:
			if code := c.ProcessState.ExitCode(); code >= 0 {
				return code
			}

			return 1
		}
	}
}

// endedBy is runCtx's cause when a signal ended the run.
type endedBy struct{ sig unix.Signal }

func (e endedBy) Error() string { return e.sig.String() }

// endGroup ends the process group pid leads: it is sent the signal that ended the run, SIGINT when the deadline did
// (and SIGCONT, so a stopped one gets it), killed if any of it is left stopGrace later, and waited for until none of it
// is, stopGrace at most after the kill. The group is named by its id, never by a command line.
func endGroup(pid int) {
	group, sig := -pid, unix.SIGINT

	if e, ok := errors.AsType[endedBy](context.Cause(runCtx)); ok {
		sig = e.sig
	}

	_ = unix.Kill(group, sig)
	_ = unix.Kill(group, unix.SIGCONT)

	if groupGone(group, stopGrace) {
		return
	}

	_ = unix.Kill(group, unix.SIGKILL)

	if !groupGone(group, stopGrace) {
		fmt.Fprintf(os.Stderr, "testshard: process group %d still there %s after SIGKILL\n", pid, stopGrace)
	}
}

// groupGone says whether the group has no process left, waiting for that up to within.
func groupGone(group int, within time.Duration) bool {
	for end := time.Now().Add(within); ; time.Sleep(20 * time.Millisecond) {
		if errors.Is(unix.Kill(group, 0), unix.ESRCH) {
			return true
		}

		if time.Now().After(end) {
			return false
		}
	}
}

// selection are the go test flags that choose the packages and files a build takes in (a -tags tag can take in a
// package whose every file it names): go list is given them, so it names the packages go test builds.
var selection = []string{"tags", "race", "msan", "asan", "mod", "modfile", "overlay", "compiler"}

// golist names the packages the patterns match, built with the flags' selection.
func golist(flags []string, patterns ...string) ([]string, error) {
	args := []string{"list"}

	for _, f := range flags {
		if name, _, _ := strings.Cut(strings.TrimLeft(f, "-"), "="); slices.Contains(selection, name) {
			args = append(args, f)
		}
	}

	var out bytes.Buffer

	c := newGoCmd(append(args, patterns...)...)
	c.Stdout = &out
	err := c.run()

	if err != nil {
		return nil, fmt.Errorf("go %s: %w", strings.Join(append(args, patterns...), " "), err)
	}

	return strings.Fields(out.String()), nil
}

func gotest(args []string, stdout, stderr io.Writer) int {
	c := newGoCmd(append([]string{"test"}, args...)...)
	c.Stdout, c.Stderr = stdout, stderr

	return exitCode(c.run())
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

	var buf bytes.Buffer

	c := newGoCmd(args...)
	c.Stdout, c.Stderr = &buf, &buf
	err := c.run()
	out := buf.Bytes()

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
	c := newGoCmd(args...)

	var errb bytes.Buffer

	c.Stderr = &errb

	stdout, err := c.StdoutPipe()
	if err != nil {
		r.code, r.stderr = 1, err.Error()
		return r
	}

	start := time.Now()

	if err := c.start(); err != nil {
		r.code, r.stderr = 1, err.Error()
		return r
	}

	r.read(stdout)
	r.code = exitCode(c.wait())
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

// slowest is how many of the split package's tests testshard names after its shard lines.
const slowest = 10

// printSlowest names the package's n slowest tests, the slowest first, each with its seconds and its shard: the
// per-test times a shard's summary line does not show, and the go test -json output they come from is not printed.
func printSlowest(w io.Writer, pkg string, results map[string]result, n int) {
	names := make([]string, 0, len(results))
	for name := range results {
		names = append(names, name)
	}

	slices.SortFunc(names, func(a, b string) int {
		if c := cmp.Compare(results[b].elapsed, results[a].elapsed); c != 0 {
			return c
		}

		return strings.Compare(a, b)
	})

	if len(names) > n {
		names = names[:n]
	}

	if len(names) == 0 {
		return
	}

	fmt.Fprintf(w, "testshard: %s: the %d slowest tests:\n", pkg, len(names))

	for _, name := range names {
		res := results[name]

		mark := ""
		if res.action != "pass" {
			mark = ", " + res.action
		}

		fmt.Fprintf(w, "testshard: %7.2fs  %s (shard %d%s)\n", res.elapsed, name, res.shard, mark)
	}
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
