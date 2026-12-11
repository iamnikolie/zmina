package work

import (
	"fmt"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
)

// Status is what a work is now, worked out from what it says, its steps and its parts, with no model.
type Status struct {
	State State `json:"state"`
	// WaitsOn is what it waits on when Waiting: owner, outside, work, date, later (a parked step), or a role or person by
	// name (a step waiting on them). WaitsWhat says who or what, in plain words; Asked what the owner is asked, when it
	// is the owner.
	WaitsOn   string `json:"waits_on,omitempty"`
	WaitsWhat string `json:"waits_what,omitempty"`
	Asked     string `json:"asked,omitempty"`
	// Now is the "now" line: what is happening and what comes next.
	Now string `json:"now"`
	// Steps and Parts count them; the Done counts are those done (a dropped one is neither open nor done).
	Steps     int `json:"steps"`
	StepsDone int `json:"steps_done"`
	Parts     int `json:"parts"`
	PartsDone int `json:"parts_done"`
	// ParkedOnly means every remaining step and part is parked. A role
	// called "later" and a mixed set of waiting parts are different cases.
	ParkedOnly bool `json:"parked_only,omitempty"`
	// Ready says every step and part is done and nothing is waited on: the sweep closes the work as done.
	Ready bool `json:"ready,omitempty"`
	// Idle says nothing holds the work and nothing moves it: no step at work or waiting, no part open, nothing waited on, and
	// it is not ready. It waits for a step (its first, or its own last once its parts are done) or for a close.
	Idle bool `json:"idle,omitempty"`
	// Held says every step and part is done, and it would be ready, but a wait of the work's own (work wait) holds it open: on
	// another work, on the owner, on an answer or a date.
	Held bool `json:"held,omitempty"`
	// Started is when the first step was made (the work's own time when it has none); Last when anything of it last changed.
	Started time.Time `json:"started"`
	Last    time.Time `json:"last"`
}

// ReviewPending reports whether a task closed as done still has its review to come: zmina made the review due with the
// close and has not made the review task yet. Such a step is not finished.
func ReviewPending(t task.Task) bool {
	return t.State == task.Done && t.Closed != nil && t.Closed.Review != nil && t.Closed.Review.Task == ""
}

// stepActive reports whether a step still holds the work: active, or done with its review still to come.
func stepActive(t task.Task) bool { return t.State.Active() || ReviewPending(t) }

