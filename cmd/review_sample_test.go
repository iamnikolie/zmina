package cmd

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/doctor"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
)

// setSampleDraw has the sample's draw give v, as long as the test runs.
func setSampleDraw(t *testing.T, v int) {
	t.Helper()

	old := sampleDraw
	sampleDraw = func(int) int { return v }

	t.Cleanup(func() { sampleDraw = old })
}

// acceptedRuns has dev close n worktree tasks that reviewer accepts in round 1, and returns the id of the last review.
func acceptedRuns(t *testing.T, file string, n int) string {
	t.Helper()

	last := ""

	for range n {
		id := workTask(t, file, "dev")
		closeAs(t, file, "dev", id, "--note", "shipped")

		rev := readTask(t, file, id).Closed.Review.Task
		require.NotEmpty(t, rev, "the review of %s was made", id)
		closeAs(t, file, "reviewer", rev, "--verdict", "accept", "--note", "good")

		last = rev
	}

	return last
}

// With the key absent nothing changes: a role whose work passed every review still gets the crew's rounds, and no depth.
func TestSampleKeyAbsentLeavesTheRoundsAlone(t *testing.T) {
	setSampleDraw(t, 1)

	file := reviewCrew(t, reviewSeats, "auto_review: on\n")
	acceptedRuns(t, file, trustWindow)

	id := workTask(t, file, "dev")
	out := closeAs(t, file, "dev", id, "--note", "shipped")
	assert.Contains(t, out, "round 1 of 2\n")

	rev := readTask(t, file, readTask(t, file, id).Closed.Review.Task)
	assert.Empty(t, rev.Review.Depth)
	assert.Contains(t, rev.Asked, "(round 1 of 2)")
	assert.NotContains(t, rev.Asked, "deep check")
}

// A new role keeps the crew's rounds; once its last five reviewed tasks passed round 1 it is trusted and gets one round, and a
// reject in it is the last: the dispatcher is told how to have the fix reviewed, and reopened by hand it is on the crew's rounds.
func TestATrustedRoleGetsOneRound(t *testing.T) {
	setSampleDraw(t, 1)

	file := reviewCrew(t, reviewSeats, "auto_review: {sample: 4}\n")

	// New: four reviewed tasks are not enough.
	acceptedRuns(t, file, trustWindow-1)

	id := workTask(t, file, "dev")
	assert.Contains(t, closeAs(t, file, "dev", id, "--note", "shipped"), "round 1 of 2\n")

	rev := readTask(t, file, id).Closed.Review.Task
	assert.Empty(t, readTask(t, file, rev).Review.Depth, "a new role: no depth, the crew's rounds")
	closeAs(t, file, "reviewer", rev, "--verdict", "accept", "--note", "good")

	// The fifth passed: trusted.
	id = workTask(t, file, "dev")
	assert.Contains(t, closeAs(t, file, "dev", id, "--note", "shipped"), "round 1 of 1\n")

	rev = readTask(t, file, id).Closed.Review.Task
	light := readTask(t, file, rev)
	assert.Equal(t, task.DepthLight, light.Review.Depth)
	assert.Contains(t, light.Asked, "(round 1 of 1)")
	assert.NotContains(t, light.Asked, "deep check")

	events := eventsNamed(t, file, "review")
	assert.Contains(t, events[len(events)-1].Detail, "sample: dev trusted (its last 5 reviewed tasks passed round 1): one round")

	show, _, err := zm(t, file, "task", "show", rev)
	require.NoError(t, err)
	assert.Contains(t, show, "depth: light")

	// A reject in its one round reopens nothing: the dispatcher decides.
	closeAs(t, file, "reviewer", rev, "--verdict", "reject", "--note", "the limit is off by one")
	assert.Equal(t, task.Done, readTask(t, file, id).State)
	lines := dispatcherLines(t, file)
	require.NotEmpty(t, lines)
	assert.Equal(t, "reviewer: "+id+" had one round of review, its author dev being trusted (auto_review sample), and "+rev+
		" rejected it: the limit is off by one (zmina task show "+rev+"); "+id+" is done, its worktree is as dev left it; "+
		"zmina task set "+id+" open has its fix reviewed in round 2", lines[len(lines)-1])
	assert.Empty(t, eventsNamed(t, file, "review-reopened"), "nothing reopened")
	assert.Empty(t, reviewBeatOutput(t, file))

	// Reopened by hand and closed with a fix: round 2, on the crew's rounds.
	_, _, err = zm(t, file, "task", "set", id, "open")
	require.NoError(t, err)
	commit(t, readTask(t, file, id).Worktree, "fix")
	assert.Contains(t, closeAs(t, file, "dev", id, "--note", "fixed"), "round 2 of 2\n")

	// The reject took the trust away: the next task is on the crew's rounds.
	next := workTask(t, file, "dev")
	assert.Contains(t, closeAs(t, file, "dev", next, "--note", "shipped"), "round 1 of 2\n")
	assert.Empty(t, readTask(t, file, readTask(t, file, next).Closed.Review.Task).Review.Depth)
}

