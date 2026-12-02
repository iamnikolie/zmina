// Command verifychanged is what a fix round runs once at its final commit, make verify-changed BASE=<reviewed head>:
// it reads git diff BASE..HEAD and either tests the packages the fix touched (narrow) or runs make verify (full).
//
// Narrow is when every rule holds: BASE is given and an ancestor of HEAD; the tree is clean; at most 5 files changed,
// tests included; at most 80 lines of non-test Go changed (added and removed); at most 2 package dirs (a file that is
// not Go counts for its dir: cmd/skill.md is cmd); no Makefile, go.mod, go.sum, .golangci.yml, .github/, tools/, any
// testdata/, internal/task/, internal/crew/, internal/shift/state*.go (the stored formats), no file with TestMain or
// named *fake*, *harness* or *helper*; outside cmd, no changed line declaring an exported func, method or type (a
// helper other packages share). Narrow runs the touched packages whole, once, under the machine's test turn with
// test-fast's flags (cmd through testshard with test-fast's split and weights, so make verify at the same commit finds
// every shard cached), then make vet lint public-check fmt-check, and prints one proof line last:
//
//	verify-changed: narrow at <head12> from <base12>: ./cmd ./internal/x whole (cmd: N listed, N ran); vet lint public-check fmt-check ok; make verify left to the merge gate
//
// Full prints verify-changed: full at <head12>: <the first rule that failed> and runs make verify.
//
// The Makefile hands it test-fast's own commands and flags (-turn, -shard, -flags), so the two cannot drift. It never
// edits the tree and never runs the race detector: that stays in make test, before a push. Dependents of a touched
// package are not run; go vet ./... still builds them, and the merge gate's make verify runs them.
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const exitUsage = 64

// The narrow limits.
const (
	maxFiles    = 5
	maxGoLines  = 80
	maxPackages = 2
)

// splitDir is the package that runs through testshard and the one an exported declaration may change in.
const splitDir = "cmd"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

type options struct {
	base  string
	turn  []string // the test turn's command, a prefix
	shard []string // testshard with test-fast's split and weights, before its --
	flags []string // test-fast's go test flags
	make  string
}

func parse(args []string, stderr io.Writer) (options, error) {
	var (
		o                  options
		turn, shard, flags string
	)

	fs := flag.NewFlagSet("verifychanged", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&o.base, "base", "", "the commit the fix starts from: the reviewed head")
	fs.StringVar(&turn, "turn", "", "the test turn's command, as make test-fast runs it")
	fs.StringVar(&shard, "shard", "", "testshard with make test-fast's -split and -weights")
	fs.StringVar(&flags, "flags", "", "make test-fast's go test flags")
	fs.StringVar(&o.make, "make", "make", "the make that runs vet, lint, public-check, fmt-check and verify")

	if err := fs.Parse(args); err != nil {
		return o, err
	}

	if fs.NArg() > 0 {
		return o, fmt.Errorf("unexpected arguments %v", fs.Args())
	}

	o.turn, o.shard, o.flags = strings.Fields(turn), strings.Fields(shard), strings.Fields(flags)
	if len(o.turn) == 0 || len(o.shard) == 0 {
		return o, errors.New("-turn and -shard are make test-fast's commands: run it as make verify-changed BASE=<sha>")
	}

	return o, nil
}

func run(args []string, stdout, stderr io.Writer) int {
	o, err := parse(args, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "verify-changed:", err)
		return exitUsage
	}

	stop := endOnSignal()
	defer stop()

	s, err := gather(o.base)
	if err != nil {
		fmt.Fprintln(stderr, "verify-changed:", err)
		return 1
	}

	d := decide(s)
	head := short(s.Head)

	if !d.Narrow {
		fmt.Fprintf(stdout, "verify-changed: full at %s: %s\n", head, d.Why)
		return command(stdout, stderr, o.make, "verify")
	}

	cmdCount, code := testPackages(o, d.Packages, stdout, stderr)
	if code != 0 {
		fmt.Fprintf(stderr, "verify-changed: narrow at %s: the tests of %s failed (exit %d)\n", head,
			strings.Join(d.Packages, " "), code)

		return code
	}

	if code := command(stdout, stderr, o.make, "vet", "lint", "public-check", "fmt-check"); code != 0 {
		fmt.Fprintf(stderr, "verify-changed: narrow at %s: vet lint public-check fmt-check failed (exit %d)\n", head, code)
		return code
	}

	fmt.Fprintln(stdout, proof(s, d, cmdCount))

	return 0
}

