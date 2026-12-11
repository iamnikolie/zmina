package flow

import (
	"cmp"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/iamnikolie/zmina/internal/events"
)

var zone = time.FixedZone("test", 3600) // one hour ahead of UTC, so a day's edge is not the UTC one

// at is a moment of 2026-03-02 in the zone, hh:mm.
func at(h, m int) time.Time { return time.Date(2026, 3, 2, h, m, 0, 0, zone) }

func ev(ts time.Time, event, task, detail string) events.Event {
	return events.Event{TS: ts, Event: event, Task: task, Detail: detail}
}

// life is a task's events: taken at acc, first result at res, closed at done, landed at land (a zero time leaves the event out).
func life(task string, acc, res, done, land time.Time, landed string) []events.Event {
	var out []events.Event

	add := func(ts time.Time, event, detail string) {
		if !ts.IsZero() {
			out = append(out, ev(ts, event, task, detail))
		}
	}

	add(acc, "accepted", "abc")
	add(res, "result", "def (worker-reported)")
	add(done, "task", "done")
	add(land, landed, "main 1 -> 2")

	return out
}

func cat(parts ...[]events.Event) []events.Event {
	var out []events.Event
	for _, p := range parts {
		out = append(out, p...)
	}

	return out
}

func TestComputeDays(t *testing.T) {
	min := time.Minute

	zoneEvs := cat(life("T-1", at(22, 0), at(22, 10), at(22, 20), time.Date(2026, 3, 2, 23, 30, 0, 0, time.UTC), "loop-merged"),
		life("T-2", at(8, 0), at(8, 10), at(8, 20), time.Date(2026, 3, 1, 12, 0, 0, 0, zone), "loop-merged"))

	for _, tc := range []struct {
		name string
		day  int // the window is this day of March (0: the 2nd)
		evs  []events.Event
		want []Day
	}{
		{"nothing", 0, nil, []Day{}},
		{
			"one task: work is accepted to the first result, wait the close to the merge", 0,
			life("T-1", at(10, 0), at(10, 30), at(11, 0), at(11, 40), "loop-merged"),
			[]Day{{Date: "2026-03-02", Landed: 1, WorkN: 1, Work: 30 * min, ResultToCloseN: 1, ResultToClose: 30 * min, WaitN: 1, Wait: 40 * min, WaitP90: 40 * min}},
		},
		{
			"two tasks: the median of an even number is the mean of the middle two", 0,
			cat(life("T-1", at(10, 0), at(10, 20), at(11, 0), at(11, 30), "loop-merged"),
				life("T-2", at(10, 0), at(10, 40), at(12, 0), at(13, 0), "loop-merged")),
			[]Day{{Date: "2026-03-02", Landed: 2, WorkN: 2, Work: 30 * min, ResultToCloseN: 2, ResultToClose: 60 * min, WaitN: 2, Wait: 45 * min, WaitP90: 60 * min}},
		},
		{
			"reached counts as a landing; no accepted leaves the work out, no close the wait", 0,
			cat(life("T-1", time.Time{}, at(10, 30), at(11, 0), at(11, 20), "reached"),
				life("T-2", at(9, 0), at(9, 10), time.Time{}, at(9, 50), "reached")),
			[]Day{{Date: "2026-03-02", Landed: 2, WorkN: 1, Work: 10 * min, ResultToCloseN: 1, ResultToClose: 30 * min, WaitN: 1, Wait: 20 * min, WaitP90: 20 * min}},
		},
		{
			"the last close before the merge, a close with a note too; one after it, and a drop, are not the wait's start", 0,
			cat(life("T-1", at(8, 0), at(8, 30), at(9, 0), at(12, 0), "loop-merged"),
				[]events.Event{ev(at(10, 0), "task", "T-1", "done, note: round two"), ev(at(11, 0), "task", "T-1", "dropped, note: no"),
					ev(at(11, 30), "task", "T-1", "doneness"), ev(at(12, 30), "task", "T-1", "done")}),
			[]Day{{Date: "2026-03-02", Landed: 1, WorkN: 1, Work: 30 * min, ResultToCloseN: 1, ResultToClose: 90 * min, WaitN: 1, Wait: 120 * min, WaitP90: 120 * min}},
		},
		{
			"a task that is merged and then reached lands once, at the first", 0,
			cat(life("T-1", at(8, 0), at(8, 30), at(9, 0), at(9, 30), "loop-merged"),
				[]events.Event{ev(at(9, 40), "reached", "T-1", "main 2 by merge")}),
			[]Day{{Date: "2026-03-02", Landed: 1, WorkN: 1, Work: 30 * min, ResultToCloseN: 1, ResultToClose: 30 * min, WaitN: 1, Wait: 30 * min, WaitP90: 30 * min}},
		},
		{
			"a result before the seat took the task is not its work", 0,
			[]events.Event{ev(at(8, 0), "result", "T-1", "old"), ev(at(9, 0), "accepted", "T-1", ""), ev(at(9, 20), "result", "T-1", "new"),
				ev(at(9, 30), "task", "T-1", "done"), ev(at(10, 0), "loop-merged", "T-1", "")},
			[]Day{{Date: "2026-03-02", Landed: 1, WorkN: 1, Work: 20 * min, ResultToCloseN: 1, ResultToClose: 10 * min, WaitN: 1, Wait: 30 * min, WaitP90: 30 * min}},
		},
		{"23:30 UTC is 00:30 the next day an hour ahead: not the 2nd", 0, zoneEvs, []Day{}},
		{"23:30 UTC is 00:30 the next day an hour ahead: the 3rd", 3, zoneEvs,
			[]Day{{Date: "2026-03-03", Landed: 1, WorkN: 1, Work: 10 * min, ResultToCloseN: 1, ResultToClose: 10 * min, WaitN: 1, Wait: 130 * min, WaitP90: 130 * min}}},
		{
			"gate failures are counted by day, and a day of failures alone is a day", 0,
			[]events.Event{ev(at(9, 0), "loop-gate", "T-1", "red"), ev(at(9, 5), "loop-gate", "T-2", "conflict"),
				ev(time.Date(2026, 3, 1, 22, 0, 0, 0, zone), "loop-gate", "T-3", "red")},
			[]Day{{Date: "2026-03-02", Gates: 2}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := cmp.Or(tc.day, 2)
			from, to := time.Date(2026, 3, d, 0, 0, 0, 0, zone), time.Date(2026, 3, d+1, 0, 0, 0, 0, zone)

			assert.Equal(t, tc.want, Compute(tc.evs, from, to, zone))
		})
	}
}