// A trusted role's task the draw picks gets a deep check: the crew's rounds, and a review asked to read past the diff.
func TestADrawEscalatesToADeepCheck(t *testing.T) {
	setSampleDraw(t, 0)

	file := reviewCrew(t, reviewSeats, "auto_review: {sample: 4}\n")
	acceptedRuns(t, file, trustWindow)

	id := workTask(t, file, "dev")
	assert.Contains(t, closeAs(t, file, "dev", id, "--note", "shipped"), "round 1 of 2, a deep check\n")

	rev := readTask(t, file, readTask(t, file, id).Closed.Review.Task)
	assert.Equal(t, task.DepthDeep, rev.Review.Depth)
	assert.Contains(t, rev.Asked, "(round 1 of 2)")
	assert.Contains(t, rev.Asked, "This review is a deep check: read past the diff before the verdict.")

	// Its reject goes back to the author as any round-1 reject.
	closeAs(t, file, "reviewer", rev.ID, "--verdict", "reject", "--note", "the cache never expires")
	assert.Equal(t, task.Open, readTask(t, file, id).State)
	assert.Contains(t, readTask(t, file, id).Note, "round 1 of 2")
}

// roleTrusted reads the ledger: the last five round-1 reviews of the role's work passed (a verify that held every finding back
// passes), and no check after merge failed in a week; copies are the role.
func TestRoleTrusted(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

	// ledger has role's work T-1, T-3, ... each reviewed in round 1 by the task after it with verdicts.
	ledger := func(role string, verdicts ...string) map[string]task.Task {
		byID := map[string]task.Task{}

		for i, v := range verdicts {
			work, rev := "T-"+strconv.Itoa(2*i+1), "T-"+strconv.Itoa(2*i+2)
			byID[work] = task.Task{ID: work, Role: role, State: task.Done}
			byID[rev] = task.Task{ID: rev, Role: "reviewer", State: task.Done, Review: &task.Review{Of: work, Round: 1, Verdict: v}}
		}

		return byID
	}

	five := []string{"accept", "accept", "accept", "accept", "accept"}

	ok, why := roleTrusted(ledger("dev", five...), "dev", now)
	assert.True(t, ok, why)

	ok, why = roleTrusted(ledger("dev", five[:4]...), "dev", now)
	assert.False(t, ok)
	assert.Equal(t, "new: 4 of 5 reviewed tasks", why)

	ok, _ = roleTrusted(ledger("dev#2", five...), "dev", now)
	assert.True(t, ok, "a copy's work is the role's")

	ok, _ = roleTrusted(ledger("dev2", five...), "dev", now)
	assert.False(t, ok, "another role's work")

	// A reject in the window, then one older than it.
	ok, why = roleTrusted(ledger("dev", "accept", "accept", "reject", "accept", "accept"), "dev", now)
	assert.False(t, ok)
	assert.Equal(t, "T-6 rejected T-5 in round 1", why)

	ok, _ = roleTrusted(ledger("dev", "reject", "accept", "accept", "accept", "accept", "accept"), "dev", now)
	assert.True(t, ok, "a reject older than the last five")

	// A reject whose every finding verify held back passes; one it reopened does not.
	byID := ledger("dev", five...)
	r := byID["T-4"]
	r.Review = &task.Review{Of: "T-3", Round: 1, Verdict: task.VerdictReject, Verify: &task.ReviewVerify{Outcome: task.VerifyPass}}
	byID["T-4"] = r
	ok, _ = roleTrusted(byID, "dev", now)
	assert.True(t, ok)

	r.Review.Verify.Outcome = task.VerifyReopen
	byID["T-4"] = r
	ok, _ = roleTrusted(byID, "dev", now)
	assert.False(t, ok)

	// A round-2 review, a review with no verdict and a branch review count for nothing: the fifth is missing.
	for _, r := range []task.Review{
		{Of: "T-9", Round: 2, Verdict: "accept"},
		{Of: "T-9", Round: 1},
		{Branch: "next", Round: 1, Verdict: "accept"},
	} {
		byID = ledger("dev", five...)
		rev := byID["T-10"]
		rev.Review = &r
		byID["T-10"] = rev

		ok, why = roleTrusted(byID, "dev", now)
		assert.False(t, ok, "%+v", r)
		assert.Equal(t, "new: 4 of 5 reviewed tasks", why)
	}

	// A failed check after merge within the week takes it away; an older one, or one that could not run, does not.
	for _, c := range []struct {
		ran     donecheck.Result
		trusted bool
	}{
		{donecheck.Result{Exit: 1, At: now.Add(-24 * time.Hour)}, false},
		{donecheck.Result{Exit: 1, At: now.Add(-8 * 24 * time.Hour)}, true},
		{donecheck.Result{Exit: 75, Kind: donecheck.KindEnvironment, At: now.Add(-time.Hour)}, true},
		{donecheck.Result{Exit: 0, At: now.Add(-time.Hour)}, true},
	} {
		byID = ledger("dev", five...)
		w := byID["T-1"]
		w.AfterMerge = &task.AfterMerge{Ran: &c.ran}
		byID["T-1"] = w

		ok, why = roleTrusted(byID, "dev", now)
		assert.Equal(t, c.trusted, ok, fmt.Sprintf("%+v: %s", c.ran, why))

		if !c.trusted {
			assert.Equal(t, "T-1 failed its check after merge", why)
		}
	}
}

