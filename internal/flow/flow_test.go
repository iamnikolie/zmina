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
			[]Day{{Date: "2026-03-02", Landed: 1, WorkN: 1, Work: 30 * min, WaitN: 1, Wait: 40 * min, WaitP90: 40 * min}},
		},
		{
			"two tasks: the median of an even number is the mean of the middle two", 0,
			cat(life("T-1", at(10, 0), at(10, 20), at(11, 0), at(11, 30), "loop-merged"),
				life("T-2", at(10, 0), at(10, 40), at(12, 0), at(13, 0), "loop-merged")),
			[]Day{{Date: "2026-03-02", Landed: 2, WorkN: 2, Work: 30 * min, WaitN: 2, Wait: 45 * min, WaitP90: 60 * min}},
		},
		{
			"reached counts as a landing; no accepted leaves the work out, no close the wait", 0,
			cat(life("T-1", time.Time{}, at(10, 30), at(11, 0), at(11, 20), "reached"),
				life("T-2", at(9, 0), at(9, 10), time.Time{}, at(9, 50), "reached")),
			[]Day{{Date: "2026-03-02", Landed: 2, WorkN: 1, Work: 10 * min, WaitN: 1, Wait: 20 * min, WaitP90: 20 * min}},
		},
		{
			"the last close before the merge, a close with a note too; one after it, and a drop, are not the wait's start", 0,
			cat(life("T-1", at(8, 0), at(8, 30), at(9, 0), at(12, 0), "loop-merged"),
				[]events.Event{ev(at(10, 0), "task", "T-1", "done, note: round two"), ev(at(11, 0), "task", "T-1", "dropped, note: no"),
					ev(at(11, 30), "task", "T-1", "doneness"), ev(at(12, 30), "task", "T-1", "done")}),
			[]Day{{Date: "2026-03-02", Landed: 1, WorkN: 1, Work: 30 * min, WaitN: 1, Wait: 120 * min, WaitP90: 120 * min}},
		},
		{
			"a task that is merged and then reached lands once, at the first", 0,
			cat(life("T-1", at(8, 0), at(8, 30), at(9, 0), at(9, 30), "loop-merged"),
				[]events.Event{ev(at(9, 40), "reached", "T-1", "main 2 by merge")}),
			[]Day{{Date: "2026-03-02", Landed: 1, WorkN: 1, Work: 30 * min, WaitN: 1, Wait: 30 * min, WaitP90: 30 * min}},
		},
		{
			"a result before the seat took the task is not its work", 0,
			[]events.Event{ev(at(8, 0), "result", "T-1", "old"), ev(at(9, 0), "accepted", "T-1", ""), ev(at(9, 20), "result", "T-1", "new"),
				ev(at(9, 30), "task", "T-1", "done"), ev(at(10, 0), "loop-merged", "T-1", "")},
			[]Day{{Date: "2026-03-02", Landed: 1, WorkN: 1, Work: 20 * min, WaitN: 1, Wait: 30 * min, WaitP90: 30 * min}},
		},
		{"23:30 UTC is 00:30 the next day an hour ahead: not the 2nd", 0, zoneEvs, []Day{}},
		{"23:30 UTC is 00:30 the next day an hour ahead: the 3rd", 3, zoneEvs,
			[]Day{{Date: "2026-03-03", Landed: 1, WorkN: 1, Work: 10 * min, WaitN: 1, Wait: 130 * min, WaitP90: 130 * min}}},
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
