package learn

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/events"
)

func ev(ts time.Time, role, name, detail string) events.Event {
	return events.Event{TS: ts, Role: role, Event: name, Detail: detail}
}

func TestClassify(t *testing.T) {
	now := time.Now()

	cases := []struct {
		e           events.Event
		signal, den string
	}{
		{ev(now, "dev", "panic", "tick: boom"), "panic", ""},
		{ev(now, "", "state-unsaved", "tick: disk full"), "state-unsaved", ""},
		{ev(now, "rev", "review-verdict", "reject, round 1: Major"), "", DenReviews},
		{ev(now, "rev", "review-verdict", "reject, round 2: Major"), "review-reject-again", DenReviews},
		{ev(now, "rev", "review-verdict", "reject, round 12: x"), "review-reject-again", DenReviews},
		{ev(now, "rev", "review-verdict", "accept, round 3: ok"), "", DenReviews},
		{ev(now, "dev", "task-reopened", "done -> active"), "task-reopened", ""},
		{ev(now, "dev", "task-reopened", "dropped -> active"), "", ""},
		{ev(now, "dev", "task", "done"), "", DenTasks},
		{ev(now, "dev", "task", "done, note: shipped"), "", DenTasks},
		{ev(now, "dev", "task", "dropped"), "", ""},
		{ev(now, "dev", "asked", "A-3 decision: which"), "asked", ""},
		{ev(now, "dev", "asked", "A-3 edited: text"), "", ""},
		{ev(now, "zmina", "lapsed", "A-3"), "lapsed", ""},
		{ev(now, "dev", "ask-over-budget", "8 of 8 in 7 days: which"), "ask-over-budget", ""},
		{ev(now, "dev", "after-merge-env", "no network"), "", ""},
		{ev(now, "dev", "up", ""), "", ""},
	}

	for _, c := range cases {
		signal, den := Classify(c.e)
		assert.Equal(t, c.signal, signal, "%s %q", c.e.Event, c.e.Detail)
		assert.Equal(t, c.den, den, "%s %q", c.e.Event, c.e.Detail)
	}
}

func TestCountSkipsTheLogsFirstDayAndKeepsZeroDays(t *testing.T) {
	loc := time.FixedZone("x", 3600)
	at := func(day, hour int) time.Time { return time.Date(2026, 11, day, hour, 0, 0, 0, loc) }

	evs := []events.Event{
		ev(at(1, 22), "dev", "stuck", ""), // the log's first day: likely cut
		ev(at(2, 9), "dev", "stuck", ""),
		ev(at(2, 10), "rev", "stuck", ""),
		ev(at(2, 11), "dev", "task", "done"),
		ev(at(4, 0), "dev", "renoted", ""),
		// 23:30 in UTC is the next day on the crew's clock.
		ev(time.Date(2026, 11, 4, 23, 30, 0, 0, time.UTC), "dev", "panic", ""),
	}

	rows := Count(evs, loc, "acme", "", "2026-10-30", "2026-11-05")
	require.Len(t, rows, 4)
	assert.Equal(t, []string{"2026-11-02", "2026-11-03", "2026-11-04", "2026-11-05"},
		[]string{rows[0].Day, rows[1].Day, rows[2].Day, rows[3].Day})
	assert.Equal(t, map[string]int{"dev": 1, "rev": 1}, rows[0].Counts["stuck"])
	assert.Equal(t, 2, rows[0].Total("stuck"))
	assert.Equal(t, 1, rows[0].Den[DenTasks])
	assert.Empty(t, rows[1].Counts, "a quiet day is a row of zeros")
	assert.Equal(t, 1, rows[2].Total("renoted"))
	assert.Equal(t, 1, rows[3].Total("panic"))
	assert.Equal(t, "acme", rows[3].Crew)
}

func TestStoreAddsADayOnceAndDropsTheOld(t *testing.T) {
	s := Store{Path: filepath.Join(t.TempDir(), "learn", "counts.jsonl")}

	n, err := s.Add([]Row{{Day: "2026-11-02", Crew: "acme", Counts: map[string]map[string]int{"stuck": {"dev": 2}}}}, "2026-11-03")
	require.NoError(t, err)
	assert.Equal(t, 1, n)

	n, err = s.Add([]Row{
		{Day: "2026-11-02", Crew: "acme", Counts: map[string]map[string]int{"stuck": {"dev": 9}}},
		{Day: "2026-11-02", Crew: "acme", Node: "box"},
		{Day: "2026-11-03", Crew: "acme"},
	}, "2026-11-04")
	require.NoError(t, err)
	assert.Equal(t, 2, n, "the day already counted is not counted again")

	rows, err := s.Load()
	require.NoError(t, err)
	require.Len(t, rows, 3)
	assert.Equal(t, 2, rows[0].Total("stuck"), "the first count stands")
	assert.Equal(t, "2026-11-03", Last(rows, "acme", ""))
	assert.Equal(t, "2026-11-02", Last(rows, "acme", "box"))
	assert.Empty(t, Last(rows, "other", ""))

	_, err = s.Add(nil, AddDays("2026-11-03", Keep))
	require.NoError(t, err)
	rows, err = s.Load()
	require.NoError(t, err)
	require.Len(t, rows, 1, "rows older than the history's reach go")
	assert.Equal(t, "2026-11-03", rows[0].Day)
}

// series makes rows for days, oldest first, with the count of a signal on each.
func series(last, signal string, counts []int) []Row {
	rows := make([]Row, 0, len(counts))

	for i, n := range counts {
		r := Row{Day: AddDays(last, i-len(counts)+1), Crew: "acme"}
		if n > 0 {
			r.Counts = map[string]map[string]int{signal: {"dev": n}}
		}

		rows = append(rows, r)
	}

	return rows
}

