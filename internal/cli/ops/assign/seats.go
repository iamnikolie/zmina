package assign

import (
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/shift"
)

// RouteSeats is every seat of the crew and every live copy, as the routes see them.
func RouteSeats(s *shift.Shift, now time.Time) []route.Seat {
	views := s.Views()
	seats := make([]route.Seat, 0, len(views))
	spent := s.Spent()

	for _, v := range views {
		budget, family, instances := 0, "", 0
		if r, err := s.Role(v.Role); err == nil {
			budget = r.ContextBudget()
			// The model family is the crew file's word on the seat: its runtime and the model it names, never its name.
			family = route.Family(r.Runtime, crew.PinnedModel(r))
			instances = r.Instances
		}

		seat := SeatFromView(v, budget, now)
		seat.Family, seat.Instances, seat.Lead = family, instances, v.Lead

		// A continuation may name a task from before its seat became a pass.
		if why := s.Crew.TakesNoTask(v.Role); why != "" {
			seat.State, seat.Note = route.StateUnavailable, why
		}

		// An instance that closed its task goes down for a fresh one: its conversation is no place for the next, idle or still in
		// the turn that closed it.
		if id := spent[v.Role]; id != "" && (seat.State == route.StateIdle || seat.State == route.StateBusy) {
			seat.State, seat.Note, seat.Done = route.StateBusy, "done with "+id+": goes down for a fresh instance", id
			if slices.Contains(seat.Tasks, id) {
				seat.Note = "idle in another conversation: goes down to start " + id + " in its own"
			}
		}

		// A seat the crew file places on another node is that node's: work for it is asked of that node (task new --route
		// carries it there), never made here.
		if r, err := s.Role(v.Role); err == nil && v.Away {
			seat.Away = s.Crew.RoleTell(r)
			seat.State, seat.Note = route.StateUnavailable, "placed on "+v.Place
		}

		seats = append(seats, seat)
	}

	return append(seats, heldInstances(s, seats)...)
}

// heldInstances are the instances of roles with instances: that hold an active task and are no seat yet: never started on it (a
// task a role gave, or reconcile: assign off) or gone without their state. Each is busy, so that no second task is given to it and
// its number is not given to a new one. None for a crew without the key.
func heldInstances(s *shift.Shift, seats []route.Seat) []route.Seat {
	if s.Tasks == nil || !slices.ContainsFunc(s.Crew.Names(), func(n string) bool { return s.Crew.Roles[n].Instances > 0 }) {
		return nil
	}

	known := map[string]bool{}
	for _, seat := range seats {
		known[seat.Name] = true
	}

	held := map[string][]string{}

	var names []string

	for _, t := range s.Tasks.Active() {
		r, err := s.Role(t.Role)
		if err != nil || r.Instances == 0 || known[t.Role] || !strings.Contains(t.Role, "#") {
			continue
		}

		if held[t.Role] == nil {
			names = append(names, t.Role)
		}

		held[t.Role] = append(held[t.Role], t.ID)
	}

	sort.Strings(names)

	out := make([]route.Seat, 0, len(names))

	for _, name := range names {
		r, _ := s.Role(name)

		runtime := r.Runtime
		if runtime == "" {
			runtime = "claude"
		}

		out = append(out, route.Seat{Name: name, Runtime: runtime, Family: route.Family(r.Runtime, crew.PinnedModel(r)), State: route.StateBusy,
			Note: "busy: holds " + strings.Join(held[name], ", ") + " while down", Tasks: held[name], Instances: r.Instances, Lead: r.Lead})
	}

	return out
}

// SeatFromView is how a seat stands for the routes: idle (up, between turns, holding no task), busy (up and working
// or waiting on a dialog, or holding an active task), down (no session, holding nothing), or unavailable (asleep,
// broken, outside zmina, its directory gone, not readable).
func SeatFromView(v shift.View, budget int, now time.Time) route.Seat {
	s := route.Seat{Name: v.Role, Runtime: v.Runtime, State: route.StateIdle, Tasks: v.Tasks, Context: v.Context, ContextBudget: budget}
	if s.Runtime == "" {
		s.Runtime = "claude"
	}

	busyOn := func() string {
		switch len(v.Tasks) {
		case 0:
			return "busy"
		case 1:
			return "busy on " + v.Tasks[0]
		}

		return "busy on " + strings.Join(v.Tasks, ", ")
	}

	switch {
	case !v.Asleep.IsZero():
		s.State, s.Note = route.StateUnavailable, "asleep until "+cli.ReaderClock(v.Asleep, now)
	case v.Broken:
		s.State, s.Note = route.StateUnavailable, "broken: it dies on boot (zmina ls)"
	case v.State == shift.PresenceOutside:
		s.State, s.Note = route.StateUnavailable, "running outside zmina"
	case v.State == shift.PresenceUnknown:
		s.State, s.Note = route.StateUnavailable, "not readable: "+v.Problem
	case v.State == shift.PresenceUp:
		switch {
		case len(v.Tasks) > 0 || v.Status == "busy" || v.Status == "shell" || v.Status == "working":
			s.State, s.Note = route.StateBusy, busyOn()
		case v.Prompt:
			noun := "a dialog"
			switch v.WaitingFor {
			case shift.WaitQuestion:
				noun = "a question"
			case shift.WaitPermission:
				noun = "a permission prompt"
			}

			s.State, s.Note = route.StateBusy, "busy: "+noun+" waits on its screen"
		}
	case len(v.Tasks) > 0:
		// Down, but it holds work: a second task would queue behind it.
		s.State, s.Note = route.StateBusy, "busy: holds "+strings.Join(v.Tasks, ", ")+" while down"
	case v.Problem != "":
		s.State, s.Note = route.StateUnavailable, v.Problem
	default:
		s.State = route.StateDown
	}

	return s
}
