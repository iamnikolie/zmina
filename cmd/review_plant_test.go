package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/doctor"
	"github.com/iamnikolie/zmina/internal/plant"
	"github.com/iamnikolie/zmina/internal/review"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/usage"
)

// plantKey is the loop with verify and a plant in every two round-1 reviews.
const plantKey = "auto_review: {verify: on, plant: 2}\n"

// limitGo is the work's file: its one comparison is where the plant goes.
const limitGo = "package api\n\nfunc ok(n int) bool { return n < 3 }\n"

// drawFirst has every draw of the plant take its first choice: the first review of a window is planted, at the first place.
func drawFirst(t *testing.T) {
	t.Helper()

	was, key := plantDraw, plantCopyKey
	plantDraw = func(int) int { return 0 }
	plantCopyKey = func() string { return "k1" }

	t.Cleanup(func() { plantDraw, plantCopyKey = was, key })
}

// copyOf is where the review copy of the work in worktree wt is made (plantCopyKey k1): named as the work's worktree.
func copyOf(file, wt string) string {
	return filepath.Join(filepath.Dir(file), "worktrees", ".review", "k1", filepath.Base(wt))
}

// codeTask is workTask with limitGo committed in the worktree; it returns the task's id and worktree.
func codeTask(t *testing.T, file, role string) (id, wt string) {
	t.Helper()

	id = workTask(t, file, role)
	wt = readTask(t, file, id).Worktree

	require.NoError(t, os.WriteFile(filepath.Join(wt, "limit.go"), []byte(limitGo), 0o600))
	testgit.Run(t, wt, "add", ".")
	testgit.Run(t, wt, "commit", "-q", "-m", "limit")

	return id, wt
}

// plantOf is the plant record of review, open or done.
func plantOf(t *testing.T, file, rev string) review.PlantRecord {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join(filepath.Dir(file), "plants", rev+".json"))
	if os.IsNotExist(err) {
		raw, err = os.ReadFile(filepath.Join(filepath.Dir(file), "plants", "done", rev+".json"))
	}

	require.NoError(t, err)

	var r review.PlantRecord
	require.NoError(t, json.Unmarshal(raw, &r))

	return r
}

// The first round-1 review of a window reads a copy with the defect in it, named as the work's worktree and on the work's branch,
// its path naming no review; the work and its repository are as the author left them, and the review's task show says nothing of
// a plant. The next review of the window reads the work.
func TestAPlantedReviewReadsACopy(t *testing.T) {
	drawFirst(t)

	file := verifyCrew(t, plantKey)
	repo := filepath.Join(filepath.Dir(file), "api")
	id, wt := codeTask(t, file, "dev")
	head := testgit.Run(t, wt, "rev-parse", "HEAD")
	refs := testgit.Run(t, repo, "for-each-ref")

	closeAs(t, file, "dev", id)

	copyDir := copyOf(file, wt)
	rev := readTask(t, file, "T-2")
	require.NotNil(t, rev.Review)
	assert.Equal(t, head, rev.Review.Head, "the review is of the work's head")
	assert.Contains(t, rev.Asked, fmt.Sprintf("The work: worktree %s, branch %s from main: git -C %s diff 'main'...HEAD\n", copyDir,
		readTask(t, file, id).Branch, txt.QuoteArg(copyDir)))
	assert.NotContains(t, rev.Asked, wt+",")
	assert.NotContains(t, copyDir, "T-2", "the path names no review")
	assert.Equal(t, filepath.Base(wt), filepath.Base(copyDir))
	assert.Equal(t, readTask(t, file, id).Branch, testgit.Run(t, copyDir, "branch", "--show-current"), "on the work's branch")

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

	assert.Equal(t, r.Planted, testgit.Run(t, copyDir, "rev-parse", "HEAD"))
	assert.Contains(t, testgit.Run(t, copyDir, "diff", "main...HEAD"), "+func ok(n int) bool { return n <= 3 }")
	assert.Equal(t, testgit.Run(t, wt, "rev-parse", "HEAD~1"), testgit.Run(t, copyDir, "rev-parse", "HEAD~1"), "the head amended, over its parent")

	got, err := os.ReadFile(filepath.Join(wt, "limit.go"))
	require.NoError(t, err)
	assert.Equal(t, limitGo, string(got), "the work is untouched")
	assert.Equal(t, head, testgit.Run(t, wt, "rev-parse", "HEAD"))
	assert.Equal(t, refs, testgit.Run(t, repo, "for-each-ref"), "no ref of the work's repository moved")
	assert.Error(t, exec.Command("git", "-C", repo, "cat-file", "-e", r.Planted).Run(), "the planted commit is only in the copy")
	assert.NoFileExists(t, filepath.Join(filepath.Dir(file), "plants", "pending", id+".json"), "the pending plant is the review's now")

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

	doctor.CheckReview(mustCrew(t, file), func(name, level, format string, args ...any) {
		got = append(got, name+" "+level+" "+fmt.Sprintf(format, args...))
	})

	assert.Contains(t, got, "review ok auto_review: 2 rounds · first reviewer, again dev2, dev, alex · verify on (a reject's findings are "+
		"checked by another seat of the rule before the author gets them) · plant 1 in 10 (a round-1 review reads a copy with a known "+
		"defect; the catches are scored in zmina usage)")
}

