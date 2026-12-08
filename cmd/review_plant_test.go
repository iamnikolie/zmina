package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/plant"
)

// plantKey is the loop with verify and a plant in every two round-1 reviews.
const plantKey = "auto_review: {verify: on, plant: 2}\n"

// limitGo is the work's file: its one comparison is where the plant goes.
const limitGo = "package api\n\nfunc ok(n int) bool { return n < 3 }\n"

// drawFirst has every draw of the plant take its first choice: the first review of a window is planted, at the first place.
func drawFirst(t *testing.T) {
	t.Helper()

	was := plantDraw
	plantDraw = func(int) int { return 0 }

	t.Cleanup(func() { plantDraw = was })
}

// codeTask is workTask with limitGo committed in the worktree; it returns the task's id and worktree.
func codeTask(t *testing.T, file, role string) (id, wt string) {
	t.Helper()

	id = workTask(t, file, role)
	wt = readTask(t, file, id).Worktree

	require.NoError(t, os.WriteFile(filepath.Join(wt, "limit.go"), []byte(limitGo), 0o600))
	gitIn(t, wt, "add", ".")
	gitIn(t, wt, "commit", "-q", "-m", "limit")

	return id, wt
}

func plantOf(t *testing.T, file, review string) plantRecord {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join(filepath.Dir(file), "plants", review+".json"))
	require.NoError(t, err)

	var r plantRecord
	require.NoError(t, json.Unmarshal(raw, &r))

	return r
}

// The first round-1 review of a window reads a copy with the defect in it, named as a worktree is; the work and its repository
// are as the author left them, and the review's task show says nothing of a plant. The next review of the window reads the work.
func TestAPlantedReviewReadsACopy(t *testing.T) {
	drawFirst(t)

	file := verifyCrew(t, plantKey)
	repo := filepath.Join(filepath.Dir(file), "api")
	id, wt := codeTask(t, file, "dev")
	head := gitIn(t, wt, "rev-parse", "HEAD")
	refs := gitIn(t, repo, "for-each-ref")

	closeAs(t, file, "dev", id)

	copyDir := filepath.Join(filepath.Dir(file), "worktrees", "api-T-2")
	rev := readTask(t, file, "T-2")
	require.NotNil(t, rev.Review)
	assert.Equal(t, head, rev.Review.Head, "the review is of the work's head")
	assert.Contains(t, rev.Asked, fmt.Sprintf("The work: worktree %s, branch %s from main: git -C %s diff 'main'...HEAD\n", copyDir,
		readTask(t, file, id).Branch, quoteCommandArg(copyDir)))
	assert.NotContains(t, rev.Asked, wt)

	r := plantOf(t, file, "T-2")
	assert.Equal(t, plant.Plant{File: "limit.go", Line: 3, Kind: "lt-to-le", Before: "func ok(n int) bool { return n < 3 }",
		After: "func ok(n int) bool { return n <= 3 }"}, r.Plant)
	assert.Equal(t, "T-2", r.Review)
	assert.Equal(t, id, r.Of)
	assert.Equal(t, "reviewer", r.Seat)
	assert.Equal(t, "gpt-6", r.Model)
	assert.Equal(t, "codex", r.Family)
	assert.Equal(t, copyDir, r.Copy)
	assert.Equal(t, head, r.Head)
	assert.Empty(t, r.Outcome)

	assert.Equal(t, r.Planted, gitIn(t, copyDir, "rev-parse", "HEAD"))
	assert.Contains(t, gitIn(t, copyDir, "diff", "main...HEAD"), "+func ok(n int) bool { return n <= 3 }")
	assert.Equal(t, gitIn(t, wt, "rev-parse", "HEAD~1"), gitIn(t, copyDir, "rev-parse", "HEAD~1"), "the head amended, over its parent")

	got, err := os.ReadFile(filepath.Join(wt, "limit.go"))
	require.NoError(t, err)
	assert.Equal(t, limitGo, string(got), "the work is untouched")
	assert.Equal(t, head, gitIn(t, wt, "rev-parse", "HEAD"))
	assert.Equal(t, refs, gitIn(t, repo, "for-each-ref"), "no ref of the work's repository moved")
	assert.Error(t, exec.Command("git", "-C", repo, "cat-file", "-e", r.Planted).Run(), "the planted commit is only in the copy")
	assert.NoDirExists(t, filepath.Join(filepath.Dir(file), "worktrees", ".plant-"+id), "the temporary path is gone")

	show, _, err := zm(t, file, "task", "show", "T-2")
	require.NoError(t, err)
	assert.NotContains(t, show, "plant")

	// The second review of the window: taken, so it reads the work.
	id2, wt2 := codeTask(t, file, "dev")
	closeAs(t, file, "dev", id2)

	rev2 := readTask(t, file, "T-4")
	require.NotNil(t, rev2.Review)
	assert.Contains(t, rev2.Asked, "The work: worktree "+wt2+",")
	assert.NoFileExists(t, filepath.Join(filepath.Dir(file), "plants", "T-4.json"))

	raw, err := os.ReadFile(filepath.Join(filepath.Dir(file), "plants", "count.json"))
	require.NoError(t, err)
	assert.JSONEq(t, `{"seen": 2, "window": 0}`, string(raw))
}

// Without the key, or with nothing in the change to plant in, the review reads the work and nothing is recorded.
func TestNoPlantWithoutTheKeyOrALineToPlantIn(t *testing.T) {
	drawFirst(t)

	file := verifyCrew(t, "auto_review: {verify: on}\n")
	id, wt := codeTask(t, file, "dev")
	closeAs(t, file, "dev", id)
	assert.Contains(t, readTask(t, file, "T-2").Asked, "The work: worktree "+wt+",")
	assert.NoDirExists(t, filepath.Join(filepath.Dir(file), "plants"))

	file = verifyCrew(t, plantKey)
	id = workTask(t, file, "dev")
	closeAs(t, file, "dev", id)
	assert.Contains(t, readTask(t, file, "T-2").Asked, "The work: worktree "+readTask(t, file, id).Worktree+",")
	assert.NoFileExists(t, filepath.Join(filepath.Dir(file), "plants", "T-2.json"))

	raw, err := os.ReadFile(filepath.Join(filepath.Dir(file), "plants", "count.json"))
	require.NoError(t, err)
	assert.JSONEq(t, `{"seen": 1}`, string(raw), "counted, and the window left open")
}

// The doctor's review line says one review in how many is planted.
func TestDoctorSaysPlantIsOn(t *testing.T) {
	file := testCrew(t, reviewSeats+"  alex: {}\n"+verifyRoutes+"auto_review: {verify: on, plant: 10}\n")

	var got []string

	checkReview(mustCrew(t, file), func(name, level, format string, args ...any) {
		got = append(got, name+" "+level+" "+fmt.Sprintf(format, args...))
	})

	assert.Contains(t, got, "review ok auto_review: 2 rounds · first reviewer, again dev2, dev, alex · verify on (a reject's findings are "+
		"checked by another seat of the rule before the author gets them) · plant 1 in 10 (a round-1 review reads a copy with a known "+
		"defect; the catches are scored in zmina usage)")
}
