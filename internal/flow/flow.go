// Package flow works out, from the event log, how long the crew's tasks worked and how long they waited on their way to main,
// day by day. It is a pure function over events: no crew file, no state, no clock (the caller gives the window and the time
// zone), so a table of events in is a table of days out.
//
// A task lands when the merge loop merged it (loop-merged) or the ticker found its work on the base branch (reached); its
// first landing is the one counted, on the day it happened in the zone given; more than burstMax reached records in one minute
// are old landings recorded at once, not counted. Its work is the time from the first seat
// taking it (accepted) to the first result; its wait is the time from the author's last close (a task event whose detail
// is done) before the landing to the landing: how long finished work sat before it reached main. A task missing one end
// of either is counted as landed and measured by the other alone.
package flow

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/events"
)

// The events the flow reads.
const (
	eventTask     = "task"
	eventAccepted = "accepted"
	eventResult   = "result"
	eventMerged   = "loop-merged"
	eventReached  = "reached"
	eventGate     = "loop-gate"
	detailDone    = "done"
)

// burstMax is the most reached records one minute holds as landings; more are a backfill.
const burstMax = 3

// Day is one calendar day of the window, in the zone Compute was given.
type Day struct {
	// Date is the day as 2006-01-02.
	Date string
	// Landed is how many tasks landed that day.
	Landed int
	// WorkN of them had a work to measure, WaitN a wait; Work and Wait are the medians of those, WaitP90 the wait's 90th
	// percentile (nearest rank).
	WorkN, WaitN int
	Work, Wait   time.Duration
	WaitP90      time.Duration
	// Gates is how many times the merge loop's gates failed that day (loop-gate events).
	Gates int
}

// taskTimes are the moments of one task's life the flow needs.
type taskTimes struct {
	accepted, result time.Time // the first of each
	landed           time.Time // the first landing
	dones            []time.Time
}

// Compute is the days of the events whose landings and gate failures fall in [from, to), oldest first; a day with neither
// is not in it. evs are the events in time order, and carry the whole life of the tasks that landed: one whose start is
// before the first event is measured by what is there.
func Compute(evs []events.Event, from, to time.Time, loc *time.Location) []Day {
	tasks := map[string]*taskTimes{}
	gates := map[string]int{}

	// A burst of reached records in one minute is the ticker recording old landings at once (its first run over the ledger),
	// not work that landed then: those are not landings.
	burst := map[string]int{}

	for _, e := range evs {
		if e.Event == eventReached {
			burst[e.TS.UTC().Format("2006-01-02T15:04")]++
		}
	}

	for _, e := range evs {
		if e.Event == eventGate && !e.TS.Before(from) && e.TS.Before(to) {
			gates[e.TS.In(loc).Format(time.DateOnly)]++
		}

		if e.Task == "" {
			continue
		}

		t := tasks[e.Task]
		if t == nil {
			t = &taskTimes{}
			tasks[e.Task] = t
		}

		switch {
		case e.Event == eventAccepted:
			if t.accepted.IsZero() {
				t.accepted = e.TS
			}
		case e.Event == eventResult:
			// The first result after the seat took the task; one logged before it (a result of an earlier hand) is not its work.
			if t.result.IsZero() && !t.accepted.IsZero() && !e.TS.Before(t.accepted) {
				t.result = e.TS
			}
		case e.Event == eventReached && burst[e.TS.UTC().Format("2006-01-02T15:04")] > burstMax:
		case e.Event == eventMerged || e.Event == eventReached:
			if t.landed.IsZero() {
				t.landed = e.TS
			}
		case e.Event == eventTask && isDone(e.Detail):
			// Only a close before the landing counts, and the landing is not known yet: kept all, judged below.
			t.dones = append(t.dones, e.TS)
		}
	}

	type samples struct{ work, wait []time.Duration }

	byDay := map[string]*Day{}
	got := map[string]*samples{}

	day := func(date string) (*Day, *samples) {
		if byDay[date] == nil {
			byDay[date], got[date] = &Day{Date: date}, &samples{}
		}

		return byDay[date], got[date]
	}

	for date := range gates {
		d, _ := day(date)
		d.Gates = gates[date]
	}

	for _, t := range tasks {
		if t.landed.IsZero() || t.landed.Before(from) || !t.landed.Before(to) {
			continue
		}

		d, s := day(t.landed.In(loc).Format(time.DateOnly))
		d.Landed++

		if !t.result.IsZero() && !t.result.After(t.landed) {
			s.work = append(s.work, t.result.Sub(t.accepted))
		}

		if done, ok := lastBefore(t.dones, t.landed); ok {
			s.wait = append(s.wait, t.landed.Sub(done))
		}
	}

	out := make([]Day, 0, len(byDay))

	for date, d := range byDay {
		s := got[date]
		d.WorkN, d.WaitN = len(s.work), len(s.wait)
		d.Work, d.Wait, d.WaitP90 = median(s.work), median(s.wait), percentile(s.wait, 90)
		out = append(out, *d)
	}

	slices.SortFunc(out, func(a, b Day) int { return strings.Compare(a.Date, b.Date) })

	return out
}