func find(all []Rise, signal string) Rise {
	for _, r := range all {
		if r.Signal == signal {
			return r
		}
	}

	return Rise{}
}

func TestJudge(t *testing.T) {
	const last = "2026-11-29"

	week := func(n int) []int { // n events spread over a week, the last on its last day
		w := make([]int, 7)
		for i := range n {
			w[6-i%7]++
		}

		return w
	}

	concat := func(ws ...[]int) []int {
		var out []int
		for _, w := range ws {
			out = append(out, w...)
		}

		return out
	}

	t.Run("a steady signal does not rise", func(t *testing.T) {
		r := find(Judge(series(last, "stuck", concat(week(4), week(4), week(4), week(4), week(4))), last, 5, nil), "stuck")
		assert.InDelta(t, 4.0, r.M, 0.001)
		assert.Equal(t, 9, r.Need, "ceil(4 + 2.5*2)")
		assert.False(t, r.Risen)
		assert.Equal(t, []int{4, 4, 4, 4, 4}, r.Weeks)
	})

	t.Run("a tripled one does", func(t *testing.T) {
		r := find(Judge(series(last, "stuck", concat(week(4), week(4), week(4), week(4), week(12))), last, 5, nil), "stuck")
		assert.True(t, r.Risen)
		assert.True(t, r.Fresh())
		assert.Equal(t, map[string]int{"acme": 12}, r.Crews)
		assert.Equal(t, map[string]int{"dev": 12}, r.Roles)
	})

	t.Run("two events from nothing are below the floor", func(t *testing.T) {
		r := find(Judge(series(last, "renoted", concat(week(0), week(0), week(0), week(0), week(2))), last, 1, nil), "renoted")
		assert.Equal(t, Floor, r.Need)
		assert.False(t, r.Risen)
	})

	t.Run("a rise that stopped burning is not one", func(t *testing.T) {
		counts := concat(week(0), week(0), week(0), week(0), []int{3, 3, 0, 0, 0, 0, 0})
		r := find(Judge(series(last, "renoted", counts), last, 1, nil), "renoted")
		assert.False(t, r.Burning)
		assert.False(t, r.Risen)
	})

	t.Run("one panic is a rise with no base", func(t *testing.T) {
		r := find(Judge(series(last, "panic", concat(week(1), week(1), week(1), week(1), week(1))), last, 1, nil), "panic")
		assert.True(t, r.Hard)
		assert.True(t, r.Risen)
	})

	t.Run("a young series needs five", func(t *testing.T) {
		r := find(Judge(series(last, "stuck", concat(week(0), week(4))), last, 2, nil), "stuck")
		assert.True(t, r.Young)
		assert.False(t, r.Risen)
		assert.Equal(t, []int{0, 4}, r.Weeks)

		r = find(Judge(series(last, "stuck", concat(week(0), week(5))), last, 3, nil), "stuck")
		assert.True(t, r.Risen)
		assert.Equal(t, []int{-1, 0, 5}, r.Weeks, "a week with no day counted is unknown")
	})

	t.Run("a reported rise sleeps until it gets worse", func(t *testing.T) {
		rows := series(last, "stuck", concat(week(4), week(4), week(4), week(4), week(12)))
		r := find(Judge(rows, last, 1, map[string]int{"stuck": 12}), "stuck")
		assert.True(t, r.Risen)
		assert.True(t, r.Snoozed)
		assert.Empty(t, Risen([]Rise{r}))

		r = find(Judge(rows, last, 1, map[string]int{"stuck": 11}), "stuck")
		assert.False(t, r.Snoozed)
	})

	t.Run("a signal is judged per unit when the work moved more than twofold", func(t *testing.T) {
		rows := series(last, "task-reopened", concat(week(2), week(2), week(2), week(2), week(6)))
		for i := range rows {
			rows[i].Den = map[string]int{DenTasks: 1}
			if i >= len(rows)-7 {
				rows[i].Den[DenTasks] = 3 // three times the tasks closed
			}
		}

		r := find(Judge(rows, last, 1, nil), "task-reopened")
		assert.True(t, r.PerUnit)
		assert.InDelta(t, 6.0, r.M, 0.001)
		assert.False(t, r.Risen, "three times the reopenings at three times the work is no rise")
	})

	t.Run("the crews are summed, and say where it came from", func(t *testing.T) {
		rows := append(series(last, "stuck", concat(week(0), week(0), week(0), week(0), week(3))),
			series(last, "stuck", concat(week(0), week(0), week(0), week(0), week(3)))...)
		for i := len(rows) / 2; i < len(rows); i++ {
			rows[i].Node = "box"
		}

		r := find(Judge(rows, last, 1, nil), "stuck")
		assert.Equal(t, 6, r.X)
		assert.Equal(t, map[string]int{"acme": 3, "box/acme": 3}, r.Crews)
		assert.True(t, r.Risen)
	})
}

func TestRisenPutsHardFirst(t *testing.T) {
	got := Risen([]Rise{
		{Signal: "a", X: 4, Need: 3, Risen: true},
		{Signal: "b", X: 9, Need: 3, Risen: true},
		{Signal: "c", X: 1, Need: 1, Risen: true, Hard: true},
		{Signal: "d", X: 9, Need: 3},
	})
	require.Len(t, got, 3)
	assert.Equal(t, []string{"c", "b", "a"}, []string{got[0].Signal, got[1].Signal, got[2].Signal})
}
