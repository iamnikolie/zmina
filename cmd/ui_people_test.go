package cmd

import (
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/usage"
)

// A seat's day is its replies on one task in a row as one span, a quiet past uiSpanGap or another task as the next;
// yesterday counts in its own day and never in today's lane; a copy is its own seat.
func TestPeopleSplitsADayIntoSpansBySeat(t *testing.T) {
	loc := time.FixedZone("crew", 3600)
	now := time.Date(2026, 12, 9, 15, 0, 0, 0, loc)
	at := func(h, m int) time.Time { return time.Date(2026, 12, 9, h, m, 0, 0, loc) }
	msg := func(when time.Time, cwd string) registry.Message {
		return registry.Message{At: when, Model: "claude-opus-5-5", Input: 1_000_000, Cwd: cwd}
	}

	tasks := []task.Task{{ID: "T-1", Role: "dev#3", Worktree: "/wt/t1"}, {ID: "T-2", Role: "dev#3", Worktree: "/wt/t2"}}
	ledgers := map[string]cost.Ledger{"default": cost.NewLedger(tasks, nil)}
	sessions := []cost.Session{
		{Crew: "default", Role: "dev#3", Group: "dev", Loc: loc, Messages: []registry.Message{
			msg(at(9, 0), "/wt/t1"), msg(at(9, 4), "/wt/t1"), msg(at(9, 30), "/wt/t1"),
			msg(at(10, 0), "/wt/t2/sub"), msg(now.Add(-24*time.Hour), "/wt/t1"),
		}},
		{Crew: "default", Role: "dev", Group: "dev", Loc: loc, Messages: []registry.Message{msg(at(11, 0), "")}},
		{Crew: "default", Role: usage.OutsideRole, Group: usage.OutsideRole, Loc: loc, Messages: []registry.Message{msg(at(11, 0), "")}},
	}

	seats := peopleOf(sessions, ledgers, cost.Builtin(), nil, now)

	if _, ok := seats["default/"+usage.OutsideRole]; ok {
		t.Fatal("an outside session is not a seat")
	}

	p := seats["default/dev#3"]
	if p == nil || seats["default/dev"] == nil {
		t.Fatalf("seats = %v, want dev#3 and dev apart", seats)
	}

	var got []string
	for _, s := range p.Lane {
		got = append(got, s.Task+" "+s.From.In(loc).Format("15:04")+"-"+s.To.In(loc).Format("15:04"))
	}

	want := []string{"T-1 09:00-09:04", "T-1 09:30-09:30", "T-2 10:00-10:00"}
	if len(got) != len(want) {
		t.Fatalf("lane = %v, want %v", got, want)
	}

	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("lane = %v, want %v", got, want)
		}
	}

	if p.Turns != 4 || p.Active != 15 {
		t.Fatalf("turns, active = %d, %d; want 4 replies today in 3 stretches (15 min: 9:00 and 9:04 share one)", p.Turns, p.Active)
	}

	if p.Days[uiPeopleDays-2] == 0 || p.Days[uiPeopleDays-1] != p.Today || p.Today == 0 {
		t.Fatalf("days = %v, today = %v: yesterday and today apart", p.Days, p.Today)
	}

	if p.Tasks["T-1"] <= p.Tasks["T-2"] || p.Model == "" {
		t.Fatalf("tasks = %v, model = %q", p.Tasks, p.Model)
	}

	done := doneOf("default", []task.Task{
		{ID: "T-1", Role: "dev#3", State: task.Done, Closed: &task.Closure{At: at(12, 0)}},
		{ID: "T-2", Role: "dev#3", State: task.Done, Closed: &task.Closure{At: now.Add(-8 * 24 * time.Hour)}},
		{ID: "T-3", Role: "dev", State: task.Dropped, Closed: &task.Closure{At: at(12, 0)}},
	}, now.Add(-uiPeopleDays*24*time.Hour))
	priceDone(done, seats)

	if len(done) != 1 || done[0].ID != "T-1" || done[0].Role != "dev#3" || done[0].Cost != p.Tasks["T-1"] {
		t.Fatalf("done = %+v, want T-1 alone with its cost", done)
	}
}