// proof is the line a narrow run ends on.
func proof(s summary, d decision, cmdCount string) string {
	tested := "no Go package"
	if len(d.Packages) > 0 {
		tested = strings.Join(d.Packages, " ") + " whole"
	}

	if cmdCount != "" {
		tested += " (cmd: " + cmdCount + ")"
	}

	return fmt.Sprintf("verify-changed: narrow at %s from %s: %s; vet lint public-check fmt-check ok; "+
		"make verify left to the merge gate", short(s.Head), short(s.BaseSHA), tested)
}

func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}

	return sha
}

// summary is what the decision reads of git diff BASE..HEAD and the tree.
type summary struct {
	Base     string // as given; "" when it was not
	BaseSHA  string // "" when Base names no commit
	Head     string
	Ancestor bool // BaseSHA is an ancestor of Head
	Dirty    bool // the tree has changes or untracked files
	Files    []file
}

type file struct {
	Path           string
	Added, Deleted int
	Binary         bool     // git counts no lines of it
	Changed        []string // the added and removed lines of a non-test Go file outside cmd
	TestMain       bool     // a Go file that declares TestMain at HEAD, or at BASE when it is gone
	PackageAtHead  bool     // its dir holds Go files at HEAD
}

type decision struct {
	Narrow   bool
	Why      string   // the first rule that failed
	Packages []string // narrow: the dirs to test, as go test names them (./cmd, ., ./internal/x)
}

// excluded are paths a narrow run never covers: the build, the tools, test data, the stored formats.
func excluded(p string) bool {
	if slices.Contains([]string{"Makefile", "go.mod", "go.sum", ".golangci.yml"}, p) {
		return true
	}

	for _, prefix := range []string{".github/", "tools/", "testdata/", "internal/task/", "internal/crew/"} {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}

	stored, _ := path.Match("internal/shift/state*.go", p)

	return stored || strings.Contains(p, "/testdata/")
}

// exported is a gofmt'd line that declares an exported func, method or type; the group is its name.
var exported = regexp.MustCompile(`^(?:func\s+(?:\([^)]*\)\s*)?|type\s+)(\p{Lu}\w*)`)

// decide is the fixed rule: narrow when every rule holds, else full with the first that failed.
func decide(s summary) decision {
	full := func(format string, a ...any) decision { return decision{Why: fmt.Sprintf(format, a...)} }

	switch {
	case s.Base == "":
		return full("BASE missing")
	case s.BaseSHA == "":
		return full("BASE %s is not a commit", s.Base)
	case !s.Ancestor:
		return full("BASE %s is not an ancestor of HEAD", short(s.BaseSHA))
	case s.Dirty:
		return full("tree not clean")
	case len(s.Files) == 0:
		return full("nothing changed since BASE")
	case len(s.Files) > maxFiles:
		return full("%d files", len(s.Files))
	}

	lines := 0
	dirs := map[string]bool{}

	for _, f := range s.Files {
		dirs[path.Dir(f.Path)] = true

		if f.Binary && isGo(f.Path) {
			return full("%s: lines not counted", f.Path)
		}

		if isGo(f.Path) && !isTest(f.Path) {
			lines += f.Added + f.Deleted
		}
	}

	if lines > maxGoLines {
		return full("%d non-test Go lines", lines)
	}

	if len(dirs) > maxPackages {
		return full("%d packages", len(dirs))
	}

	for _, f := range s.Files {
		if excluded(f.Path) {
			return full("%s changed", f.Path)
		}

		base := strings.ToLower(path.Base(f.Path))
		for _, w := range []string{"fake", "harness", "helper"} {
			if strings.Contains(base, w) {
				return full("%s changed (a %s file)", f.Path, w)
			}
		}

		if f.TestMain {
			return full("%s has TestMain", f.Path)
		}
	}

	for _, f := range s.Files {
		if path.Dir(f.Path) == splitDir || isTest(f.Path) {
			continue
		}

		for _, l := range f.Changed {
			if m := exported.FindStringSubmatch(l); m != nil {
				return full("%s changes exported %s", f.Path, m[1])
			}
		}
	}

	var pkgs []string

	for _, f := range s.Files {
		p := goPackage(path.Dir(f.Path))
		if f.PackageAtHead && !slices.Contains(pkgs, p) {
			pkgs = append(pkgs, p)
		}
	}

	slices.Sort(pkgs)

	return decision{Narrow: true, Packages: pkgs}
}