// isDone reports whether a task event's detail is a close: "done", or "done, note: ...".
func isDone(detail string) bool {
	return detail == detailDone || strings.HasPrefix(detail, detailDone+",")
}

// lastBefore is the latest of ts that is not after at.
func lastBefore(ts []time.Time, at time.Time) (time.Time, bool) {
	var best time.Time

	for _, t := range ts {
		if !t.After(at) && t.After(best) {
			best = t
		}
	}

	return best, !best.IsZero()
}

// median is the middle of ds (the mean of the two middle ones when there is an even number); zero for none.
func median(ds []time.Duration) time.Duration {
	if len(ds) == 0 {
		return 0
	}

	s := slices.Sorted(slices.Values(ds))
	mid := len(s) / 2

	if len(s)%2 == 1 {
		return s[mid]
	}

	return (s[mid-1] + s[mid]) / 2
}

// percentile is the nearest-rank p-th percentile of ds; zero for none.
func percentile(ds []time.Duration, p int) time.Duration {
	if len(ds) == 0 {
		return 0
	}

	s := slices.Sorted(slices.Values(ds))
	rank := (p*len(s) + 99) / 100 // ceil(p*n/100)

	return s[max(rank, 1)-1]
}

// Span is a duration in the words a line carries: 44m, 3h21m, 2d3h; under a minute, <1m.
func Span(d time.Duration) string {
	d = d.Round(time.Minute)

	switch {
	case d < time.Minute:
		return "<1m"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 48*time.Hour:
		if m := int(d % time.Hour / time.Minute); m > 0 {
			return fmt.Sprintf("%dh%dm", int(d/time.Hour), m)
		}

		return fmt.Sprintf("%dh", int(d/time.Hour))
	}

	if h := int(d % (24 * time.Hour) / time.Hour); h > 0 {
		return fmt.Sprintf("%dd%dh", int(d/(24*time.Hour)), h)
	}

	return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
}

// Words is the day as a line: `28 landed · work 22m · wait 44m (p90 3h21m) · 9 red gates`. What was not measured is a dash; a
// part with nothing to say (no task landed, no gate failed) is left out.
func (d Day) Words() string {
	parts := []string{fmt.Sprintf("%d landed", d.Landed)}

	if d.Landed > 0 {
		work, wait := "work -", "wait -"
		if d.WorkN > 0 {
			work = "work " + Span(d.Work)
		}

		if d.WaitN > 0 {
			wait = "wait " + Span(d.Wait) + " (p90 " + Span(d.WaitP90) + ")"
		}

		parts = append(parts, work, wait)
	}

	switch d.Gates {
	case 0:
	case 1:
		parts = append(parts, "1 red gate")
	default:
		parts = append(parts, fmt.Sprintf("%d red gates", d.Gates))
	}

	return strings.Join(parts, " · ")
}
