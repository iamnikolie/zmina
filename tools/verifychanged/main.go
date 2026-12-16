// Command verifychanged is what a fix round runs once at its final commit, make verify-changed BASE=<reviewed head>:
// it reads git diff BASE..HEAD and either tests the packages the fix touched (narrow) or runs make verify (full).
//
// Narrow is when every rule holds: BASE is given and an ancestor of HEAD; the tree is clean; at most 5 files changed,
// tests included; at most 80 lines of non-test Go changed (added and removed); at most 2 package dirs (a file that is
// not Go counts for its dir). Production changes in internal/cli and its areas also run the whole-tree tests in cmd.
// Shared CLI operations and internal packages without local tests need the full consumer suite.
// Embedded texts run the packages in textsTestedBy. No Makefile,
// go.mod, go.sum, .golangci.yml, .github/, tools/, any
// testdata/, internal/task/, internal/crew/, internal/shift/state*.go (the stored formats), no file with TestMain or
// named *fake*, *harness* or *helper*; outside cmd, no changed line in an exported declaration (a helper other
// packages share): a func's or method's signature, a type spec, grouped or not, found by parsing the file on both
// sides. Narrow runs the touched packages whole, once, under the machine's test turn with test-fast's flags (cmd
// through testshard with test-fast's split and weights, so its shards are the same go test runs as make verify's),
// then make vet lint public-check fmt-check, and prints one proof line last:
//
//	verify-changed: narrow at <head12> from <base12>: ./cmd ./internal/x whole (cmd: N listed, N ran); vet lint public-check fmt-check ok; make verify left to the merge gate
//
// Full prints verify-changed: full at <head12>: <the first rule that failed> and runs make verify.
//
// The Makefile hands it test-fast's own commands and flags (-turn, -shard, -flags), so the two cannot drift. It never
// edits the tree and never runs the race detector: that stays in make test, before a push. Other dependents of a touched
// package are not run; go vet ./... still builds them, and the merge gate's make verify runs them.
//
// Same runs are not always cached runs: go keeps a test result only while every file and dir of the module the test
// read has the mtime and size it had and every variable it looked up has the value it had, $TMPDIR among them, in the
// same package dir. testshard keeps the test turn's slot and a session's ids out of go test's environment; a run after
// another one at the same commit, in the same dir with the same $TMPDIR and no other commit checked out there in
// between, is cached. File times are left as git wrote them: set to stand for content, a lost record of them handed a
// changed file an old time and go a stale pass.
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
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
	Exported       []string // a non-test Go file outside cmd: the exported declarations its changed lines are in
	Unparsed       bool     // such a file does not parse at BASE or at HEAD, so its declarations are not known
	TestMain       bool     // a Go file that declares TestMain at HEAD, or at BASE when it is gone
	PackageAtHead  bool     // its dir holds Go files at HEAD
	NoLocalTests   bool     // production Go in an internal package without any test files at HEAD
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

		if f.Unparsed {
			return full("%s does not parse", f.Path)
		}

		if len(f.Exported) > 0 {
			return full("%s changes exported %s", f.Path, f.Exported[0])
		}

		// A private change in a shared operation can affect multiple areas.
		// An internal package with no tests would otherwise pass without
		// exercising a single consumer. Command areas also run cmd below.
		if isGo(f.Path) && strings.HasPrefix(f.Path, "internal/cli/ops/") {
			return full("%s changes a shared CLI operation", f.Path)
		}
		if f.NoLocalTests && (!strings.HasPrefix(f.Path, "internal/cli/") || strings.HasPrefix(f.Path, "internal/cli/clitest/")) {
			return full("%s has no local tests", path.Dir(f.Path))
		}
	}

	var pkgs []string

	add := func(dir string) {
		p := goPackage(dir)
		if !slices.Contains(pkgs, p) {
			pkgs = append(pkgs, p)
		}
	}
	for _, f := range s.Files {
		dir := path.Dir(f.Path)
		if f.PackageAtHead {
			add(dir)
		}
		for _, d := range textsTestedBy[dir] {
			add(d)
		}
		// Several areas are exercised exclusively by cmd's integration tests.
		if isGo(f.Path) && !isTest(f.Path) && (dir == "internal/cli" || strings.HasPrefix(dir, "internal/cli/")) {
			add(splitDir)
		}
	}

	slices.Sort(pkgs)

	return decision{Narrow: true, Packages: pkgs}
}

func isGo(p string) bool   { return strings.HasSuffix(p, ".go") }
func isTest(p string) bool { return strings.HasSuffix(p, "_test.go") }