// zmina doctor's review line names the sample.
func TestDoctorSaysTheSample(t *testing.T) {
	var got []string

	add := func(name, level, format string, args ...any) {
		got = append(got, name+" "+level+" "+fmt.Sprintf(format, args...))
	}

	doctor.CheckReview(mustCrew(t, reviewCrew(t, reviewSeats, "auto_review: {sample: 4}\n")), add)
	assert.Equal(t, []string{"review ok auto_review: 2 rounds · first reviewer, again dev2, dev · " +
		"sample 1 in 4 (a trusted role's work gets one round; 1 in 4 of it a deep check on the full rounds)"}, got)
}

// A light reject of a work's step reopens nothing, so, as with rounds: 1, the owner is asked about the work, and the work waits
// on him rather than closing as done with the step rejected.
func TestALightRejectOfAWorksStepAsksTheOwner(t *testing.T) {
	setSampleDraw(t, 1)

	file := reviewCrew(t, reviewSeats, "auto_review: {sample: 4}\n")
	acceptedRuns(t, file, trustWindow)
	newWork(t, file)

	as(t, "")

	out, _, err := zm(t, file, "task", "new", "dev", "--repo", "api", "--worktree", "--work", "W-1", "build the release")
	require.NoError(t, err)

	id := strings.Fields(out)[0]
	commit(t, readTask(t, file, id).Worktree, "work-"+id)
	assert.Contains(t, closeAs(t, file, "dev", id, "--note", "shipped"), "round 1 of 1\n")

	rev := readTask(t, file, readTask(t, file, id).Closed.Review.Task)
	require.Equal(t, task.DepthLight, rev.Review.Depth)

	closeAs(t, file, "reviewer", rev.ID, "--verdict", "reject", "--note", "the limit is off by one")
	assert.Equal(t, task.Done, readTask(t, file, id).State, "a light reject reopens nothing")

	items, _, err := askStore(mustCrew(t, file)).Scan()
	require.NoError(t, err)

	var held []asks.Ask

	for _, a := range items {
		if a.Work == "W-1" && a.Kind == asks.Decision {
			held = append(held, a)
		}
	}

	require.Len(t, held, 1, "the owner is asked about the work")
	assert.Contains(t, held[0].Title, "did not agree after 1 round")

	workBeatRun(t, file, time.Now())
	assert.NotEqual(t, work.Done, getWork(t, file, "W-1").State, "the work does not close with a rejected step")
}
