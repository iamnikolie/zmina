package cmd

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
)

// pickRole decides the role of a new task from its arguments: --route leaves the role out and the routes pick it;
// otherwise the first argument is the role, and when the crew file has routes they are asked all the same, so the
// event log shows where the table and the hand disagree. Without routes nothing is asked.
func (a *app) pickRole(s *shift.Shift, ask cli.RouteAsk, useRoute bool, because string, args []string) (cli.RolePick, error) {
	p := cli.RolePick{ByRoute: useRoute, Because: strings.TrimSpace(because)}

	if useRoute {
		p.Asked = strings.Join(args, " ")
	} else {
		p.Role, p.Asked = args[0], strings.Join(args[1:], " ")
	}

	p.Routed = len(s.Crew.RouteTable().Rules) > 0

	switch {
	case useRoute && p.Because != "":
		return p, errors.New("--because says why a role was picked by hand; with --route the routes pick it")
	case useRoute && !p.Routed:
		return p, errors.New("the crew file has no routes: name the role, zmina task new <role> <asked...>")
	case !p.Routed:
		return p, a.pickInstance(s, &p)
	}

	d, err := a.decideRoute(s, ask)
	if err != nil {
		return p, err
	}

	p.Decision = d

	// A role with instances: named by hand takes the instance the routes picked of it, else a free one.
	if !useRoute {
		if err := a.pickInstance(s, &p); err != nil {
			return p, err
		}
	}

	if !useRoute && ask.Kind == "" {
		p.Outside, p.Own = outsidePool(s.Crew.RouteTable(), d, p.Role)
	}

	if useRoute {
		switch {
		case !d.Matched():
			return p, fmt.Errorf("%s (name the role: zmina task new <role> <asked...>)", d.Headline())
		case d.Action == route.ActionTell:
			// A seat of this crew on another node is written to by name, and zmina carries it there; another crew's work goes
			// to that crew.
			if d.AwaySeat != "" {
				return p, &cli.RouteTellError{Decision: d, Msg: fmt.Sprintf("the routes say %s: %s runs on another node (%s), not on this one: "+
					"a role here files it with zmina task new %s %s, and zmina carries it there", d.Headline(), d.AwaySeat,
					d.To, cli.ShellWord(d.AwaySeat), txt.QuoteArg(p.Asked))}
			}

			return p, &cli.RouteTellError{Decision: d, Msg: fmt.Sprintf("the routes say %s: that is another crew's work, not a seat of this one: "+
				"zmina send %s %s", d.Headline(), cli.ShellWord(d.To), txt.QuoteArg(p.Asked))}
		}

		p.Role, p.Full = d.To, d.Full

		return p, nil
	}

	if s.Crew.RouteOverrideRequired() && d.Matched() && !d.Agrees(p.Role) && !p.Outside && p.Because == "" {
		return p, fmt.Errorf("the routes say %s (rule %d %s: %s); %s instead needs --because \"<why>\" (route_override: required)",
			d.To, d.Rule, d.Name, d.Why, p.Role)
	}

	return p, nil
}

// pickInstance resolves a role with instances: picked by hand: its name goes to a free instance (route.Instance: idle, down, a new
// one up to the key, else the least loaded, p.full), and an instance named that holds a task, or closed one and goes down for a
// fresh one, is refused: a second task would land in a conversation that is not fresh. A role without the key is left as it is.
func (a *app) pickInstance(s *shift.Shift, p *cli.RolePick) error {
	r, err := s.Role(p.Role)
	if err != nil || r.Instances == 0 || p.Role == s.Crew.Dispatcher {
		return nil
	}

	env := route.Env{Seats: a.routeSeats(s, s.Now()), Dispatcher: s.Crew.Dispatcher, MaxCopy: crew.MaxInstance}

	if strings.Contains(p.Role, "#") {
		for _, seat := range env.Seats {
			if seat.Name != p.Role {
				continue
			}

			if len(seat.Tasks) > 0 || seat.Done != "" {
				why := seat.Note
				if why == "" {
					why = "busy"
				}

				return fmt.Errorf("%s is %s; a role with instances takes one task per instance: name %s, and a free instance takes it",
					p.Role, why, route.Base(p.Role))
			}
		}

		return nil
	}

	// The routes named one of its instances: the same pick, and the hand agrees with them.
	if d := p.Decision; p.Routed && d.Matched() && d.Action != route.ActionTell && route.Base(d.To) == p.Role {
		p.Role, p.Full = d.To, d.Full

		return nil
	}

	to, _, why, full := route.Instance(p.Role, env)
	p.Role, p.Full, p.Instance = to, full, why

	return nil
}

// outsidePool reports whether the pool's answer d has no word on role: the pool is what answered and role is not one
// of its seats (a copy is its role). own is how the table names the seat elsewhere: the project, kind or review rule
// it stands in, so the reader sees which flag would have asked that rule.
func outsidePool(t route.Table, d route.Decision, role string) (outside bool, own string) {
	if !d.Matched() || d.Rule != route.Pool.Number() || d.Agrees(role) {
		return false, ""
	}

	base := route.Base(role)

	for _, r := range t.Rules {
		switch r.Kind {
		case route.Pool:
			for _, seat := range r.Seats {
				if seat == base {
					return false, ""
				}
			}
		case route.Project, route.WorkKind:
			for name, seat := range r.Owners {
				if seat == base && (own == "" || name < ownName(own)) {
					own = fmt.Sprintf("rule %d %s %s", r.Kind.Number(), r.Kind.Label(), name)
				}
			}
		case route.Review:
			if r.First == base && own == "" {
				own = fmt.Sprintf("rule %d %s", r.Kind.Number(), r.Kind.Label())
			}
		}
	}

	return true, own
}

// ownName is the name a rule line of outsidePool ends on.
func ownName(own string) string { return own[strings.LastIndex(own, " ")+1:] }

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
func (a *app) reopenSeat(s *shift.Shift, t task.Task) (role string, full bool) {
	r, err := s.Role(t.Role)
	if err != nil || r.Instances == 0 {
		return t.Role, false
	}

	env := route.Env{Seats: a.routeSeats(s, s.Now()), Dispatcher: s.Crew.Dispatcher, MaxCopy: crew.MaxInstance}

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
