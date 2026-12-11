package planning

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/stretchr/testify/require"
)

func TestOvernightEvidenceAndDeadline(t *testing.T) {
	raw, err := os.ReadFile("../../examples/overnight.json")
	require.NoError(t, err)
	deadline := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	from := deadline.Add(-5 * time.Hour)
	r, err := Compare(raw, from, deadline, 30*time.Minute)
	require.NoError(t, err)
	require.Len(t, r.Plans, 4)
	require.True(t, r.Plans[0].Frontier)
	require.Equal(t, 100.0, r.Plans[0].SlackMinutes)
	require.Equal(t, int64(1900), r.Plans[0].Cost)
	for _, p := range r.Plans[1:] {
		require.False(t, p.Feasible)
		require.True(t, p.Slack < 0 || len(p.Missing) > 0)
	}
	require.Equal(t, []string{"read"}, r.Plans[1].Missing)
	_, err = Compare([]byte(strings.Replace(string(raw), `"after":["draft"]`, `"after":["release"]`, 1)), from, deadline, 0)
	require.ErrorContains(t, err, "cyclic")
	_, err = Compare([]byte(strings.Replace(string(raw), `"after":["draft"]`, `"after":["bad"]`, 1)), from, deadline, 0)
	require.ErrorContains(t, err, "unknown dependency")
	_, err = Compare(raw, deadline, from, 0)
	require.Error(t, err)
}

func TestOvernightCapacityAndTradeoffs(t *testing.T) {
	deadline := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	cost := int64(100)
	yes := true
	a := Choice{Method: "known", Role: "dev", Minutes: 60, Cost: &cost, Risk: 2, Reversible: &yes, Evidence: map[string]string{"ok": "receipt"}}
	b := a
	b.Method = "slow"
	b.Minutes = 120
	brief := Brief{Goal: "guide", Capacity: map[string]int{"dev": 1}, Acceptance: map[string]string{"ok": "readable"}, Steps: []Step{
		{ID: "a", Choices: []Choice{a, b}},
		{ID: "b", Choices: []Choice{a}},
		{ID: "c", After: []string{"a", "b"}, Choices: []Choice{a}},
	}}
	for n := 1; n <= 2; n++ {
		brief.Capacity["dev"] = n
		raw, err := json.Marshal(brief)
		require.NoError(t, err)
		r, err := Compare(raw, deadline.Add(-4*time.Hour), deadline, 0)
		require.NoError(t, err)
		require.True(t, r.Plans[0].Frontier)
		require.False(t, r.Plans[1].Frontier)
		require.True(t, r.Plans[1].Feasible)
		require.Equal(t, time.Duration(n)*time.Hour, r.Plans[0].Slack)
		for _, p := range r.Plans {
			for i, x := range p.Slots {
				for _, y := range p.Slots[i+1:] {
					if x.Seat == y.Seat || y.Step == "c" {
						require.False(t, x.End.After(y.Start))
					}
				}
			}
		}
	}
}

func TestScreenEvidenceOnly(t *testing.T) {
	now := time.Unix(1000000, 0)
	brief := "Prepare a draft for visitors"
	tasks := []task.Task{
		{ID: "T-1", Asked: brief, State: task.Open, Updated: now},
		{ID: "T-2", Asked: strings.ToLower(brief), State: task.Done, Updated: now.Add(time.Hour), Closed: &task.Closure{State: task.Done}, Reached: &task.Reached{Into: "main", Commit: strings.Repeat("a", 40)}},
		{ID: "T-3", Asked: brief, State: task.Open, Updated: now, Project: "other"},
		{ID: "T-4", Asked: brief, State: task.Open, Updated: now, By: "schedule"},
	}
	laterItems := []later.Item{{ID: "L-1", Text: "Another item", Created: now.Add(-3 * time.Hour)}, {ID: "L-2", Text: "Also parked", Created: now.Add(-3 * time.Hour), Reviewed: now}}
	r := Screen(tasks, nil, laterItems, "", "", "", now.Add(-time.Hour), nil)
	require.Len(t, r.Candidates, 2)
	require.Equal(t, "L-1", r.Candidates[0].ID)
	require.Contains(t, r.Candidates[1].Evidence, "T-2")
	r = Screen(tasks, []work.Work{{ID: "W-1", Title: "different", State: work.Done}}, nil, brief, "other", "", now, nil)
	require.Len(t, r.Candidates, 1)
	require.Contains(t, r.Candidates[0].Evidence, "T-3")
	require.Equal(t, task.Open, tasks[0].State)
}

func TestScreenRejectsUnprovedDelivery(t *testing.T) {
	item := task.Task{ID: "T-1", Asked: "Publish the field guide", State: task.Done, Closed: &task.Closure{State: task.Done, Gen: 2}, Result: &record.Ref{Revision: "revision", Gen: 1}}
	inspect := func(readable bool) int {
		return len(Screen([]task.Task{item}, nil, nil, item.Asked, "", "", time.Now(), func(id, rev string) bool { return readable && id == item.ID && rev == item.Result.Revision }).Candidates)
	}
	require.Zero(t, inspect(true))
	item.Result.Gen = 2
	require.Zero(t, inspect(false))
	require.Equal(t, 1, inspect(true))
	item.Closed.Review = &task.ReviewDue{Task: "T-2"}
	require.Zero(t, inspect(true))
	item.Result = nil
	item.Closed.Review = nil
	item.Reached = &task.Reached{}
	require.Zero(t, inspect(false))
}
