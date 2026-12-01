package claim

import (
	"errors"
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

	// The done check's pass backs the tests claim and meets the criterion that names its command.
	over := byFact(Overlay(marks, in.Criteria, &Check{Run: "make test", Commit: "0123456789ab", Passed: true}))
	assert.Equal(t, Checked, over["tests make test and golangci-lint run are clean"].State)
	assert.Contains(t, over["tests make test and golangci-lint run are clean"].How, "make test exited 0 at 01234567")
	assert.Equal(t, MetByCheck, over["criterion make test passes"].State)
	assert.Equal(t, Claimed, over["criterion task show marks each fact"].State, "it does not name the check")

	// A check that found nothing backs nothing.
	nothing := byFact(Overlay(marks, in.Criteria, &Check{Run: "make test", Nothing: true}))
	assert.Equal(t, Claimed, nothing["tests make test and golangci-lint run are clean"].State)
	assert.Equal(t, Claimed, nothing["criterion make test passes"].State)

	assert.Equal(t, marks, Overlay(marks, in.Criteria, nil))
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
