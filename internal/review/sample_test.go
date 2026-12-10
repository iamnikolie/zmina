package review

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/task"
)

// RoleTrusted reads the ledger: the last five round-1 reviews of the role's work passed (a verify that held every finding back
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

	ok, why := RoleTrusted(ledger("dev", five...), "dev", now)
	assert.True(t, ok, why)

	ok, why = RoleTrusted(ledger("dev", five[:4]...), "dev", now)
	assert.False(t, ok)
	assert.Equal(t, "new: 4 of 5 reviewed tasks", why)

	ok, _ = RoleTrusted(ledger("dev#2", five...), "dev", now)
	assert.True(t, ok, "a copy's work is the role's")

	ok, _ = RoleTrusted(ledger("dev2", five...), "dev", now)
	assert.False(t, ok, "another role's work")

	// A reject in the window, then one older than it.
	ok, why = RoleTrusted(ledger("dev", "accept", "accept", "reject", "accept", "accept"), "dev", now)
	assert.False(t, ok)
	assert.Equal(t, "T-6 rejected T-5 in round 1", why)

	ok, _ = RoleTrusted(ledger("dev", "reject", "accept", "accept", "accept", "accept", "accept"), "dev", now)
	assert.True(t, ok, "a reject older than the last five")

	// A reject whose every finding verify held back passes; one it reopened does not.
	byID := ledger("dev", five...)
	r := byID["T-4"]
	r.Review = &task.Review{Of: "T-3", Round: 1, Verdict: task.VerdictReject, Verify: &task.ReviewVerify{Outcome: task.VerifyPass}}
	byID["T-4"] = r
	ok, _ = RoleTrusted(byID, "dev", now)
	assert.True(t, ok)

	r.Review.Verify.Outcome = task.VerifyReopen
	byID["T-4"] = r
	ok, _ = RoleTrusted(byID, "dev", now)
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

		ok, why = RoleTrusted(byID, "dev", now)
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

		ok, why = RoleTrusted(byID, "dev", now)
		assert.Equal(t, c.trusted, ok, fmt.Sprintf("%+v: %s", c.ran, why))

		if !c.trusted {
			assert.Equal(t, "T-1 failed its check after merge", why)
		}
	}
}