// The wait's 90th percentile is the nearest rank: of ten waits, the ninth.
func TestComputeP90IsNearestRank(t *testing.T) {
	var evs []events.Event

	for i := 1; i <= 10; i++ {
		id := fmt.Sprintf("T-%d", i)
		evs = append(evs, life(id, time.Time{}, time.Time{}, at(8, 0), at(8, 0).Add(time.Duration(i)*time.Hour), "loop-merged")...)
	}

	days := Compute(evs, at(0, 0), at(0, 0).AddDate(0, 0, 1), zone)
	if assert.Len(t, days, 1) {
		assert.Equal(t, 10, days[0].Landed)
		assert.Equal(t, 5*time.Hour+30*time.Minute, days[0].Wait)
		assert.Equal(t, 9*time.Hour, days[0].WaitP90)
		assert.Zero(t, days[0].WorkN)
	}
}

func TestSpanAndWords(t *testing.T) {
	for d, want := range map[time.Duration]string{
		20 * time.Second:                "<1m",
		44 * time.Minute:                "44m",
		time.Hour:                       "1h",
		3*time.Hour + 21*time.Minute:    "3h21m",
		47*time.Hour + 40*time.Minute:   "47h40m",
		51 * time.Hour:                  "2d3h",
		72 * time.Hour:                  "3d",
		59*time.Minute + 40*time.Second: "1h",
	} {
		assert.Equal(t, want, Span(d), "%s", d)
	}

	full := Day{Landed: 28, WorkN: 20, Work: 22 * time.Minute, WaitN: 25, Wait: 44 * time.Minute, WaitP90: 3*time.Hour + 21*time.Minute, Gates: 9}
	assert.Equal(t, "28 landed · work 22m · wait 44m (p90 3h21m) · 9 red gates", full.Words())
	assert.Equal(t, "3 landed · work - · wait -", Day{Landed: 3}.Words())
	assert.Equal(t, "0 landed · 1 red gate", Day{Gates: 1}.Words())
}

func TestABurstOfReachedIsNoLanding(t *testing.T) {
	loc := time.UTC
	at := time.Date(2026, 3, 2, 10, 0, 0, 0, loc)

	var evs []events.Event
	for i := range 5 {
		evs = append(evs, events.Event{TS: at.Add(time.Duration(i) * time.Second), Event: "reached", Task: fmt.Sprintf("T-%d", i+1)})
	}

	evs = append(evs, events.Event{TS: at.Add(time.Hour), Event: "reached", Task: "T-9"})

	days := Compute(evs, at.Add(-time.Hour), at.Add(24*time.Hour), loc)
	if !assert.Len(t, days, 1) {
		return
	}
	assert.Equal(t, 1, days[0].Landed, "the five in one minute are a backfill")
}

