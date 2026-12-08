package claim

import (
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeWorld is a repo and a worktree as maps: names to commit ids, ids to where they are, paths that are there.
type fakeWorld struct {
	commits map[string]string
	on      map[string]bool
	before  map[string]bool
	files   map[string]bool
	branch  string
	gitErr  error
	fsErr   error
}

func (w fakeWorld) Commit(name string) (string, error) { return w.commits[name], w.gitErr }

func (w fakeWorld) Where(id string) (string, bool, bool, error) {
	return w.branch, w.on[id], w.before[id], nil
}

func (w fakeWorld) Exists(p string) (bool, error) { return w.files[p], w.fsErr }

func world() fakeWorld {
	return fakeWorld{
		commits: map[string]string{"ba91ddb": "ba91ddb000", "627d481": "627d481000", "c0ffee12": "c0ffee1200"},
		on:      map[string]bool{"ba91ddb000": true, "627d481000": true},
		before:  map[string]bool{"627d481000": true},
		files:   map[string]bool{"cmd/tasks.go": true, "internal/claim": true},
		branch:  "zmina/t-1",
	}
}

func byFact(marks []Mark) map[string]Mark {
	out := map[string]Mark{}
	for _, m := range marks {
		out[m.Kind+" "+m.Fact] = m
	}

	return out
}

func TestCommitsAreMarkedByWhereGitHasThem(t *testing.T) {
	in := Input{Values: map[string]string{
		"done": "Built in ba91ddb on top of 627d481. Also commit c0ffee12 and commit deadbee1.",
		"artifacts": "record 8d733262df4d, packet b15bd3b4a3c0ac20c8775bc7551b1f15c97a69b4ce2ccb2590a4b1bf30ea5eea; " +
			"word facade, number 1234567",
	}, Order: []string{"done", "artifacts"}}

	got := byFact(Judge(in, world()))

	assert.Equal(t, Checked, got["commit ba91ddb"].State)
	assert.Equal(t, "on zmina/t-1 (git)", got["commit ba91ddb"].How)
	assert.Equal(t, Checked, got["commit 627d481"].State)
	assert.Contains(t, got["commit 627d481"].How, "before the task's fork")
	assert.Equal(t, Refuted, got["commit c0ffee12"].State, "in the repo, not on the branch")
	assert.Contains(t, got["commit c0ffee12"].How, "not on zmina/t-1")
	assert.Equal(t, Refuted, got["commit deadbee1"].State, "the line calls it a commit and git has none")

	// Hex that names no commit on a line that does not call it one is no claim; nor is a word or a number.
	for _, fact := range []string{"commit 8d733262df4d", "commit facade", "commit 1234567"} {
		_, ok := got[fact]
		assert.False(t, ok, fact)
	}
}

func TestACommitGitCannotTellOfStaysClaimed(t *testing.T) {
	w := world()
	w.gitErr = errors.New("ambiguous argument\nmore")

	got := Judge(Input{Values: map[string]string{"done": "commit ba91ddb"}, Order: []string{"done"}}, w)
	require.Len(t, got, 1)
	assert.Equal(t, Claimed, got[0].State)
	assert.Equal(t, "git could not tell: ambiguous argument", got[0].How)
}

func TestPathsAreMarkedWhenTheyLookLikeFiles(t *testing.T) {
	in := Input{Values: map[string]string{
		"done": "Changed `cmd/tasks.go:120-180`, internal/claim and cmd/skill.md#Tasks. See https://example.com/a/b.go " +
			"and <crew>/results/T-1/x.json, [the form](cmd/tasks.go). Verdict accept/reject on zmina/t-1; new file cmd/gone.go, ./missing.",
	}, Order: []string{"done"}}

	got := byFact(Judge(in, world()))

	assert.Equal(t, Checked, got["path cmd/tasks.go"].State)
	assert.Equal(t, Checked, got["path internal/claim"].State, "a directory that is there")
	assert.Equal(t, Refuted, got["path cmd/skill.md"].State)
	assert.Equal(t, Refuted, got["path cmd/gone.go"].State)
	assert.Equal(t, Refuted, got["path ./missing"].State, "an explicit start is a file")

	for _, fact := range []string{"path accept/reject", "path zmina/t-1", "path https://example.com/a/b.go", "path <crew>/results/T-1/x.json", "path the form](cmd/tasks.go"} {
		_, ok := got[fact]
		assert.False(t, ok, fact)
	}
}

func TestTestsClaimsAndCriteria(t *testing.T) {
	in := Input{
		Values: map[string]string{
			"summary": "make test and golangci-lint run are clean. The build failed once, then I fixed it.",
			"done":    "1. holds: task show prints marks\n- criterion 3: see above",
		},
		Order:    []string{"summary", "done"},
		Criteria: []string{"task show marks each fact", "the review packet lists what is only claimed", "make test passes"},
		Result:   true,
	}

	marks := Judge(in, world())
	got := byFact(marks)

	tests := got["tests make test and golangci-lint run are clean"]
	assert.Equal(t, Claimed, tests.State)
	assert.Equal(t, noCheck, tests.How)

	_, ok := got["tests The build failed once, then I fixed it"]
	assert.False(t, ok, "a sentence that says it failed is no claim of a pass")

	assert.Equal(t, Claimed, got["criterion task show marks each fact"].State, "named by its number")
	assert.Equal(t, NotAddressed, got["criterion the review packet lists what is only claimed"].State)
	assert.Equal(t, Claimed, got["criterion make test passes"].State, "named as criterion 3")

	// A checkpoint is no claim of done: its criteria are not marked.
	in.Result = false
	for _, m := range Judge(in, world()) {
		assert.NotEqual(t, KindCriterion, m.Kind)
	}

	// The done check's pass backs no tests claim it does not name all of, and meets the criterion that names its command; it
	// is a checked fact of its own.
	check := &Check{Run: "make test", Commit: "0123456789ab", Passed: true}
	over := byFact(Overlay(marks, in.Criteria, check, true))
	assert.Equal(t, Claimed, over["tests make test and golangci-lint run are clean"].State, "lint is no part of make test")
	assert.Contains(t, over["tests make test and golangci-lint run are clean"].How, "does not name its command")
	assert.Equal(t, MetByCheck, over["criterion make test passes"].State)
	assert.Equal(t, Claimed, over["criterion task show marks each fact"].State, "it does not name the check")
	assert.Equal(t, Checked, over["check make test"].State)
	assert.Contains(t, over["check make test"].How, "exit 0 at 01234567")

	// A check that found nothing backs nothing, and is no checked fact.
	nothing := byFact(Overlay(marks, in.Criteria, &Check{Run: "make test", Nothing: true}, true))
	assert.Equal(t, Claimed, nothing["tests make test and golangci-lint run are clean"].State)
	assert.Equal(t, Claimed, nothing["criterion make test passes"].State)
	assert.NotContains(t, nothing, "check make test")

	assert.Equal(t, marks, Overlay(marks, in.Criteria, nil, true))
}

// A sentence is backed by the check only when all it names is the check's command; any other check that passed backs none.
func TestACheckBacksOnlyTheTestsItNames(t *testing.T) {
	claimed := func(text string) Mark {
		t.Helper()

		ms := tests(text)
		require.Len(t, ms, 1, text)

		return ms[0]
	}

	for run, sentences := range map[string]map[string]string{
		"true": {
			"Integration tests passed":   Claimed,
			"golangci-lint run is clean": Claimed,
		},
		"make test": {
			"make test passes":             Checked,
			"make test and lint are clean": Claimed,
			"the integration tests pass":   Claimed,
			"integration test passes":      Claimed,
		},
		"go test ./...": {
			"go test ./... passed": Checked,
		},
	} {
		for sentence, want := range sentences {
			got := Overlay([]Mark{claimed(sentence)}, nil, &Check{Run: run, Commit: "abc", Passed: true}, false)
			assert.Equal(t, want, got[0].State, "%q under %q", sentence, run)
		}
	}
}

// Criterion marks are of the words they were saved against: a criterion changed, moved or taken off after the record does not
// take the old mark, nor the check's meeting of it.
func TestCriteriaMarksFollowTheirWords(t *testing.T) {
	marks := criteria("1. holds\n2. holds", []string{"independent security audit approved", "the docs say it"})
	check := &Check{Run: "true", Commit: "abc", Passed: true}

	// Replaced: the old mark is stale, the new criterion was never marked, and the check meets the new words only.
	got := Overlay(marks, []string{"true exits 0", "the docs say it"}, check, true)
	byState := map[string][]string{}

	for _, m := range got {
		if m.Kind == KindCriterion {
			byState[m.State] = append(byState[m.State], fmt.Sprintf("%d %s", m.N, m.Fact))
		}
	}

	assert.Equal(t, []string{"0 independent security audit approved"}, byState[Stale])
	assert.Equal(t, []string{"2 the docs say it"}, byState[Claimed])
	assert.Equal(t, []string{"1 true exits 0"}, byState[MetByCheck], "met by the check, as a criterion set after: not the audit")

	// Reordered: each mark goes where its words are now.
	got = Overlay(marks, []string{"the docs say it", "independent security audit approved"}, nil, true)
	assert.Equal(t, "independent security audit approved", got[0].Fact)
	assert.Equal(t, 2, got[0].N)
	assert.Equal(t, 1, got[1].N)
	assert.Len(t, got, 2)

	// Removed: stale, and nothing new.
	got = Overlay(marks, []string{"the docs say it"}, nil, true)
	assert.Equal(t, Stale, got[0].State)
	assert.Equal(t, "stale: criterion (independent security audit approved) · no longer a criterion of the task: its criteria were "+
		"changed after the record was saved", got[0].Line())
	assert.Len(t, got, 2)

	// A checkpoint's marks have no criteria, and none are added to them.
	assert.Empty(t, Overlay(nil, []string{"x"}, nil, false))
}

// A miss costs a probe as a hit does: many hex words that name no commit, or many words with a slash, ask the World a bounded
// number of times.
func TestProbesAreBounded(t *testing.T) {
	var text strings.Builder
	for i := range 1000 {
		fmt.Fprintf(&text, "abc%04x x/y%d\n", i, i)
	}

	w := &countingWorld{}
	assert.Empty(t, Judge(Input{Values: map[string]string{"done": text.String()}}, w))
	assert.Equal(t, maxCommitProbes, w.commits)
	assert.Equal(t, maxPathProbes, w.exists)
}

type countingWorld struct{ commits, exists int }

func (w *countingWorld) Commit(string) (string, error) { w.commits++; return "", nil }

func (w *countingWorld) Where(string) (string, bool, bool, error) { return "", false, false, nil }

func (w *countingWorld) Exists(string) (bool, error) { w.exists++; return false, nil }

// A command's dots are no full stop: go test ./... is one sentence, and ./... is no path.
func TestCommandsKeepTheirDots(t *testing.T) {
	ms := tests("Ran it. go test ./... passed. Then the v1.2 build is clean.")
	require.Len(t, ms, 2)
	assert.Equal(t, "go test ./... passed", ms[0].Fact)
	assert.Equal(t, "Then the v1.2 build is clean", ms[1].Fact)

	for _, word := range []string{"./...", "./", "../", "`./...`"} {
		assert.Empty(t, pathOf(word), word)
	}

	assert.Equal(t, "internal/claim/claim_test.go", pathOf("internal/claim/claim_test.go."))
	assert.Equal(t, "./bin/done-check", pathOf("./bin/done-check"))
}

func TestSortedAndTally(t *testing.T) {
	marks := []Mark{
		{Kind: KindPath, Fact: "a.go", State: Checked},
		{Kind: KindCriterion, Fact: "x", N: 1, State: NotAddressed},
		{Kind: KindTests, Fact: "tests pass", State: Claimed},
		{Kind: KindCommit, Fact: "abc1234", State: Refuted},
		{Kind: KindPath, Fact: "b.go", State: Checked},
	}

	sorted := Sorted(marks)
	assert.Equal(t, []string{Refuted, NotAddressed, Claimed, Checked, Checked},
		[]string{sorted[0].State, sorted[1].State, sorted[2].State, sorted[3].State, sorted[4].State})
	assert.Equal(t, "a.go", sorted[3].Fact, "stable within a mark")
	assert.Equal(t, "1 refuted · 1 not addressed · 1 claimed · 2 checked", Tally(marks))
	assert.Equal(t, `claimed: tests "tests pass" · `, sorted[2].Line())
	assert.Equal(t, "not addressed: criterion 1 (x) · ", sorted[1].Line())
	assert.True(t, sorted[0].Open())
	assert.False(t, sorted[3].Open())
}

// A check backs a sentence only by its whole command: a longer command that starts with its words, or a package under its
// path, was never run.
func TestACheckBacksOnlyItsWholeCommand(t *testing.T) {
	for run, sentences := range map[string]map[string]string{
		"make test": {
			"make test-fast passed": Claimed,
			"make test passed":      Checked,
			"`make test` passes":    Checked,
		},
		"go test ./internal": {
			"go test ./internal/claim passed": Claimed,
			"go test ./internal passed":       Checked,
		},
	} {
		for sentence, want := range sentences {
			marks := tests(sentence)
			require.Len(t, marks, 1, sentence)

			got := Overlay(marks, nil, &Check{Run: run, Commit: "abc1234", Passed: true}, false)
			assert.Equal(t, want, got[0].State, "%q under %q", sentence, run)
		}
	}
}

// A long sentence is kept and judged whole: what comes after its first 120 characters is no less a claim.
func TestALongClaimIsJudgedWhole(t *testing.T) {
	text := "make test passed " + strings.Repeat("very ", 24) + "and golangci-lint run is clean"

	marks := tests(text)
	require.Len(t, marks, 1)
	assert.Equal(t, text, marks[0].Fact)

	got := Overlay(marks, nil, &Check{Run: "make test", Commit: "abc1234", Passed: true}, false)
	assert.Equal(t, Claimed, got[0].State, "lint did not run")
	assert.Equal(t, `claimed: tests "`+clip(text, factMax)+`" · `+got[0].How, got[0].Line(), "clipped only when shown")
}

// A criterion is known by all its words: one changed after a long shared start does not keep the old mark, and two that share
// a long start each keep their own mark when they swap places.
func TestALongCriterionIsKnownByItsWholeWords(t *testing.T) {
	prefix := strings.Repeat("acceptance requirement ", 7)
	old := prefix + "security audit approved"

	marks := criteria("1. holds", []string{old})
	require.Len(t, marks, 1)
	assert.Equal(t, old, marks[0].Fact)

	got := Overlay(marks, []string{prefix + "true exits 0"}, &Check{Run: "true", Commit: "abc1234", Passed: true}, true)
	require.Len(t, got, 3)
	assert.Equal(t, Stale, got[0].State, "a changed criterion voids its old mark")
	assert.Equal(t, NotAddressed, got[1].State, "the new words were never marked, nor met by the check")

	a, b := prefix+"security audit approved", prefix+"the docs say it"
	marks = criteria("1. holds", []string{a, b})
	assert.Equal(t, Claimed, marks[0].State)
	assert.Equal(t, NotAddressed, marks[1].State)

	got = Overlay(marks, []string{b, a}, nil, true)
	require.Len(t, got, 2)
	assert.Equal(t, a, got[0].Fact)
	assert.Equal(t, 2, got[0].N, "the claimed mark follows its own words")
	assert.Equal(t, Claimed, got[0].State)
	assert.Equal(t, b, got[1].Fact)
	assert.Equal(t, 1, got[1].N)
	assert.Equal(t, NotAddressed, got[1].State)
}

// A criterion that asks more than the check's command passing is not met by it: the check proves no audit and no other command.
func TestACompoundCriterionIsNotMetByOneCommand(t *testing.T) {
	list := []string{
		"make test passes and independent security audit approved",
		"make test and golangci-lint run pass",
		"make test passes",
	}

	got := Overlay(criteria("1. holds\n2. holds\n3. holds", list), list, &Check{Run: "make test", Commit: "abc1234", Passed: true}, true)
	require.Len(t, got, 4)
	assert.Equal(t, Claimed, got[0].State, list[0])
	assert.Equal(t, Claimed, got[1].State, list[1])
	assert.Equal(t, MetByCheck, got[2].State, list[2])
	assert.Equal(t, Checked, got[3].State, "the check that ran is its own checked fact")
}

// A command is its exact text: whitespace inside its quotes is part of it. A check of test "a  b" = "a  b" that passed backs no
// sentence and meets no criterion that names test "a b" = "a  b", a command the shell runs otherwise (it fails); the criterion
// with the very command still is met.
func TestReview568QuotedWhitespaceIsCommandIdentity(t *testing.T) {
	run := `test "a  b" = "a  b"`
	other := `test "a b" = "a  b"`

	require.NoError(t, exec.Command("/bin/sh", "-c", run).Run())
	require.Error(t, exec.Command("/bin/sh", "-c", other).Run())

	check := &Check{Run: run, Commit: "abc1234", Passed: true}
	sentence := other + " passed"

	marks := tests(sentence)
	require.Len(t, marks, 1)
	assert.Equal(t, Claimed, Overlay(marks, nil, check, false)[0].State, "a different shell command that actually fails must not be certified")

	list := []string{sentence}
	assert.Equal(t, Claimed, Overlay(criteria("1. holds", list), list, check, true)[0].State, "quoted argument identity applies to criteria too")

	list = []string{run + " passes"}
	assert.Equal(t, MetByCheck, Overlay(criteria("1. holds", list), list, check, true)[0].State, "the very command, spaced as it ran")
}

// A sentence is its exact text too: one whose whitespace differs from the check's command names another command, which the
// check that passed says nothing of (test "a  b" = "a b" fails where test "a b" = "a b" passes). It stays claimed when saved and
// read back; the sentence spaced as the command ran is backed.
func TestReview579ASentenceIsItsExactText(t *testing.T) {
	pairs := [][2]string{
		{`test "a b" = "a b"`, `test "a  b" = "a b"`},
		{`test "a b" = "a b"`, "test \"a\tb\" = \"a b\""},
		{`test "a b" = "a b"`, "test \"a\u00a0b\" = \"a b\""},
		{`test "a b" = "a b"`, "test \"a\u2003b\" = \"a b\""},
		{`test " a" = " a"`, `test "  a" = " a"`},
		{`test "a " = "a "`, `test "a  " = "a "`},
		{`test "go test x" = "go test x"`, `test "go  test x" = "go test x"`},
	}

	for _, p := range pairs {
		run, other := p[0], p[1]

		require.NoError(t, exec.Command("/bin/sh", "-c", run).Run(), run)
		require.Error(t, exec.Command("/bin/sh", "-c", other).Run(), other)

		check := &Check{Run: run, Commit: "abc1234", Passed: true}

		marks := tests(other + " passed")
		require.Len(t, marks, 1, other)
		assert.Equal(t, other+" passed", marks[0].Fact, "kept as its exact text")

		encoded, err := json.Marshal(marks)
		require.NoError(t, err)

		var stored []Mark
		require.NoError(t, json.Unmarshal(encoded, &stored))
		assert.Equal(t, Claimed, Overlay(stored, nil, check, false)[0].State, "a different command that fails: %q", other)

		backed := &Check{Run: other, Commit: "abc1234", Passed: true}
		assert.Equal(t, Checked, Overlay(stored, nil, backed, false)[0].State, "the sentence spaced as its command ran: %q", other)
	}

	for _, space := range []string{"\n", "\r\n"} {
		run, other := `test "a b" = "a b"`, `test "a`+space+`b" = "a b"`
		for _, m := range Overlay(tests(other+" passed"), nil, &Check{Run: run, Passed: true}, false) {
			if m.Kind == KindTests {
				assert.NotEqual(t, Checked, m.State, m.Fact)
			}
		}
	}

	assert.Len(t, tests("make test passed.\nmake  test passed."), 2, "two sentences that differ in spacing are two")
	assert.Equal(t, "make test passed", tests("  make test passed \t")[0].Fact, "trimmed at the ends")
}

// A tests mark saved before a sentence was kept as its exact text had its whitespace folded: what it named is not known, so no
// check backs it, even one whose command its words now spell.
func TestReview579AFoldedMarkIsNotBacked(t *testing.T) {
	stored := []Mark{{Kind: KindTests, Fact: `test "a b" = "a b" passed`, State: Claimed, How: noCheck}}

	got := Overlay(stored, nil, &Check{Run: `test "a b" = "a b"`, Commit: "abc1234", Passed: true}, false)
	require.Len(t, got, 2)
	assert.Equal(t, Claimed, got[0].State)
	assert.Contains(t, got[0].How, "marked before zmina kept a sentence's exact text")
}

// A Unicode space at an end of the done check's command is a byte of its last (or first) word to /bin/sh, not a blank it
// skips: test "a<NBSP>" = a<NBSP> passes where test "a<NBSP>" = a fails. A sentence or criterion that names the command
// without it names the other command and stays claimed; the command byte for byte, plain or in backticks, is still backed,
// and so is one the check kept with blanks the shell skips at its ends.
func TestAUnicodeSpaceAtTheCommandsEdgeIsPartOfIt(t *testing.T) {
	for _, space := range []string{"\u00a0", "\u2003"} {
		pairs := [][2]string{
			{`test "a` + space + `" = a` + space, `test "a` + space + `" = a`},
			{space + `test a = a`, `test a = a`},
		}

		for _, p := range pairs {
			run, other := p[0], p[1]

			if !strings.HasPrefix(run, space) {
				require.NoError(t, exec.Command("/bin/sh", "-c", run).Run(), run)
				require.Error(t, exec.Command("/bin/sh", "-c", other).Run(), other)
			} else {
				require.Error(t, exec.Command("/bin/sh", "-c", run).Run(), "%q is no command to the shell", run)
			}

			check := &Check{Run: run, Commit: "abc1234", Passed: true}

			marks := tests(other + " passed")
			require.Len(t, marks, 1, other)
			assert.Equal(t, Claimed, Overlay(marks, nil, check, false)[0].State, "another command: %q under %q", other, run)

			list := []string{other + " passes"}
			assert.Equal(t, Claimed, Overlay(criteria("1. holds", list), list, check, true)[0].State,
				"a criterion naming another command: %q under %q", other, run)

			for _, said := range []string{run + " passed", "`" + run + "` passed"} {
				if strings.HasPrefix(said, space) {
					continue // a sentence is trimmed at its ends, so one that starts with the space cannot name this command
				}

				marks := tests(said)
				require.Len(t, marks, 1, said)
				assert.Equal(t, Checked, Overlay(marks, nil, check, false)[0].State, "the very command: %q", said)
			}
		}
	}

	check := &Check{Run: " \tmake test \n", Commit: "abc1234", Passed: true}
	assert.Equal(t, Checked, Overlay(tests("make test passed"), nil, check, false)[0].State, "blanks the shell skips")

	check = &Check{Run: "make test\r", Commit: "abc1234", Passed: true}
	assert.Equal(t, Claimed, Overlay(tests("make test passed"), nil, check, false)[0].State, "a carriage return is a byte of a word")
}

// A blank after a backslash at the end of the done check's command is a byte of its last word: test "a " = a\<SP> passes
// where test "a " = a\ fails. A sentence or criterion that names the command without it names the other command and stays
// claimed, a tab as a space; the command byte for byte is still backed. A command with a here-document keeps its blanks too,
// and one whose last backslash is followed by no blank is cut as before.
func TestABlankAfterABackslashAtTheCommandsEndIsPartOfIt(t *testing.T) {
	for _, blank := range []string{" ", "\t"} {
		run, other := `test "a`+blank+`" = a\`+blank, `test "a`+blank+`" = a\`

		require.NoError(t, exec.Command("/bin/sh", "-c", run).Run(), "%q", run)
		require.Error(t, exec.Command("/bin/sh", "-c", other).Run(), "%q", other)

		check := &Check{Run: run, Commit: "abc1234", Passed: true}

		marks := tests(other + " passed")
		require.Len(t, marks, 1, other)
		assert.Equal(t, Claimed, Overlay(marks, nil, check, false)[0].State, "another command: %q under %q", other, run)

		list := []string{other + " passes"}
		assert.Equal(t, Claimed, Overlay(criteria("1. holds", list), list, check, true)[0].State,
			"a criterion naming another command: %q under %q", other, run)

		for _, extra := range []string{"\n", " \n"} {
			marks := tests(other + " passed")
			check := &Check{Run: run + extra, Commit: "abc1234", Passed: true}
			assert.Equal(t, Claimed, Overlay(marks, nil, check, false)[0].State, "%q under %q", other, run+extra)
		}

		marks = tests("`" + run + "` passed")
		require.Len(t, marks, 1)
		assert.Equal(t, Checked, Overlay(marks, nil, check, false)[0].State, "the very command: %q", run)
	}

	heredoc := "test \"$(cat <<E\na\nE\n)\" = a \n"
	require.NoError(t, exec.Command("/bin/sh", "-c", heredoc).Run())
	assert.False(t, certifies(strings.TrimSpace(heredoc)+" passed", heredoc), "a here-document keeps its blanks")

	check := &Check{Run: `test "a\\" = a\\` + " \n", Commit: "abc1234", Passed: true}
	require.NoError(t, exec.Command("/bin/sh", "-c", check.Run).Run())
	assert.Equal(t, Claimed, Overlay(tests(`test "a\\" = a\\ passed`), nil, check, false)[0].State,
		"a backslash before the end blanks keeps them, even where the shell would not")
	assert.Equal(t, Checked, Overlay(tests(`make test\ passed`), nil, &Check{Run: `make test\`, Passed: true}, false)[0].State,
		"a backslash with no blank after it is cut as before")
}
