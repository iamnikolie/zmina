package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	baseSHA = "1111111111111111111111111111111111111111"
	headSHA = "2222222222222222222222222222222222222222"
)

// fix is a summary of a small cmd fix: narrow.
func fix(files ...file) summary {
	return summary{Base: "abc", BaseSHA: baseSHA, Head: headSHA, Ancestor: true, Files: files}
}

func goFile(p string, added, deleted int) file {
	return file{Path: p, Added: added, Deleted: deleted, PackageAtHead: true}
}

func TestDecideNarrowForASmallCmdFix(t *testing.T) {
	d := decide(fix(goFile("cmd/review.go", 5, 5), goFile("cmd/review_test.go", 30, 0),
		file{Path: "cmd/skill.md", Added: 2, Deleted: 1, PackageAtHead: true}))

	assert.Equal(t, decision{Narrow: true, Packages: []string{"./cmd"}}, d)
}

// A section of the reference holds no Go: it is tested where it is embedded and where it is held to the command tree.
func TestDecideNarrowTestsAReferenceTextWhereItIsRead(t *testing.T) {
	d := decide(fix(file{Path: "internal/reference/skill/skill_230_rules.md", Added: 2, Deleted: 1}))

	assert.Equal(t, decision{Narrow: true, Packages: []string{"./cmd", "./internal/cli/reading", "./internal/reference"}}, d)
}

func TestNarrowCommandChangesRunWholeTreeTests(t *testing.T) {
	for _, dir := range []string{"internal/cli", "internal/cli/ruling", "internal/cli/asking", "internal/cli/showing", "internal/cli/tasking", "internal/cli/working"} {
		d := decide(fix(goFile(dir+"/command.go", 1, 1)))
		assert.Equal(t, decision{Narrow: true, Packages: []string{"./cmd", "./" + dir}}, d)
	}
}

func TestDecideNarrowListsBothPackages(t *testing.T) {
	d := decide(fix(goFile("internal/route/route.go", 4, 2), goFile("cmd/route.go", 3, 1)))

	assert.Equal(t, decision{Narrow: true, Packages: []string{"./cmd", "./internal/route"}}, d)
}

