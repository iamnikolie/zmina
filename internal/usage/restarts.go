package usage

import (
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/shift"
)

// Restart is one restart of a role for its context (restart_at, restart_idle, restart_done), from the crew's
// event log.
type Restart struct {
	Node string    `json:"node,omitempty"`
	Crew string    `json:"crew,omitempty"`
	Role string    `json:"role"`
	At   time.Time `json:"at"`
	Task string    `json:"task,omitempty"`
	Why  string    `json:"why,omitempty"`
	// Outcome is how the restart's rotation ended (rebuilt, resumed, lost) or "open" while it has not; empty when no record of
	// it is found (an older zmina, or a record removed). It is read from the rotation records, never written.
	Outcome string `json:"outcome,omitempty"`
}

// restartRecordSlack is how far apart a restarted event and the start its rotation's record shows may be for them to be one
// restart: the event is logged right after the start's line, a beat that finished a dead one's restart a little later.
const restartRecordSlack = 5 * time.Minute

// Restarts reads the crews' restarts since a time; a copy's (dev#2) count as its role's, as its turns do.
func Restarts(crews []Crew, node string, since time.Time) []Restart {
	var out []Restart

	for _, uc := range crews {
		c, err := crew.Load(uc.Path)
		if err != nil {
			continue // Cells names the crew it could not read
		}

		evs, _ := (&events.Log{Path: c.Layout().Events()}).Read(events.Filter{Since: since})
		recorded := restartRotations(c)

		for _, e := range evs {
			if e.Event != "restarted" {
				continue
			}

			role, _, _ := strings.Cut(e.Role, "#")
			why, _, _ := strings.Cut(e.Detail, ";")
			out = append(out, Restart{Node: node, Crew: uc.Key, Role: role, At: e.TS, Task: e.Task, Why: why,
				Outcome: recorded.outcomeOf(e.Role, why, e.TS)})
		}
	}

	return out
}

// restartRecords are a crew's rotations of the ticker's restarts (restart_at, restart_idle, restart_done), each used once.
type restartRecords struct {
	rots []shift.Rotation
	used []bool
}

// restartRotations reads the crew's rotation records for the restarts of the window; a record that is not there or does not read
// leaves every restart without an outcome.
func restartRotations(c *crew.Crew) *restartRecords {
	rots, _ := shift.ReadRotations(c.Layout(), "")

	rots = slices.DeleteFunc(rots, func(r shift.Rotation) bool {
		return r.Started.IsZero() || r.Kind != shift.KindRestartAt && r.Kind != shift.KindRestartIdle && r.Kind != shift.KindRestartDone
	})

	return &restartRecords{rots: rots, used: make([]bool, len(rots))}
}

// outcomeOf is how the restart of a role (a copy by its own name) for a reason, logged at a time, ended: the nearest record not
// taken by another restart that started within restartRecordSlack of it, with the same words for why. Empty when there is none.
func (rr *restartRecords) outcomeOf(role, why string, at time.Time) string {
	best, gap := -1, restartRecordSlack+1

	for i, r := range rr.rots {
		d := r.Started.Sub(at).Abs()
		if rr.used[i] || r.Role != role || r.Why != why || d > restartRecordSlack || d >= gap {
			continue
		}

		best, gap = i, d
	}

	if best < 0 {
		return ""
	}

	rr.used[best] = true

	r := rr.rots[best]
	if r.Open() {
		return "open"
	}

	return r.Closed.Outcome
}
