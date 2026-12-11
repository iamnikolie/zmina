package doctor

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
)

// CheckUnacked includes lines no longer in any delivery queue. A missing ack leaves the action unknown.
func CheckUnacked(st *shift.State, add func(name, level, format string, args ...any)) {
	counts := map[string]int{}
	for _, line := range st.Acks {
		if line != nil && line.Capped() {
			counts[line.Role]++
		}
	}
	for _, role := range slices.Sorted(maps.Keys(counts)) {
		n := counts[role]
		add("state", "warn", "%s has %d unacked %s at the repeat limit. Inspect with zmina lines unacked --capped --role %s",
			role, n, txt.Plural(n, "line", "lines"), role)
	}
}

// FailureHolds are the roles whose queues are held for a failed turn at now, by the test the delivery and zmina ls use: only a
// record of the role's live session that still stands counts (shift.Shift.FailureHolds), so a hold the owner's message went
// through, or a turn since ended, or a restart took away, is not reported.
func FailureHolds(c *crew.Crew, st *shift.State, now time.Time) []shift.FailureHold {
	if st == nil {
		st = shift.NewState()
	}

	s := &shift.Shift{Crew: c, Reg: &registry.Registry{Namespace: c.Namespace}, State: st}

	return s.FailureHolds(now)
}

// CheckFailureHolds says which roles' queues wait for a failed turn that is not a transient one: a usage limit or an account
// problem. The roles' own turns end on it and nobody reads their queues; for the dispatcher, which hears of everything else,
// that is the whole crew's signals and notes, and the note that would tell the owner is one of them. So the owner is told
// here and in zmina ls, and the log has an event, and not by a note to a dispatcher that cannot read it. The times are in the
// crew's location.
func CheckFailureHolds(c *crew.Crew, st *shift.State, holds []shift.FailureHold, add func(name, level, format string, args ...any)) {
	for _, h := range holds {
		if h.Class.Kind == shift.KindTransient {
			continue
		}

		until := h.Until.In(c.Location()).Format("15:04 MST")

		if h.Role != c.Dispatcher {
			add("holds", "warn", "%s: its last turn ended in an API error, %s (%s): its queued lines wait until %s, or its next turn "+
				"or a restart", h.Role, h.Class.Words(), txt.Clip(h.Text, 80), until)

			continue
		}

		waiting := ""
		if st != nil {
			waiting = fmt.Sprintf(" (%d signals of at most %d, %d notes, %d lines of its own waiting; a new signal past the most is "+
				"refused)", len(st.Signals), shift.SignalsMax, len(st.Notes), len(st.Role(h.Role).Inbox))
		}

		add("holds", "warn", "%s: its last turn ended in an API error, %s (%s): its queue, the crew's signals and the health notes "+
			"wait%s until %s, or its next turn or a restart; it cannot tell you, so this is the owner's to look at: zmina peek %s",
			h.Role, h.Class.Words(), txt.Clip(h.Text, 80), waiting, until, h.Role)
	}
}

// CheckTagHolds names the Claude roles whose lines are held because their session was not told its start's tag: after an
// upgrade from a zmina that kept no tag record, a role compacted before it; or a role whose session-start hook did not run.
// Nothing reaches such a role until it is restarted on its conversation, so each is named with the command.
func CheckTagHolds(holds []shift.TagHold, add func(name, level, format string, args ...any)) {
	for _, h := range holds {
		add("holds", "warn", "%s: its session was not told its start's tag (compacted before this zmina recorded it, or its "+
			"session-start hook did not run): its lines are held, %d waiting; restart it on its conversation: zmina restart %s "+
			"--continue", h.Role, h.Waiting, h.Role)
	}
}