func isGo(p string) bool   { return strings.HasSuffix(p, ".go") }
func isTest(p string) bool { return strings.HasSuffix(p, "_test.go") }

// goPackage names a dir as go test takes it.
func goPackage(dir string) string {
	if dir == "." {
		return "."
	}

	return "./" + dir
}

// gather reads the summary from git, in the current dir: the repository's top.
func gather(base string) (summary, error) {
	s := summary{Base: base}

	head, err := git("rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return s, err
	}

	s.Head = strings.TrimSpace(head)

	if base == "" {
		return s, nil
	}

	if sha, err := git("rev-parse", "--verify", "--quiet", base+"^{commit}"); err == nil {
		s.BaseSHA = strings.TrimSpace(sha)
	} else {
		return s, nil
	}

	ctx, cancel := context.WithTimeout(runCtx, gitDeadline)
	err = exec.CommandContext(ctx, "git", "merge-base", "--is-ancestor", s.BaseSHA, s.Head).Run()

	cancel()

	if ee, ok := errors.AsType[*exec.ExitError](err); ok && ee.ExitCode() == 1 {
		return s, nil
	} else if err != nil {
		return s, fmt.Errorf("git merge-base --is-ancestor: %w", err)
	}

	s.Ancestor = true

	status, err := git("status", "--porcelain", "--untracked-files=normal")
	if err != nil {
		return s, err
	}

	s.Dirty = strings.TrimSpace(status) != ""

	numstat, err := git("diff", "--numstat", "--no-renames", "-z", s.BaseSHA, s.Head)
	if err != nil {
		return s, err
	}

	if s.Files, err = parseNumstat(numstat); err != nil {
		return s, err
	}

	// The content is read only for a diff a narrow run could take.
	if len(s.Files) > maxFiles {
		return s, nil
	}

	for i := range s.Files {
		f := &s.Files[i]
		dir := path.Dir(f.Path)

		if isGo(f.Path) {
			if f.TestMain, err = hasTestMain(s, f.Path); err != nil {
				return s, err
			}
		}

		if isGo(f.Path) && !isTest(f.Path) && dir != splitDir {
			diff, err := git("diff", "-U0", "--no-renames", "--no-color", "--no-ext-diff", s.BaseSHA, s.Head, "--", f.Path)
			if err != nil {
				return s, err
			}

			f.Changed = changedLines(diff)
		}

		if f.PackageAtHead, err = holdsGo(s.Head, dir); err != nil {
			return s, err
		}
	}

	return s, nil
}

// parseNumstat reads git diff --numstat -z: added, removed and the path, a NUL after each; - - for a binary file.
func parseNumstat(out string) ([]file, error) {
	var files []file

	for rec := range strings.SplitSeq(out, "\x00") {
		if rec == "" {
			continue
		}

		f := strings.SplitN(rec, "\t", 3)
		if len(f) != 3 {
			return nil, fmt.Errorf("git diff --numstat: %q", rec)
		}

		a, errA := strconv.Atoi(f[0])
		d, errD := strconv.Atoi(f[1])
		files = append(files, file{Path: f[2], Added: a, Deleted: d, Binary: errA != nil || errD != nil})
	}

	return files, nil
}

// changedLines are the added and removed lines of a git diff -U0, their + or - taken off.
func changedLines(diff string) []string {
	var lines []string

	inHunk := false

	for l := range strings.Lines(diff) {
		l = strings.TrimSuffix(l, "\n")

		switch {
		case strings.HasPrefix(l, "@@"):
			inHunk = true
		case !inHunk:
		case strings.HasPrefix(l, "+"), strings.HasPrefix(l, "-"):
			lines = append(lines, l[1:])
		}
	}

	return lines
}

var testMain = regexp.MustCompile(`(?m)^func TestMain\(`)

// hasTestMain says whether the file declares TestMain at HEAD, or at BASE when HEAD has it no longer.
func hasTestMain(s summary, p string) (bool, error) {
	for _, rev := range []string{s.Head, s.BaseSHA} {
		if out, err := git("cat-file", "-p", rev+":"+p); err == nil {
			if testMain.MatchString(out) {
				return true, nil
			}
		}
	}

	return false, nil
}