func TestDecideFullWithTheFirstRuleThatFailed(t *testing.T) {
	small := goFile("cmd/review.go", 5, 5)

	six := make([]file, 6)
	for i := range six {
		six[i] = goFile(fmt.Sprintf("cmd/f%d.go", i), 1, 0)
	}

	for _, tc := range []struct {
		name string
		s    summary
		why  string
	}{
		{"no BASE", summary{Head: headSHA, Files: []file{small}}, "BASE missing"},
		{"BASE no commit", summary{Base: "nope", Head: headSHA}, "BASE nope is not a commit"},
		{"BASE not an ancestor", summary{Base: "abc", BaseSHA: baseSHA, Head: headSHA, Files: []file{small}},
			"BASE 111111111111 is not an ancestor of HEAD"},
		{"dirty tree", func() summary { s := fix(small); s.Dirty = true; return s }(), "tree not clean"},
		{"nothing changed", fix(), "nothing changed since BASE"},
		{"6 files", fix(six...), "6 files"},
		{"81 non-test lines", fix(goFile("cmd/review.go", 41, 40), goFile("cmd/review_test.go", 300, 0)),
			"81 non-test Go lines"},
		{"binary Go file", fix(file{Path: "cmd/x.go", Binary: true}), "cmd/x.go: lines not counted"},
		{"3 packages", fix(goFile("cmd/a.go", 1, 0), goFile("internal/x/x.go", 1, 0),
			file{Path: "README.md", Added: 1}), "3 packages"},
		{"Makefile", fix(file{Path: "Makefile", Added: 1}), "Makefile changed"},
		{"go.mod", fix(file{Path: "go.mod", Added: 1}), "go.mod changed"},
		{"go.sum", fix(file{Path: "go.sum", Added: 1}), "go.sum changed"},
		{".golangci.yml", fix(file{Path: ".golangci.yml", Added: 1}), ".golangci.yml changed"},
		{".github/", fix(file{Path: ".github/workflows/ci.yml", Added: 1}), ".github/workflows/ci.yml changed"},
		{"tools/", fix(goFile("tools/testshard/main.go", 1, 0)), "tools/testshard/main.go changed"},
		{"testdata/", fix(file{Path: "cmd/testdata/x.txt", Added: 1}), "cmd/testdata/x.txt changed"},
		{"nested testdata/", fix(file{Path: "internal/ui/testdata/a/b.json", Added: 1}),
			"internal/ui/testdata/a/b.json changed"},
		{"internal/task/", fix(goFile("internal/task/task.go", 1, 0)), "internal/task/task.go changed"},
		{"internal/crew/", fix(goFile("internal/crew/crew.go", 1, 0)), "internal/crew/crew.go changed"},
		{"internal/shift/state", fix(goFile("internal/shift/state_v2.go", 1, 0)), "internal/shift/state_v2.go changed"},
		{"TestMain", fix(file{Path: "cmd/main_test.go", Added: 1, TestMain: true, PackageAtHead: true}),
			"cmd/main_test.go has TestMain"},
		{"fake", fix(goFile("internal/shift/fake_tmux.go", 1, 0)), "internal/shift/fake_tmux.go changed (a fake file)"},
		{"harness", fix(goFile("cmd/harness_test.go", 1, 0)), "cmd/harness_test.go changed (a harness file)"},
		{"helper", fix(goFile("cmd/Helpers_test.go", 1, 0)), "cmd/Helpers_test.go changed (a helper file)"},
		{"exported declaration outside cmd", fix(file{Path: "internal/x/x.go", Added: 1, PackageAtHead: true,
			Exported: []string{"Shared", "Load"}}), "internal/x/x.go changes exported Shared"},
		{"a file that does not parse", fix(file{Path: "internal/x/x.go", Added: 1, PackageAtHead: true, Unparsed: true}),
			"internal/x/x.go does not parse"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := decide(tc.s)
			assert.False(t, d.Narrow)
			assert.Equal(t, tc.why, d.Why)
		})
	}
}

func TestDecideLetsUnexportedOrCmdDeclarationsAndTestLinesBe(t *testing.T) {
	d := decide(fix(
		goFile("internal/x/x.go", 2, 0),
		goFile("internal/x/x_test.go", 200, 0),
	))
	assert.Equal(t, decision{Narrow: true, Packages: []string{"./internal/x"}}, d)

	// gather looks for none in cmd; one there does not count even when it is given.
	d = decide(fix(file{Path: "cmd/x.go", Added: 1, PackageAtHead: true, Exported: []string{"Exported"}}))
	assert.True(t, d.Narrow)

	d = decide(fix(goFile("cmd/x.go", 40, 40)))
	assert.True(t, d.Narrow, "80 lines is narrow")
}

func TestDecideTestsNoDirWithoutGo(t *testing.T) {
	d := decide(fix(file{Path: "examples/crew.yaml", Added: 1}, goFile("cmd/x.go", 1, 1)))
	assert.Equal(t, decision{Narrow: true, Packages: []string{"./cmd"}}, d)

	d = decide(fix(file{Path: "main.go", Added: 1, PackageAtHead: true}))
	assert.Equal(t, []string{"."}, d.Packages)
}

func TestProofLine(t *testing.T) {
	s := fix()
	assert.Equal(t, "verify-changed: narrow at 222222222222 from 111111111111: ./cmd ./internal/x whole "+
		"(cmd: 12 listed, 12 ran); vet lint public-check fmt-check ok; make verify left to the merge gate",
		proof(s, decision{Narrow: true, Packages: []string{"./cmd", "./internal/x"}}, "12 listed, 12 ran"))
	assert.Equal(t, "verify-changed: narrow at 222222222222 from 111111111111: ./internal/x whole; "+
		"vet lint public-check fmt-check ok; make verify left to the merge gate",
		proof(s, decision{Narrow: true, Packages: []string{"./internal/x"}}, ""))
}

