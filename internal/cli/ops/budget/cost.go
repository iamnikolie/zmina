package budget

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/flow"
	"github.com/iamnikolie/zmina/internal/limits"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/usage"
)

const NoTurns = "no turns of its own found"

// TaskCost is one task's cost line: its own turns, and the ones it shares with other tasks held at the same time.
func TaskCost(crewKey string, t task.Task, s *shift.Shift) string {
	prices, err := cost.Load(PricesPath())
	if err != nil {
		return "cost: " + err.Error()
	}

	cells, _ := usage.Cells([]usage.Crew{{Key: crewKey, Path: s.Crew.Path}}, "", t.Created.Add(-time.Minute), prices)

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

// ClassWaits reports whether work of a class for a role waits now for its plan's pace (shift.ClassWaits), with the pace it read. A
// role the crew does not know is left to the command that makes the task, which says so.
func ClassWaits(errw io.Writer, s *shift.Shift, role string, class task.Class) (limits.Pace, bool) {
	r, err := s.Role(role)
	if err != nil {
		return limits.Pace{}, false
	}

	rep, err := limits.Collect(s.Crew.Layout().Limits(), s.Crew.CodexHomes(), s.Crew.LimitsPolicy(), s.Now())
	if err != nil {
		fmt.Fprintln(errw, "zmina: warning:", err)
	}

	return shift.ClassWaits(r, &rep, class)
}

// PacedFor is the wait a task of a class for a role is made with while its class waits for the plan's pace (ledger.NewTask.Paced);
// nil when it goes now.
func PacedFor(errw io.Writer, s *shift.Shift, role string, class task.Class) *task.Paced {
	p, waits := ClassWaits(errw, s, role, class)
	if !waits {
		return nil
	}

	return &task.Paced{Since: s.Now(), Why: fmt.Sprintf("%s work waits while %s", class, p)}
}

// FlowLookback includes earlier task creation, handoff and send-back events in the measurements.
const FlowLookback = 7 * 24 * time.Hour

// FlowDays is the flow of the days from the start of `from` (a day of the crew's zone) to the end of today.
func FlowDays(c *crew.Crew, now, from time.Time) ([]flow.Day, error) {
	loc := c.Location()
	from = DayStart(from, loc)
	end := DayStart(now, loc).AddDate(0, 0, 1)

	evs, err := cli.EventLog(c).Read(events.Filter{Since: from.Add(-FlowLookback)})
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

// HoldWords is a hold in one line, as zmina limits and zmina ls say it: `claude 5h window at 97%, until 14:00 (6 roles, 14
// lines waiting)`.
func HoldWords(h limits.HoldInfo, now time.Time) string {
	roles := fmt.Sprintf("%d %s", len(h.Roles), txt.Plural(len(h.Roles), "role", "roles"))

	return fmt.Sprintf("%s (%s, %d %s waiting)", shift.PlanHoldWords(h.Hold, now, h.Reset.Location()), roles, h.Lines,
		txt.Plural(h.Lines, "line", "lines"))
}