// holdsGo says whether dir holds a Go file at the commit.
func holdsGo(rev, dir string) (bool, error) {
	spec := rev + ":"
	if dir != "." {
		spec += dir
	}

	out, err := git("ls-tree", "--name-only", spec)
	if err != nil {
		return false, nil //nolint:nilerr // the dir is gone at the commit: no package there
	}

	for name := range strings.Lines(out) {
		if isGo(strings.TrimSpace(name)) {
			return true, nil
		}
	}

	return false, nil
}

func git(args ...string) (string, error) {
	var errb bytes.Buffer

	ctx, cancel := context.WithTimeout(runCtx, gitDeadline)
	defer cancel()

	c := exec.CommandContext(ctx, "git", args...)
	c.Stderr = &errb

	out, err := c.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}

	return string(out), nil
}

// shardCount is the line testshard ends the split package on.
var shardCount = regexp.MustCompile(`(?m)^testshard: \S+: (\d+) tests listed, (\d+) ran in \d+ shards$`)

// testPackages runs the packages whole under the test turn with test-fast's flags: through testshard when the split
// package is among them, else as one go test. It returns testshard's count of the split package ("N listed, N ran").
func testPackages(o options, pkgs []string, stdout, stderr io.Writer) (string, int) {
	if len(pkgs) == 0 {
		return "", 0
	}

	split := slices.Contains(pkgs, goPackage(splitDir))

	args := slices.Clone(o.turn)
	if split {
		args = append(append(append(args, o.shard...), "--"), o.flags...)
	} else {
		args = append(append(args, "go", "test"), o.flags...)
	}

	var out bytes.Buffer

	code := command(io.MultiWriter(stdout, &out), stderr, args[0], append(args[1:], pkgs...)...)
	if code != 0 || !split {
		return "", code
	}

	m := shardCount.FindStringSubmatch(out.String())
	if m == nil {
		fmt.Fprintln(stderr, "verify-changed: testshard printed no count of the cmd tests")
		return "", 1
	}

	return m[1] + " listed, " + m[2] + " ran", 0
}

// gitDeadline bounds a git call: each reads a small diff or a file.
const gitDeadline = time.Minute

// runDeadline bounds the whole run: the wait for the test turn (testturn gives up after 30m), the tests (test-fast's
// 25m and the build) or make verify, then vet and lint.
const runDeadline = 90 * time.Minute

// stopGrace is how long a command has, after the signal that ends it, to end what it started (testturn and testshard
// do within a few seconds) before it is killed.
const stopGrace = 10 * time.Second

// runCtx ends every command: on a signal that ends this run, with the signal as its cause, or at runDeadline.
var runCtx = context.Background()

// endedBy is runCtx's cause when a signal ended the run.
type endedBy struct{ sig os.Signal }

func (e endedBy) Error() string { return e.sig.String() }

// command runs a command to its end, its output to ours, and returns its exit status. When runCtx ends, the command is
// sent the signal that ended it (SIGINT at the deadline), which it passes on to what it started, and killed stopGrace
// later if it is still there.
func command(stdout, stderr io.Writer, name string, args ...string) int {
	if err := context.Cause(runCtx); err != nil {
		fmt.Fprintln(stderr, "verify-changed: stopped:", err)
		return 1
	}

	c := exec.CommandContext(runCtx, name, args...)
	c.Stdout, c.Stderr = stdout, stderr
	c.WaitDelay = stopGrace
	c.Cancel = func() error {
		var sig os.Signal = syscall.SIGINT
		if e, ok := errors.AsType[endedBy](context.Cause(runCtx)); ok {
			sig = e.sig
		}

		return c.Process.Signal(sig)
	}

	err := c.Run()
	if ee, ok := errors.AsType[*exec.ExitError](err); ok && ee.ExitCode() > 0 {
		return ee.ExitCode()
	} else if err != nil {
		fmt.Fprintln(stderr, "verify-changed:", name, err)
		return 1
	}

	return 0
}

// endOnSignal ends runCtx on an interrupt, a terminate or a hangup, or at runDeadline. The func returned stops it.
func endOnSignal() func() {
	ctx, end := context.WithCancelCause(context.Background())
	ctx, cancel := context.WithTimeout(ctx, runDeadline)
	runCtx = ctx

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)

	go func() {
		select {
		case s := <-sigs:
			end(endedBy{s})
		case <-ctx.Done():
		}
	}()

	return func() { signal.Stop(sigs); cancel(); end(nil) }
}