func TestComputeLeadAndResultToClose(t *testing.T) {
	from := at(0, 0)
	days := Compute([]events.Event{
		ev(from.Add(-time.Hour), "task", "T-1", "new: first"),
		ev(at(0, 5), "task", "T-2", "new"),
		ev(at(0, 10), "accepted", "T-1", ""),
		ev(at(0, 11), "accepted", "T-2", ""),
		ev(at(0, 15), "result", "T-1", ""),
		ev(at(0, 20), "task", "T-1", "done"),
		ev(at(0, 21), "task", "T-1", "open"),
		ev(at(0, 23), "task", "T-2", "done"),
		ev(at(0, 24), "result", "T-2", "late result"),
		ev(at(0, 25), "reached", "T-2", ""),
		ev(at(0, 26), "accepted", "T-1", ""),
		ev(at(0, 30), "result", "T-1", "fix"),
		ev(at(0, 35), "task", "T-1", "done, note: fixed"),
		ev(at(1, 0), "loop-merged", "T-1", ""),
		ev(at(1, 1), "reached", "T-1", ""),
		ev(at(1, 3), "loop-merged", "T-3", "no creation event"),
		ev(at(1, 6), "task", "T-3", "new: after landing"),
	}, from, from.AddDate(0, 0, 1), zone)

	assert.Equal(t, []Day{{Date: "2026-03-02", Landed: 3,
		WorkN: 2, Work: 9 * time.Minute, WaitN: 2, Wait: 13*time.Minute + 30*time.Second, WaitP90: 25 * time.Minute,
		ResultToCloseN: 1, ResultToClose: 20 * time.Minute,
		LeadN: 2, Lead: 70 * time.Minute, LeadP90: 120 * time.Minute,
	}}, days)
	if len(days) == 1 {
		assert.Contains(t, days[0].Words(), "result to close 20m [1/3] · lead 1h10m (p90 2h) [2/3]")
	}
}

func TestRepeatReviewsFollowTheirOwnTaskAndRound(t *testing.T) {
	from := at(0, 0)
	to := from.AddDate(0, 0, 1)
	days := Compute([]events.Event{
		ev(from.Add(-time.Hour), "review", "T-8", "round 1 of 3: T-8 of T-1 (rule 5: review)"),
		ev(from.Add(-time.Minute), "review-reopened", "T-1", "T-8 rejected it (round 1 of 3)"),
		ev(from, "loop-reopened", "T-2", ""),
		ev(at(0, 1), "loop-gate", "T-2", "conflict: merge failed"),
		ev(at(0, 2), "review", "T-9", "round 2 of 3: T-9 of T-1 (rule 5: review)"),
		ev(at(0, 3), "review", "T-10", "round 2 of 2: T-10 of T-2 (rule 5: review)"),
		ev(at(0, 4), "loop-reopened", "T-1", ""),
		ev(at(0, 5), "loop-gate", "T-1", "red: check failed"),
		ev(at(0, 6), "review", "T-9", "round 2 of 3: T-9 of T-1 (rule 5: duplicate)"),
		ev(at(0, 7), "review", "T-6", "round 3 of 3: T-6 of T-1"),
		ev(at(0, 8), "review", "T-12", "round 2 of 2: T-12 of T-3"),
		ev(at(0, 9), "review", "T-7", "no review: branch"),
		ev(at(0, 10), "review", "T-14", "round 2 of 3: T-15 of T-4"),
		ev(to, "review", "T-15", "round 2 of 2: T-15 of T-5"),
	}, from, to, zone)

	assert.Equal(t, []Day{{Date: "2026-03-02", Gates: 2, RepeatReviews: []RepeatReview{
		{Task: "T-1", Review: "T-9", Round: 2, Cause: "reject"},
		{Task: "T-2", Review: "T-10", Round: 2, Cause: "conflict"},
		{Task: "T-1", Review: "T-6", Round: 3, Cause: "red_gate"},
		{Task: "T-3", Review: "T-12", Round: 2, Cause: "other"},
	}}}, days)
	if len(days) == 1 {
		assert.Equal(t, "0 landed · 2 red gates · 4 repeat reviews (1 reject, 1 red gate, 1 conflict, 1 other)", days[0].Words())
	}
}

func TestRepeatReviewsDoNotGuessFromARejectedVerdictOrAnOldGate(t *testing.T) {
	from := at(0, 0)
	days := Compute([]events.Event{
		ev(from.Add(-2*time.Hour), "loop-reopened", "T-1", ""),
		ev(from.Add(-time.Hour), "loop-gate", "T-1", "conflict: failed"),
		ev(at(0, 1), "task-reopened", "T-1", "done -> open"),
		ev(at(0, 2), "review-verdict", "T-2", "reject, round 1: held back by verify"),
		ev(at(0, 3), "review", "T-3", "round 2 of 3: T-3 of T-1"),
		ev(at(0, 4), "review", "T-4", "round 3 of 3: T-4 of T-1"),
		ev(at(0, 5), "loop-reopened", "T-5", "no matching gate"),
		ev(at(0, 6), "review", "T-6", "round 2 of 2: T-6 of T-5"),
	}, from, from.AddDate(0, 0, 1), zone)
	assert.Equal(t, []Day{{Date: "2026-03-02", RepeatReviews: []RepeatReview{
		{Task: "T-1", Review: "T-3", Round: 2, Cause: "other"},
		{Task: "T-1", Review: "T-4", Round: 3, Cause: "other"},
		{Task: "T-5", Review: "T-6", Round: 2, Cause: "other"},
	}}}, days)
}