// Derive works out the status of w from its steps (the tasks that name it) and the statuses of its parts (the works that
// name it as their parent), at now.
func Derive(w Work, steps []task.Task, parts []Status, now time.Time) Status {
	st := Status{Steps: len(steps), Parts: len(parts), Started: w.Created, Last: w.Updated}

	var open, waitingOwner, waitingOther, parked []task.Task

	// moved is when a step or a part last changed: a now line said after it stands.
	var moved time.Time

	for _, t := range steps {
		if t.Created.Before(st.Started) {
			st.Started = t.Created
		}

		if t.Updated.After(st.Last) {
			st.Last = t.Updated
		}

		if t.Updated.After(moved) {
			moved = t.Updated
		}

		switch {
		case t.State == task.Done && !ReviewPending(t):
			st.StepsDone++
		case t.State == task.Parked:
			parked = append(parked, t)
		case t.State == task.Waiting && t.On == "":
			waitingOwner = append(waitingOwner, t)
		case t.State == task.Waiting:
			waitingOther = append(waitingOther, t)
		case stepActive(t):
			open = append(open, t)
		}
	}

	var openParts []Status

	for _, p := range parts {
		if p.Last.After(st.Last) {
			st.Last = p.Last
		}

		if p.Last.After(moved) {
			moved = p.Last
		}

		// A part that is ready is done but for its close, which the same sweep makes.
		switch {
		case p.State == Done, p.Ready:
			st.PartsDone++
		case p.State == Dropped:
		default:
			openParts = append(openParts, p)
		}
	}

	if w.Closed != nil || !w.State.Open() {
		st.State = w.State
		st.Now = closedNow(w)

		return st
	}

	switch {
	case w.Wait != nil && !w.Wait.came(now):
		st.State, st.WaitsOn, st.WaitsWhat = Waiting, w.Wait.On, w.Wait.What
		st.Now = waitNow(*w.Wait)
		st.Held = st.StepsDone > 0 && len(waitingOwner)+len(open)+len(waitingOther)+len(openParts)+len(parked) == 0
	case len(waitingOwner) > 0:
		t := waitingOwner[0]
		st.State, st.WaitsOn, st.WaitsWhat, st.Asked = Waiting, OnOwner, t.Role, t.Note
		st.Now = "waiting on you: " + firstLine(txt.Or(t.Note, t.Headline()))
	case len(open) > 0:
		st.State = Going
		st.Now = goingNow(open)
	case len(waitingOther) > 0:
		t := waitingOther[0]
		st.State, st.WaitsOn, st.WaitsWhat = Waiting, t.On, t.Role
		st.Now = fmt.Sprintf("%s waits on %s: %s", t.Role, t.On, firstLine(txt.Or(t.Note, t.Headline())))
	case len(openParts) > 0:
		st.State, st.Now = partsNow(openParts)
		st.ParkedOnly = true
		for _, p := range openParts {
			if !p.ParkedOnly {
				st.ParkedOnly = false
				break
			}
		}
		if st.State == Waiting {
			st.WaitsOn, st.WaitsWhat, st.Asked = openParts[0].WaitsOn, openParts[0].WaitsWhat, openParts[0].Asked
		}
	case len(parked) > 0:
		st.State, st.WaitsOn, st.ParkedOnly = Waiting, "later", true
		st.WaitsWhat = parked[0].Later
		st.Now = "parked for later: " + parked[0].Headline()
	case st.StepsDone+st.PartsDone == 0:
		st.State, st.Idle = Going, true
		st.Now = "no step yet: the work waits for its first step"
	case st.StepsDone == 0:
		// Its parts are done; the work itself closes on a step of its own, the one that hands the result to the owner.
		st.State, st.Idle = Going, true
		st.Now = "every part is done: its own last step is to come (release, install, send), or close it"
	default:
		st.State, st.Ready = Going, true
		st.Now = "every step and part is done"
	}

	if w.Now != "" && !w.NowAt.Before(moved) && !st.Ready {
		st.Now = w.Now
	}

	return st
}

func closedNow(w Work) string {
	if w.Closed == nil {
		return string(w.State)
	}

	if w.Closed.Note != "" {
		return string(w.Closed.State) + ": " + firstLine(w.Closed.Note)
	}

	return string(w.Closed.State)
}

func waitNow(wt Wait) string {
	switch wt.On {
	case OnOutside:
		s := "waiting on an answer from outside"
		if wt.What != "" {
			s = "waiting on " + wt.What
		}

		if !wt.Until.IsZero() {
			s += ", follow up " + wt.Until.Format("2006-01-02")
		}

		return s
	case OnDate:
		return "waiting until " + wt.Until.Format("2006-01-02 15:04")
	case OnWork:
		return "waiting on work " + wt.What
	}

	if wt.What != "" {
		return "waiting on you: " + wt.What
	}

	return "waiting on you"
}

func goingNow(open []task.Task) string {
	var b []string

	for i, t := range open {
		if i == 3 {
			b = append(b, fmt.Sprintf("and %d more", len(open)-3))

			break
		}

		switch {
		case ReviewPending(t):
			b = append(b, fmt.Sprintf("review of %s's step to come", t.Role))
		case t.Review != nil:
			b = append(b, fmt.Sprintf("%s reviews (round %d)", t.Role, t.Review.Round))
		default:
			b = append(b, t.Role+": "+t.Headline())
		}
	}

	return strings.Join(b, "; ")
}

func partsNow(open []Status) (State, string) {
	for _, p := range open {
		if p.State != Waiting {
			return Going, fmt.Sprintf("%d part(s) going: %s", len(open), p.Now)
		}
	}

	return Waiting, "parts wait: " + open[0].Now
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")

	if r := []rune(s); len(r) > 160 {
		return string(r[:159]) + "…"
	}

	return s
}

// came reports whether a wait on a date has come: the date is past, and the work waits no more.
func (wt Wait) came(now time.Time) bool {
	return wt.On == OnDate && !wt.Until.IsZero() && !now.Before(wt.Until)
}