// textsTestedBy are the dirs of embedded texts that hold no Go, with the packages whose tests read them: a change to the
// reference is tested where it is embedded and where it is checked against the command tree.
var textsTestedBy = map[string][]string{
	"internal/reference/skill": {"cmd", "internal/cli/reading", "internal/reference"},
	"internal/reference/roles": {"cmd", "internal/cli/reading", "internal/reference"},
}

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
			if f.Exported, f.Unparsed, err = exportedChanges(s, f.Path); err != nil {
				return s, err
			}
		}

		hasGo, hasTests := packageFiles(s.Head, dir)
		f.PackageAtHead = hasGo
		f.NoLocalTests = !hasTests && isGo(f.Path) && !isTest(f.Path) && strings.HasPrefix(f.Path, "internal/")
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

// hunk is a @@ -a,b +c,d @@ line of a diff.
var hunk = regexp.MustCompile(`(?m)^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

// changedLines are the lines a git diff -U0 removes (numbered at BASE) and adds (numbered at HEAD).
func changedLines(diff string) (removed, added map[int]bool) {
	removed, added = map[int]bool{}, map[int]bool{}

	span := func(start, count string, into map[int]bool) {
		from, _ := strconv.Atoi(start)

		n := 1
		if count != "" {
			n, _ = strconv.Atoi(count)
		}

		for l := from; l < from+n; l++ {
			into[l] = true
		}
	}

	for _, m := range hunk.FindAllStringSubmatch(diff, -1) {
		span(m[1], m[2], removed)
		span(m[3], m[4], added)
	}

	return removed, added
}

// exportedChanges names the exported declarations the diff's lines are in: a removed line in one at BASE, an added
// line in one at HEAD. unparsed is a side of the file that is there and does not parse.
func exportedChanges(s summary, p string) (names []string, unparsed bool, err error) {
	diff, err := git("diff", "-U0", "--no-renames", "--no-color", "--no-ext-diff", s.BaseSHA, s.Head, "--", p)
	if err != nil {
		return nil, false, err
	}

	removed, added := changedLines(diff)

	for _, side := range []struct {
		rev   string
		lines map[int]bool
	}{{s.BaseSHA, removed}, {s.Head, added}} {
		if len(side.lines) == 0 {
			continue
		}

		src, err := git("cat-file", "-p", side.rev+":"+p)
		if err != nil {
			return nil, false, err
		}

		decls, err := exportedDecls(src)
		if err != nil {
			return nil, true, nil //nolint:nilerr // a file that does not parse is a full run, not an error of this one
		}

		for _, d := range decls {
			for l := d.from; l <= d.to; l++ {
				if side.lines[l] && !slices.Contains(names, d.name) {
					names = append(names, d.name)
					break
				}
			}
		}
	}

	return names, false, nil
}

// decl is an exported declaration and the lines it spans: a func or method from its first line to the end of its
// signature (the body is not shared), a type spec whole (grouped or not, its fields are what others use).
type decl struct {
	name     string
	from, to int
}

func exportedDecls(src string) ([]decl, error) {
	fset := token.NewFileSet()

	f, err := parser.ParseFile(fset, "", src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}

	var decls []decl

	line := func(p token.Pos) int { return fset.Position(p).Line }

	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if d.Name.IsExported() {
				decls = append(decls, decl{d.Name.Name, line(d.Pos()), line(d.Type.End())})
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				if ts, ok := spec.(*ast.TypeSpec); ok && ts.Name.IsExported() {
					from := line(ts.Pos())
					if !d.Lparen.IsValid() {
						from = line(d.Pos()) // type X ...: the keyword's line is the declaration's
					}

					decls = append(decls, decl{ts.Name.Name, from, line(ts.End())})
				}
			}
		}
	}

	return decls, nil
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

// packageFiles reports whether the package and any of its tests exist at rev.
func packageFiles(rev, dir string) (hasGo, hasTests bool) {
	spec := rev + ":"
	if dir != "." {
		spec += dir
	}
	out, err := git("ls-tree", "--name-only", spec)
	if err != nil {
		return false, false // a removed directory has no package at HEAD
	}
	for line := range strings.Lines(out) {
		name := strings.TrimSpace(line)
		hasGo = hasGo || isGo(name)
		hasTests = hasTests || isTest(name)
	}
	return hasGo, hasTests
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

// shardCount is testshard's count line of the split package, after its shard lines and before its slowest tests.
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