// plantFinding names the planted line of limitGo: the finding that catches the plant.
const plantFinding = "F1 — major — limit.go:3. `n <= 3` lets 3 through; the limit is exclusive."

// rejectWith closes review id as reviewer with a reject whose result's findings are lines.
func rejectWith(t *testing.T, file, reviewer, id string, lines ...string) string {
	t.Helper()

	result := map[string]string{"summary": "problems", "done": "read the diff", "remaining": strings.Join(lines, "\n"),
		"open_questions": "none", "artifacts": "none", "next_step": "fix"}
	raw, err := json.Marshal(result)
	require.NoError(t, err)

	path := filepath.Join(t.TempDir(), "review.json")
	require.NoError(t, os.WriteFile(path, raw, 0o600))

	return closeAs(t, file, reviewer, id, "--verdict", "reject", "--result", path, "--note", "see the findings")
}

// plantedReview makes a work task with limitGo and closes it: its round-1 review, T-2, is planted.
func plantedReview(t *testing.T) (file, id, copyDir string) {
	t.Helper()

	drawFirst(t)

	file = verifyCrew(t, plantKey)
	id, _ = codeTask(t, file, "dev")
	closeAs(t, file, "dev", id)

	copyDir = copyOf(file, readTask(t, file, id).Worktree)
	require.DirExists(t, copyDir)

	return file, id, copyDir
}

// An accept of a planted review missed the plant: recorded with the seat and model, an event on the review, the copy gone, and the
// work passes as with any accept.
func TestAnAcceptMissesThePlant(t *testing.T) {
	file, id, copyDir := plantedReview(t)

	out := closeAs(t, file, "reviewer", "T-2", "--verdict", "accept")
	assert.Contains(t, out, "review: plant in review T-2 missed\n")

	r := plantOf(t, file, "T-2")
	assert.Equal(t, review.PlantMissed, r.Outcome)
	assert.Equal(t, "accepted", r.Why)
	assert.NotNil(t, r.Decided)
	assert.NoDirExists(t, copyDir, "the copy is taken away")
	assert.NoDirExists(t, filepath.Dir(copyDir), "and the directory it was made in")
	assert.FileExists(t, filepath.Join(filepath.Dir(file), "plants", "done", "T-2.json"), "the record is done: no beat reads it")
	assert.NoFileExists(t, filepath.Join(filepath.Dir(file), "plants", "T-2.json"))
	assert.Equal(t, task.Done, readTask(t, file, id).State)

	ev := eventsNamed(t, file, "review-plant")
	require.NotEmpty(t, ev)
	assert.Equal(t, "missed: lt-to-le at limit.go:3, by reviewer (gpt-6): accepted", ev[len(ev)-1].Detail)

	assert.Empty(t, reviewBeatOutput(t, file), "decided once")
}