func TestParseNumstat(t *testing.T) {
	files, err := parseNumstat("3\t1\tcmd/a b.go\x00-\t-\tlogo.png\x00")
	require.NoError(t, err)
	assert.Equal(t, []file{{Path: "cmd/a b.go", Added: 3, Deleted: 1}, {Path: "logo.png", Binary: true}}, files)
}

func TestChangedLinesNumbersBothSides(t *testing.T) {
	diff := "diff --git a/x.go b/x.go\n--- a/x.go\n+++ b/x.go\n@@ -1 +1 @@\n-func A() {}\n+func B() {}\n" +
		"@@ -9,0 +10,2 @@\n+--- not a header\n+x\n@@ -20,3 +21,0 @@\n-a\n-b\n-c\n"
	removed, added := changedLines(diff)
	assert.Equal(t, map[int]bool{1: true, 20: true, 21: true, 22: true}, removed)
	assert.Equal(t, map[int]bool{1: true, 10: true, 11: true}, added)
}

// The exported declarations a change touches, by parsing both sides: what a line-by-line look misses (a grouped type,
// a signature over lines) counts, and what is not exported, or a body, does not.
func TestExportedChangesParsesBothSides(t *testing.T) {
	const before = `package x

type (
	inner struct{}
	Kept  struct {
		A int
	}
)

type Plain struct{}

func Shared(
	a int,
) error {
	return nil
}

func (s *store[K]) Load(k K) error { return nil }

func local() {}
`

	for _, tc := range []struct {
		name  string
		after string
		want  []string
	}{
		{"grouped exported type added", strings.Replace(before, "\tinner struct{}\n", "\tinner struct{}\n\tShared2 struct{}\n", 1),
			[]string{"Shared2"}},
		{"grouped exported type removed", strings.Replace(before, "\tKept  struct {\n\t\tA int\n\t}\n", "", 1),
			[]string{"Kept"}},
		{"grouped exported type's field changed", strings.Replace(before, "\t\tA int\n", "\t\tA string\n", 1),
			[]string{"Kept"}},
		{"plain type removed", strings.Replace(before, "type Plain struct{}\n", "", 1), []string{"Plain"}},
		{"signature changed on a later line", strings.Replace(before, "\ta int,\n", "\ta, b int,\n", 1),
			[]string{"Shared"}},
		{"method added", before + "\nfunc (s *store[K]) Store(k K) {}\n", []string{"Store"}},
		{"grouped unexported type changed", strings.Replace(before, "inner struct{}", "inner struct{ n int }", 1), nil},
		{"exported func's body changed", strings.Replace(before, "\treturn nil\n", "\treturn errNo\n", 1), nil},
		{"unexported func changed", strings.Replace(before, "func local() {}", "func local() { _ = 1 }", 1), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			commit := repo(t)
			base := commit(map[string]string{"internal/x/x.go": before, "internal/x/x_test.go": "package x\n"})
			commit(map[string]string{"internal/x/x.go": tc.after})

			s, err := gather(base)
			require.NoError(t, err)
			require.Len(t, s.Files, 1)
			assert.Equal(t, tc.want, s.Files[0].Exported)
			assert.False(t, s.Files[0].Unparsed)

			if tc.want == nil {
				assert.True(t, decide(s).Narrow)
			} else {
				assert.Equal(t, "internal/x/x.go changes exported "+tc.want[0], decide(s).Why)
			}
		})
	}
}

func TestExportedChangesFullWhenASideDoesNotParse(t *testing.T) {
	commit := repo(t)
	base := commit(map[string]string{"internal/x/x.go": "package x\n\nfunc a() {}\n"})
	commit(map[string]string{"internal/x/x.go": "package x\n\nfunc a() {\n"})

	s, err := gather(base)
	require.NoError(t, err)
	assert.Equal(t, "internal/x/x.go does not parse", decide(s).Why)
}

