package learning_test

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/learning"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/learn"
	"github.com/iamnikolie/zmina/internal/lesson"
)

// learnWeekCrew is a carrier with the weekly pass on and a rise to pass over; seat answers each model run with its
// budget.
func learnWeekCrew(t *testing.T, now time.Time, seat func(budget float64) float64) (*learning.Learning, *crew.Crew) {
	t.Helper()

	repo, _ := learnRepo(t)
	path := learnHome(t, "learn:\n  weekly: on\n  repo: "+repo+"\n", map[string][]events.Event{"default": {
		{TS: now.AddDate(0, 0, -40), Event: "up"}, {TS: now.AddDate(0, 0, -1), Event: "panic"},
	}})
	c, err := crew.Load(path)
	require.NoError(t, err)

	a := over(&cli.App{Out: io.Discard, Err: io.Discard, CrewFile: path})

	// The rise is in the history: a log lost later still has something to pass over.
	_, err = a.LearnCount(c, learn.Yesterday(now, c.Location()), now)
	require.NoError(t, err)

	*learning.LearnSeat = func(string) lesson.Seat {
		return func(_ context.Context, _, _, _ string, budget float64) ([]byte, error) {
			out, err := json.Marshal(map[string]any{"total_cost_usd": seat(budget),
				"structured_output": map[string]any{"candidates": []any{}}})

			return out, err
		}
	}
	t.Cleanup(func() { *learning.LearnSeat = nil; *learning.LearnNow = time.Now })

	return a, c
}

// learnWake forgets the rises a pass reported, so the next pass has them to pass over again.
func learnWake(t *testing.T, c *crew.Crew) {
	t.Helper()

	st, err := learn.ReadState(c)
	require.NoError(t, err)

	st.Snoozed = nil
	require.NoError(t, learn.SaveState(c, st))
}

func TestLearnLogOnlySpendBecomesDurable(t *testing.T) {
	now := time.Now()

	var budgets []float64

	a, c := learnWeekCrew(t, now, func(budget float64) float64 {
		budgets = append(budgets, budget)

		return 0.5
	})

	// An older zmina wrote this week's cost to the log only.
	require.NoError(t, learning.LogCrewErr(c, "learn-cost", "$3.00"))

	require.NoError(t, a.LearnPass(context.Background(), false, false))
	require.Equal(t, []float64{1}, budgets, "the log's spend is taken off the budget")

	monday := learn.Monday(now, c.Location())
	assert.InDelta(t, 3.5, learn.LoadState(c).WeekSpent(monday), 0.001, "the log's spend and the pass's are in the state")

	// The log goes: the week keeps what it spent.
	require.NoError(t, os.Remove(c.Layout().Events()))
	learnWake(t, c)
	require.NoError(t, a.LearnPass(context.Background(), false, false))
	require.Equal(t, []float64{1, 0.5}, budgets)
	assert.InDelta(t, 4.0, learn.LoadState(c).WeekSpent(monday), 0.001)
}

func TestLearnClockExcursionDoesNotRefundTheWeek(t *testing.T) {
	now := time.Now()

	var budgets []float64

	a, c := learnWeekCrew(t, now, func(budget float64) float64 {
		budgets = append(budgets, budget)

		return budget
	})

	require.NoError(t, a.LearnPass(context.Background(), false, false))
	require.Equal(t, []float64{4}, budgets)

	// The clock steps a week ahead and a pass runs there, then it comes back and the log is lost.
	*learning.LearnNow = func() time.Time { return now.AddDate(0, 0, 7) }
	learnWake(t, c)
	_ = a.LearnPass(context.Background(), false, false)

	*learning.LearnNow = func() time.Time { return now }

	require.NoError(t, os.Remove(c.Layout().Events()))
	learnWake(t, c)

	ran := len(budgets)
	require.NoError(t, a.LearnPass(context.Background(), false, false))
	assert.Len(t, budgets, ran, "the week's budget stays spent: no model run")

	st := learn.LoadState(c)
	assert.InDelta(t, 4.0, st.WeekSpent(learn.Monday(now, c.Location())), 0.001)
}

func TestLearnOldStateKeepsItsWeek(t *testing.T) {
	now := time.Now()

	var budgets []float64

	a, c := learnWeekCrew(t, now, func(budget float64) float64 {
		budgets = append(budgets, budget)

		return 0
	})
	monday := learn.Monday(now, c.Location())

	require.NoError(t, os.MkdirAll(learn.Dir(c), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(learn.Dir(c), "state.json"),
		[]byte(`{"counted":"2026-01-01","week":"`+monday+`","spent":3}`), 0o600))

	st, err := learn.ReadState(c)
	require.NoError(t, err)
	assert.InDelta(t, 3.0, st.WeekSpent(monday), 0.001)
	assert.Equal(t, "2026-01-01", st.Counted)

	// Saved, the pair is gone and the spend is under its week.
	require.NoError(t, learn.SaveState(c, st))

	raw, err := os.ReadFile(filepath.Join(learn.Dir(c), "state.json"))
	require.NoError(t, err)

	var saved map[string]any
	require.NoError(t, json.Unmarshal(raw, &saved))
	assert.NotContains(t, saved, "week")
	assert.NotContains(t, saved, "spent")
	assert.Equal(t, map[string]any{monday: 3.0}, saved["weeks"])

	require.NoError(t, a.LearnPass(context.Background(), false, false))
	assert.Equal(t, []float64{1}, budgets, "the old week's spend is off the budget")
}

func TestLearnWeekSpendOnlyRises(t *testing.T) {
	var st learn.State

	st.Charge("2026-11-30", 2)
	st.Raise("2026-11-30", 1)
	assert.InDelta(t, 2.0, st.WeekSpent("2026-11-30"), 0.001, "a smaller sum does not lower the week")

	st.Raise("2026-11-30", 3)
	st.Charge("2026-12-07", 1)
	assert.InDelta(t, 3.0, st.WeekSpent("2026-11-30"), 0.001, "another week leaves it as it is")
	assert.InDelta(t, 1.0, st.WeekSpent("2026-12-07"), 0.001)

	for i := range learn.KeepWeeks + 5 {
		st.Charge(time.Date(2030, 1, 7, 0, 0, 0, 0, time.UTC).AddDate(0, 0, 7*i).Format(time.DateOnly), 1)
	}

	assert.Len(t, st.Weeks, learn.KeepWeeks)
	assert.Zero(t, st.WeekSpent("2026-11-30"), "the oldest weeks go first")
}