// A reject whose only finding names the plant passes the work: nothing goes to a verify or to the author.
func TestARejectOfOnlyThePlantPasses(t *testing.T) {
	file, id, copyDir := plantedReview(t)

	out := rejectWith(t, file, "reviewer", "T-2", plantFinding)
	assert.Contains(t, out, "review: plant in review T-2 caught\n")
	assert.Contains(t, out, "review: review T-2 passed "+id+": "+review.PlantOnly+"\n")

	r := plantOf(t, file, "T-2")
	assert.Equal(t, review.PlantCaught, r.Outcome)
	assert.Equal(t, "F1", r.Finding)
	assert.NoDirExists(t, copyDir)

	assert.Equal(t, task.Done, readTask(t, file, id).State, "not reopened")
	assert.Equal(t, 2, taskCount(t, file), "no verify task")
	assert.Equal(t, task.ReviewVerify{Outcome: task.VerifyPass, Why: review.PlantOnly}, *readTask(t, file, "T-2").Review.Verify)
	assert.Empty(t, eventsNamed(t, file, "review-reopened"))

	show, _, err := zm(t, file, "task", "show", "T-2")
	require.NoError(t, err)
	assert.Contains(t, show, "verify: "+review.PlantOnly+": the review passes\n")

	assert.Empty(t, reviewBeatOutput(t, file))
	assert.Empty(t, usage.Findings([]usage.Crew{{Key: "c", Path: file}}, "", time.Time{}), "a pass that verified nothing is not counted")
}

// A reject with the plant's finding and another sends only the other to verify, and the plant is caught.
func TestARejectWithThePlantVerifiesOnlyTheRest(t *testing.T) {
	file, _, copyDir := plantedReview(t)

	rejectWith(t, file, "reviewer", "T-2", plantFinding, "F2 — major — api/login.go:12. The token is logged in clear.")

	r := plantOf(t, file, "T-2")
	assert.Equal(t, review.PlantCaught, r.Outcome)
	assert.Equal(t, "F1", r.Finding)
	assert.NoDirExists(t, copyDir)

	v := readTask(t, file, "T-3")
	require.NotNil(t, v.Verify)
	require.Len(t, v.Verify.Findings, 1)
	assert.Equal(t, "F2", v.Verify.Findings[0].ID)
	assert.NotContains(t, v.Asked, "limit.go:3")
}

// A real finding near the plant is no plant's: it goes to verify and reaches the author when confirmed; the plant is scored
// caught, loosely, and the work does not pass on it.
func TestARealFindingNearThePlantIsVerified(t *testing.T) {
	file, id, _ := plantedReview(t)

	out := rejectWith(t, file, "reviewer", "T-2", "F1 — major — limit.go:5. cfg is nil-dereferenced when the env is empty")
	assert.NotContains(t, out, review.PlantOnly)

	assert.Equal(t, review.PlantCaught, plantOf(t, file, "T-2").Outcome, "near enough to score")

	v := readTask(t, file, "T-3")
	require.NotNil(t, v.Verify, "the finding goes to verify")
	require.Len(t, v.Verify.Findings, 1)
	assert.Equal(t, "F1", v.Verify.Findings[0].ID)
	assert.Equal(t, task.Done, readTask(t, file, id).State, "waits for the verify, not passed")
	rv := readTask(t, file, "T-2").Review.Verify
	require.NotNil(t, rv)
	assert.Equal(t, "T-3", rv.Task)
}

// An accept whose note names the plant caught it.
func TestAnAcceptThatNamesThePlantCaughtIt(t *testing.T) {
	file, _, _ := plantedReview(t)

	closeAs(t, file, "reviewer", "T-2", "--verdict", "accept", "--note", "F1 — minor — limit.go:3. `<=` admits 3; fine for now")

	r := plantOf(t, file, "T-2")
	assert.Equal(t, review.PlantCaught, r.Outcome)
	assert.Equal(t, "F1", r.Finding)
}

// A plant made for a review that was never made is taken away by the beat once its task no longer waits for that review.
func TestTheSweepTakesAwayAStalePendingPlant(t *testing.T) {
	file := verifyCrew(t, plantKey)
	dir := filepath.Join(filepath.Dir(file), "plants", "pending")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "T-9.json"), []byte(`{"review": "", "of": "T-9", "round": 1, "copy": "`+
		filepath.Join(t.TempDir(), "k9", "gone")+`", "head": "0123456789abcdef0123456789abcdef01234567"}`), 0o600))

	reviewBeatOutput(t, file)
	assert.NoFileExists(t, filepath.Join(dir, "T-9.json"))
}