// repo makes a git repository in a temp dir, works in it for the test, and returns a commit func.
func repo(t *testing.T) func(files map[string]string) string {
	t.Helper()

	dir := t.TempDir()
	t.Chdir(dir)

	for _, args := range [][]string{{"init", "-q"}, {"config", "user.email", "alex@example.com"},
		{"config", "user.name", "alex"}, {"config", "commit.gpgsign", "false"}} {
		gitT(t, args...)
	}

	return func(files map[string]string) string {
		for p, content := range files {
			if content == "" {
				require.NoError(t, os.Remove(p))
				continue
			}

			require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
			require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
		}

		gitT(t, "add", "-A")
		gitT(t, "commit", "-q", "-m", "change")

		return strings.TrimSpace(gitT(t, "rev-parse", "HEAD"))
	}
}

func gitT(t *testing.T, args ...string) string {
	t.Helper()

	out, err := exec.Command("git", args...).CombinedOutput()
	require.NoError(t, err, "git %v: %s", args, out)

	return string(out)
}

func TestGatherReadsTheDiff(t *testing.T) {
	commit := repo(t)
	base := commit(map[string]string{
		"main.go":              "package main\n\nfunc main() {}\n",
		"internal/x/x.go":      "package x\n\nfunc a() {}\n",
		"internal/x/old.go":    "package x\n",
		"internal/x/x_test.go": "package x\n",
		"cmd/main_test.go":     "package cmd\n",
		"docs/a.md":            "a\n",
	})
	head := commit(map[string]string{
		"internal/x/x.go":   "package x\n\nfunc a() {}\n\nfunc Shared() {}\n",
		"internal/x/old.go": "",
		"cmd/main_test.go":  "package cmd\n\nfunc TestMain(m *testing.M) {}\n",
		"docs/a.md":         "b\n",
	})

	s, err := gather(base[:8])
	require.NoError(t, err)

	assert.Equal(t, base, s.BaseSHA)
	assert.Equal(t, head, s.Head)
	assert.True(t, s.Ancestor)
	assert.False(t, s.Dirty)
	assert.Equal(t, []file{
		{Path: "cmd/main_test.go", Added: 2, TestMain: true, PackageAtHead: true},
		{Path: "docs/a.md", Added: 1, Deleted: 1},
		{Path: "internal/x/old.go", Deleted: 1, PackageAtHead: true},
		{Path: "internal/x/x.go", Added: 2, PackageAtHead: true, Exported: []string{"Shared"}},
	}, s.Files)

	assert.Equal(t, "3 packages", decide(s).Why)
}

func TestSharedCodeRunsConsumerTests(t *testing.T) {
	for _, tc := range []struct {
		dir    string
		narrow bool
	}{
		{"internal/cli/ops/assign", false},
		{"internal/localnode", false},
		{"internal/cli/tasking", true}, // cmd runs its integration tests
	} {
		t.Run(tc.dir, func(t *testing.T) {
			commit := repo(t)
			path := tc.dir + "/pick.go"
			base := commit(map[string]string{path: "package sample\nfunc pick() int { return 1 }\n"})
			commit(map[string]string{path: "package sample\nfunc pick() int { return 2 }\n"})
			s, err := gather(base)
			require.NoError(t, err)
			d := decide(s)
			assert.Equal(t, tc.narrow, d.Narrow, d.Why)
			if tc.narrow {
				assert.Contains(t, d.Packages, "./cmd")
			}
		})
	}
}

