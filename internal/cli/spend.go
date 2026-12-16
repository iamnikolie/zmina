package cli

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/flow"
	"github.com/iamnikolie/zmina/internal/limits"

	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/usage"
)

// ClosedCost prints a closed task's cost line, nothing when no turn is found for it.
func (a *App) ClosedCost(t task.Task) {
	_ = a.ReadState(func(s *shift.Shift) error {
		if line := a.TaskCost(t, s); !strings.HasSuffix(line, NoTurns) {
			fmt.Fprintln(a.Out, line)
		}

		return nil
	})
}

const NoTurns = "no turns of its own found"

// TaskCost is one task's cost line: its own turns, and the ones it shares with other tasks held at the same time.
func (a *App) TaskCost(t task.Task, s *shift.Shift) string {
	prices, err := cost.Load(PricesPath())
	if err != nil {
		return "cost: " + err.Error()
	}

	cells, _ := usage.Cells([]usage.Crew{{Key: a.CrewKey(), Path: s.Crew.Path}}, "", t.Created.Add(-time.Minute), prices)

	var own, shared []cost.Cell

	for _, c := range cells {
		switch {
		case c.Task == t.ID:
			own = append(own, c)
		case c.How == cost.Shared && slices.Contains(strings.Split(strings.TrimPrefix(c.Task, cost.Shared+" "), "+"), t.ID):
			shared = append(shared, c)
		}
	}

	r := cost.Total(own)
	if r.Turns == 0 && len(shared) == 0 {
		return "cost: " + NoTurns
	}

	line := fmt.Sprintf("cost: %s API-equivalent · %d turns", txt.Dollars(r.Cost), r.Turns)
	if r.Turns > 0 {
		line += " · " + r.Mix() + " · by " + r.HowMix()
	}

	if sh := cost.Total(shared); sh.Turns > 0 {
		line += fmt.Sprintf(" · and %s in %d turns shared with other tasks held at once", txt.Dollars(sh.Cost), sh.Turns)
	}

	if r.Unpriced > 0 {
		line += fmt.Sprintf(" · %d turns unpriced", r.Unpriced)
	}

	if t.Budget > 0 {
		state := "within"
		if r.Cost > t.Budget {
			state = "over"
		}

		line += fmt.Sprintf(" · %s its %s budget", state, txt.Dollars(t.Budget))
	}

	return line
}

// LoopWaits reports whether loop work of a class (background unless --class says otherwise) for a role waits now, and why in words:
// its plan is spent ahead of the weekly pace (zmina task new --loop).
func (a *App) LoopWaits(s *shift.Shift, role string, class task.Class) (string, bool) {
	p, waits := a.ClassWaits(s, role, class)
	if !waits {
		return "", false
	}

	return fmt.Sprintf("loop work for %s waits while %s (zmina limits)", role, p), true
}

// ClassWaits reports whether work of a class for a role waits now for its plan's pace (shift.ClassWaits), with the pace it read. A
// role the crew does not know is left to the command that makes the task, which says so.
func (a *App) ClassWaits(s *shift.Shift, role string, class task.Class) (limits.Pace, bool) {
	r, err := s.Role(role)
	if err != nil {
		return limits.Pace{}, false
	}

	rep, err := limits.Collect(s.Crew.Layout().Limits(), s.Crew.CodexHomes(), s.Crew.LimitsPolicy(), s.Now())
	if err != nil {
		fmt.Fprintln(a.Err, "zmina: warning:", err)
	}

	return shift.ClassWaits(r, &rep, class)
}

// PacedFor is the wait a task of a class for a role is made with while its class waits for the plan's pace (ledger.NewTask.Paced);
// nil when it goes now.
func (a *App) PacedFor(s *shift.Shift, role string, class task.Class) *task.Paced {
	p, waits := a.ClassWaits(s, role, class)
	if !waits {
		return nil
	}

	return &task.Paced{Since: s.Now(), Why: fmt.Sprintf("%s work waits while %s", class, p)}
}