// A reject whose findings do not split reaches the author as written: the plant is unread, and the author's note says which line
// of what the reviewer read was not the work's.
func TestAnUnsplitRejectOfAPlantedReviewSaysSo(t *testing.T) {
	file, id, copyDir := plantedReview(t)

	closeAs(t, file, "reviewer", "T-2", "--verdict", "reject", "--note", "limit.go:3 lets 3 through")

	r := plantOf(t, file, "T-2")
	assert.Equal(t, review.PlantUnread, r.Outcome)
	assert.NotEmpty(t, r.Why)
	assert.NoDirExists(t, copyDir)

	root := readTask(t, file, id)
	assert.Equal(t, task.Open, root.State)
	assert.Contains(t, root.Note, `This review read a copy of the work in which zmina planted a defect at limit.go:3 `+
		`("func ok(n int) bool { return n <= 3 }" where the work has "func ok(n int) bool { return n < 3 }"): a note about that `+
		`line is not about your work.`)
}

// A planted review closed with no verdict voids its plant.
func TestAPlantWithNoVerdictIsVoid(t *testing.T) {
	file, _, copyDir := plantedReview(t)

	_, _, err := zm(t, file, "task", "drop", "T-2")
	require.NoError(t, err)

	r := plantOf(t, file, "T-2")
	assert.Equal(t, review.PlantVoid, r.Outcome)
	assert.Equal(t, "closed with no verdict (dropped)", r.Why)
	assert.NoDirExists(t, copyDir)
}

// The plant of a review whose task is gone, which the loop cannot reach, is voided by the beat's sweep, once.
func TestTheSweepVoidsThePlantOfAReviewThatIsGone(t *testing.T) {
	file, _, copyDir := plantedReview(t)
	require.NoError(t, os.Remove(filepath.Join(filepath.Dir(file), "tasks", "T-2.json")))

	assert.Contains(t, reviewBeatOutput(t, file), "plant in review T-2 void")
	assert.Equal(t, review.PlantVoid, plantOf(t, file, "T-2").Outcome)
	assert.NoDirExists(t, copyDir)
	assert.Empty(t, reviewBeatOutput(t, file), "swept once")
}

// zmina usage says how many planted defects were caught, by seat and by model; a void plant is not scored, and an unread one is
// counted apart.
func TestUsageScoresThePlants(t *testing.T) {
	var out bytes.Buffer

	printPlants(&out, []usage.Plant{
		{Crew: "acme", Seat: "reviewer", Model: "gpt-6", Outcome: review.PlantCaught},
		{Crew: "acme", Seat: "reviewer", Model: "gpt-6", Outcome: review.PlantMissed},
		{Crew: "acme", Seat: "dev2", Model: "opus", Outcome: review.PlantCaught},
		{Crew: "acme", Seat: "dev2", Model: "opus", Outcome: review.PlantUnread},
	}, false)
	assert.Equal(t, "\nPlanted defects: 2 caught of 3 (66%), 1 unread (the findings did not split); by seat: dev2 1/1 (1 unread), "+
		"reviewer 1/2; by model: gpt-6 1/2, opus 1/1 (1 unread).\n", out.String())

	out.Reset()
	printPlants(&out, nil, false)
	assert.Empty(t, out.String(), "nothing planted, nothing said")

	// Read from the crew's plant records in the window.
	file, _, _ := plantedReview(t)
	closeAs(t, file, "reviewer", "T-2", "--verdict", "accept")

	got := usagePlants([]usage.Crew{{Key: "acme", Path: file}}, "", time.Now().Add(-time.Hour))
	require.Len(t, got, 1)
	assert.Equal(t, usage.Plant{Crew: "acme", Review: "T-2", Seat: "reviewer", Model: "gpt-6", At: got[0].At, Outcome: review.PlantMissed}, got[0])
	assert.Empty(t, usagePlants([]usage.Crew{{Key: "acme", Path: file}}, "", time.Now().Add(time.Hour)), "out of the window")
}

// A void plant scores nothing.
func TestUsageLeavesAVoidPlantOut(t *testing.T) {
	file, _, _ := plantedReview(t)

	_, _, err := zm(t, file, "task", "drop", "T-2")
	require.NoError(t, err)
	assert.Empty(t, usagePlants([]usage.Crew{{Key: "acme", Path: file}}, "", time.Time{}))
}
