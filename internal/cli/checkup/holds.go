package checkup

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli/ops/budget"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/limits"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
)

// CheckPlanHolds says which plans are held, in zmina doctor: the window, until when, what waits, and for a plan the dispatcher
// bills too, that it cannot read the note that tells of it, so the owner is told here, by the event and by the todo item that
// blocks it.
func CheckPlanHolds(c *crew.Crew, st *shift.State, now time.Time, add func(name, level, format string, args ...any)) {
	// A holds file that does not read holds nothing: said here, and the next beat moves it aside (one of a newer zmina it leaves alone).
	if _, err := limits.ReadBook(c.Layout().Limits()); err != nil {
		if errors.Is(err, limits.ErrBookFuture) {
			add("holds", "warn", "%v: nothing is held by it here, and nothing is written over it; upgrade zmina", err)
		} else {
			add("holds", "warn", "the holds file does not read (%v): nothing is held by it; the next beat moves it aside and writes a new one", err)
		}
	}

	if st == nil {
		st = shift.NewState()
	}

	for _, line := range budget.WaitLines((&shift.Shift{Crew: c, State: st}).PlanWaits(now), now) {
		add("holds", "ok", "release: %s", line)
	}

	for _, h := range budget.PlanHolds(c, st, now) {
		words := fmt.Sprintf("%s: nothing is delivered to %s until %s; %d %s wait, the owner's own line passes (zmina limits)",
			h.Label(), strings.Join(h.Roles, ", "), h.Reset.Format("Mon 15:04 MST"), h.Lines, txt.Plural(h.Lines, "line", "lines"))

		if d := c.Roles[c.Dispatcher]; d != nil && shift.PlanOf(d) == h.Plan {
			words += "; the dispatcher is held too and cannot tell you, so this is the owner's to look at"
			if h.Ask != "" {
				words += " (todo " + h.Ask + ")"
			}
		}

		add("holds", "warn", "%s", words)
	}
}

// SupersededFailureHolds takes from the failed-turn holds those a plan hold covers for as long: the role's queue waits for
// whichever ends later, and zmina doctor says that one.
func SupersededFailureHolds(c *crew.Crew, st *shift.State, holds []shift.FailureHold, now time.Time) []shift.FailureHold {
	if len(holds) == 0 {
		return holds
	}

	if st == nil {
		st = shift.NewState()
	}

	s := &shift.Shift{Crew: c, State: st}

	var out []shift.FailureHold

	for _, h := range holds {
		if p, held := s.PlanHold(h.Role, now); held && !h.Until.After(p.Reset) {
			continue
		}

		out = append(out, h)
	}

	return out
}