func TestGatherSeesNoBaseAForeignBaseAndADirtyTree(t *testing.T) {
	commit := repo(t)
	first := commit(map[string]string{"cmd/a.go": "package cmd\n"})
	commit(map[string]string{"cmd/a.go": "package cmd\n\nvar a = 1\n"})

	s, err := gather("")
	require.NoError(t, err)
	assert.Equal(t, "BASE missing", decide(s).Why)

	s, err = gather("no-such-ref")
	require.NoError(t, err)
	assert.Equal(t, "BASE no-such-ref is not a commit", decide(s).Why)

	// A commit on another branch is no ancestor of HEAD.
	gitT(t, "checkout", "-q", "-b", "other", first)
	other := commit(map[string]string{"cmd/b.go": "package cmd\n"})
	gitT(t, "checkout", "-q", "-")

	s, err = gather(other)
	require.NoError(t, err)
	assert.Equal(t, "BASE "+other[:12]+" is not an ancestor of HEAD", decide(s).Why)

	s, err = gather(first)
	require.NoError(t, err)
	assert.True(t, decide(s).Narrow)

	require.NoError(t, os.WriteFile("untracked.txt", []byte("x"), 0o644))

	s, err = gather(first)
	require.NoError(t, err)
	assert.Equal(t, "tree not clean", decide(s).Why)
}

// fakeTurn is a test turn that prints the command it was given and testshard's count, and exits with code.
func fakeTurn(t *testing.T, code int) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), "turn")
	script := fmt.Sprintf("#!/bin/sh\necho \"ran: $*\"\necho 'testshard: example.com/m/cmd: 7 tests listed, 7 ran in 3 shards'\nexit %d\n", code)
	require.NoError(t, os.WriteFile(p, []byte(script), 0o755))

	return p
}

func TestTestPackagesUsesTestFastsCommands(t *testing.T) {
	o := options{
		turn:  []string{fakeTurn(t, 0)},
		shard: strings.Fields("go tool testshard -split ./cmd=3 -weights w"),
		flags: []string{"-timeout=25m"},
	}

	var out, errb bytes.Buffer

	count, code := testPackages(o, []string{"./cmd", "./internal/x"}, &out, &errb)
	require.Equal(t, 0, code, errb.String())
	assert.Equal(t, "7 listed, 7 ran", count)
	assert.Contains(t, out.String(), "ran: go tool testshard -split ./cmd=3 -weights w -- -timeout=25m ./cmd ./internal/x\n")

	out.Reset()

	count, code = testPackages(o, []string{"./internal/x"}, &out, &errb)
	require.Equal(t, 0, code)
	assert.Empty(t, count)
	assert.Contains(t, out.String(), "ran: go test -timeout=25m ./internal/x\n")
	assert.NotContains(t, out.String(), "-race")

	o.turn = []string{fakeTurn(t, 75)}
	_, code = testPackages(o, []string{"./cmd"}, &out, &errb)
	assert.Equal(t, 75, code, "the turn's exit status is the run's")
}

// The Makefile hands verifychanged test-fast's own commands and flags, named once.
func TestMakefileSharesTestFastsFlags(t *testing.T) {
	data, err := os.ReadFile("../../Makefile")
	require.NoError(t, err)

	mk := string(data)
	assert.Regexp(t, regexp.MustCompile(`(?m)^test-fast:\n\t\$\(TURN\) \$\(SHARD\) -- \$\(FAST\) \./\.\.\.$`), mk)
	assert.Regexp(t, regexp.MustCompile(`(?m)^verify-changed:\n\tgo run \./tools/verifychanged -base '\$\(BASE\)' `+
		`-turn '\$\(TURN\)' -shard '\$\(SHARD\)' -flags '\$\(FAST\)'`), mk)
	assert.NotContains(t, mk[strings.Index(mk, "SHARD :="):strings.Index(mk, "verify-changed:")], "-race")
}

func TestCommandEndsAtTheDeadlineAndStartsNoneAfter(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	runCtx = ctx

	t.Cleanup(func() { runCtx = context.Background() })

	var out, errb bytes.Buffer

	start := time.Now()
	code := command(&out, &errb, "sh", "-c", "trap 'echo got INT; kill $!; exit 3' INT; sleep 10 & wait")
	assert.Equal(t, 3, code, errb.String())
	assert.Equal(t, "got INT\n", out.String(), "the deadline sends SIGINT")
	assert.Less(t, time.Since(start), 5*time.Second)

	code = command(&out, &errb, "true")
	assert.Equal(t, 1, code)
	assert.Contains(t, errb.String(), "verify-changed: stopped: context deadline exceeded")
}