// PacedLine is what task show says of a task that waits for its plan's pace: `since 2030-01-08 14:02: background work waits while …`.
func PacedLine(t task.Task, loc *time.Location) string {
	if !t.WaitsForPace() {
		return ""
	}

	return "since " + t.Paced.Since.In(loc).Format("2006-01-02 15:04") + ": " + t.Paced.Why
}

// ClassLine is a task's class as task show says it: `urgent`, `background (its default)`; empty for a task that is normal by
// default, which says nothing.
func ClassLine(t task.Task) string {
	switch {
	case t.Class != "" && t.Class == t.ClassOf():
		return string(t.Class)
	case t.ClassOf() != task.Normal:
		return string(t.ClassOf()) + " (its default)"
	}

	return ""
}

// FlowLookback includes earlier task creation, handoff and send-back events in the measurements.
const FlowLookback = 7 * 24 * time.Hour

// FlowDays is the flow of the days from the start of `from` (a day of the crew's zone) to the end of today.
func FlowDays(c *crew.Crew, now, from time.Time) ([]flow.Day, error) {
	loc := c.Location()
	from = DayStart(from, loc)
	end := DayStart(now, loc).AddDate(0, 0, 1)

	evs, err := EventLog(c).Read(events.Filter{Since: from.Add(-FlowLookback)})
	if err != nil {
		return nil, err
	}

	return flow.Compute(evs, from, end, loc), nil
}

// DayStart is midnight at the start of t's day in loc.
func DayStart(t time.Time, loc *time.Location) time.Time {
	t = t.In(loc)

	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
}

// FlowLine carries today's measures in ls. It stays empty when nothing landed today or the log is unavailable.
func FlowLine(c *crew.Crew, now time.Time) string {
	days, err := FlowDays(c, now, now)
	if err != nil {
		return ""
	}

	for _, d := range days {
		if d.Date == now.In(c.Location()).Format(time.DateOnly) && d.Landed > 0 {
			return "flow today: " + d.Words()
		}
	}

	return ""
}

// HoldWords is a hold in one line, as zmina limits and zmina ls say it: `claude 5h window at 97%, until 14:00 (6 roles, 14
// lines waiting)`.
func HoldWords(h limits.HoldInfo, now time.Time) string {
	roles := fmt.Sprintf("%d %s", len(h.Roles), txt.Plural(len(h.Roles), "role", "roles"))

	return fmt.Sprintf("%s (%s, %d %s waiting)", shift.PlanHoldWords(h.Hold, now, h.Reset.Location()), roles, h.Lines,
		txt.Plural(h.Lines, "line", "lines"))
}

// HoldFooter is the line zmina ls ends with for each plan hold that is on: nothing is delivered to the plan's roles until the
// window resets, and the owner's own line goes through.
func HoldFooter(s *shift.Shift) []string {
	now := s.Now()

	var out []string

	for _, h := range s.PlanHolds(now) {
		out = append(out, "hold: "+HoldWords(h, now)+"; the owner's own line passes (zmina limits)")
	}

	for _, line := range WaitLines(s.PlanWaits(now), now) {
		out = append(out, "release: "+line)
	}

	return out
}

// ScoutLine is what watch ls says of a scout under its table.
func ScoutLine(name string, v *shift.ScoutView) string {
	seat := "the routes pick"
	if v.Seat != "" {
		seat = v.Seat
	}

	var parts []string

	switch {
	case v.Paused:
		parts = append(parts, shift.PauseWhy(name, v.Empty[:v.PauseAfter]))
	case v.Open != "":
		parts = append(parts, v.Open+" open: no new task until it closes")
	}

	if !v.Paused && len(v.Empty) > 0 && v.PauseAfter > 0 {
		parts = append(parts, fmt.Sprintf("%d of %d empty closes", len(v.Empty), v.PauseAfter))
	}

	out := fmt.Sprintf("%s is a scout: %s; memory %s", name, seat, v.Memory)
	if len(parts) > 0 {
		out += "; " + strings.Join(parts, "; ")
	}

	return out
}
