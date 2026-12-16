package tasking

import (
	"fmt"
	"slices"

	"github.com/iamnikolie/zmina/internal/cli/ops/assign"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

// pickedSeat is what task new prints beside the role: the rule that picked it, or where the hand pick left the routes'.
func pickedSeat(p assign.RolePick) string {
	switch {
	case !p.Routed && p.Instance != "":
		return p.Instance
	case !p.Routed || !p.Decision.Matched():
		return ""
	case p.Outside:
		return p.OutsideText()
	case p.ByRoute:
		return fmt.Sprintf("rule %d: %s", p.Decision.Rule, p.Decision.Why)
	case p.Decision.Agrees(p.Role):
		return fmt.Sprintf("rule %d, as the routes say", p.Decision.Rule)
	}

	out := fmt.Sprintf("route said %s, rule %d", p.Decision.To, p.Decision.Rule)
	if p.Because != "" {
		out += "; override: " + p.Because
	}

	return out
}

// routeLine is what a task keeps of the routes' answer, in a line: the rule and why, and where the hand pick left it.
func routeLine(r *task.Route) string {
	out := fmt.Sprintf("rule %d", r.Rule)
	if r.Name != "" {
		out += " " + r.Name
	}

	if r.Why != "" {
		out += ": " + r.Why
	}

	switch {
	case r.Said != "" && r.Override != "":
		return fmt.Sprintf("the routes said %s (%s); override: %s", r.Said, out, r.Override)
	case r.Said != "":
		return fmt.Sprintf("the routes said %s (%s); picked by hand, no reason given", r.Said, out)
	}

	return out
}

// reopenSeat is the seat a task that is reopened goes to, to go on in the task's own conversation: its own, while that is an
// instance of a role with instances: that is gone, or down holding no other task, or up on that conversation still (it closed
// this task last and holds no other). Else an instance that is down, or a new one, starts on it and resumes the conversation
// (route.InstanceToResume: never an idle one, whose conversation is another's); full: every one is busy, it queues at the least
// loaded.
func (a *area) reopenSeat(s *shift.Shift, t task.Task) (role string, full bool) {
	r, err := s.Role(t.Role)
	if err != nil || r.Instances == 0 {
		return t.Role, false
	}

	env := route.Env{Seats: assign.RouteSeats(s, s.Now()), Dispatcher: s.Crew.Dispatcher, MaxCopy: crew.MaxInstance}

	i := slices.IndexFunc(env.Seats, func(seat route.Seat) bool { return seat.Name == t.Role })
	if i < 0 {
		return t.Role, false
	}

	seat := env.Seats[i]
	other := slices.ContainsFunc(seat.Tasks, func(id string) bool { return id != t.ID })

	if !other && (seat.State == route.StateDown || seat.Done == t.ID) {
		return t.Role, false
	}

	to, _, _, full := route.InstanceToResume(route.Base(t.Role), env)

	return to, full
}
