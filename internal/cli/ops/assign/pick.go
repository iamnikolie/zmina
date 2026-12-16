package assign

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/limits"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/worktree"
	"github.com/spf13/cobra"
)

// RouteAsk is what the work is, as the flags of zmina route and zmina task new say it.
type RouteAsk struct {
	Repo, Project, Kind, After, Of, Branch string
	Rereview                               bool
}

// Flags adds the flags that say what the work is and are not the task's own (--repo and --project are).
func (r *RouteAsk) Flags(c *cobra.Command) {
	c.Flags().StringVar(&r.Kind, "kind", "", "the kind of work: design, film, code, review ... (a name the routes' kind: rule knows)")
	c.Flags().StringVar(&r.After, "after", "", "the work goes on from this task: the seat that did it, a fresh copy when its context is full")
	c.Flags().StringVar(&r.Of, "of", "", "with --kind review: the task under review; its seat never reviews it")
	c.Flags().BoolVar(&r.Rereview, "rereview", false, "with --kind review: a review after the first one")
	c.Flags().StringVar(&r.Branch, "branch", "", "with --kind review: a review of a whole branch (an integration branch) at its head "+
		"when filed, instead of one task (--of)")
}

// CheckBranch is the error that says --branch does not fit the rest of the ask: it is a review of a branch, of no task.
func (r RouteAsk) CheckBranch() error {
	switch {
	case r.Branch == "":
		return nil
	case strings.TrimSpace(r.Kind) != route.ReviewKind:
		return errors.New("--branch is for --kind review: a review of a whole branch")
	case r.Of != "":
		return errors.New("--branch and --of: a review is of a branch or of one task, not both")
	case r.Rereview:
		return errors.New("--rereview is for a review of a task: zmina counts a branch's rounds itself")
	}

	return worktree.CheckBranch(r.Branch)
}

// RolePick is the role a new task goes to and how that was decided: by the routes (--route), or by hand, with what
// the routes said beside it when the crew file has routes.
type RolePick struct {
	Role, Asked string
	// Routed is true when the crew file has routes. Decision records their answer.
	Routed   bool
	Decision route.Decision
	// ByRoute is true when the routes picked the role (--route); because is why a role picked by hand is not theirs.
	ByRoute bool
	Because string
	// Outside is true when the hand picked a seat outside the pool, said no kind of work, and only the pool
	// answered: the pool shares the work among its own seats and has no word on a specialist. Own is the rule that
	// names the seat (a project's, a kind's, the first review's), empty when none does.
	Outside bool
	Own     string
	// Full says every instance of a role with instances: is busy: the task queues at the least loaded one (role), and the
	// dispatcher is told.
	Full bool
	// Instance is why a role with instances: named by hand went to the instance it did, empty when none was picked.
	Instance string
}

// OutsideText says why a hand pick outside the pool is not held against the pool's answer.
func (p RolePick) OutsideText() string {
	if p.Own != "" {
		return fmt.Sprintf("%s is %s's seat; the kind of work was not said, so the pool has no word on it", p.Role, p.Own)
	}

	return p.Role + " is outside the pool and no rule names it; the pool has no word on it"
}

// Record is what the task keeps of the routes' answer: nothing when the crew has no routes, no rule matched, or the
// hand picked a seat the pool has no word on.
func (p RolePick) Record() *task.Route {
	if !p.Routed || !p.Decision.Matched() || p.Outside {
		return nil
	}

	r := &task.Route{Rule: p.Decision.Rule, Name: p.Decision.Name, Why: p.Decision.Why}
	if !p.Decision.Agrees(p.Role) {
		r.Said, r.Override = p.Decision.To, p.Because
	}

	return r
}

// Log records the route event of a task made while the crew has routes: where it went, what the routes said, and
// why it differs when it does. Every task made so gets one, picked by the routes or by hand.
func (p RolePick) Log(s *shift.Shift, t task.Task) {
	if !p.Routed {
		return
	}

	e := events.Event{Role: t.Role, Event: "route", Task: t.ID, Picked: t.Role, Because: p.Because}

	switch {
	case !p.Decision.Matched():
		e.Detail = "no rule matched; picked " + t.Role
	case p.Outside:
		e.Detail = "picked by hand: " + p.OutsideText()
	case p.Decision.Agrees(t.Role):
		rule := p.Decision.Rule
		e.Rule, e.RouteSaid = &rule, p.Decision.To
		e.Detail = fmt.Sprintf("rule %d %s: %s, as the routes say", p.Decision.Rule, p.Decision.Name, t.Role)
	default:
		rule := p.Decision.Rule
		e.Rule, e.RouteSaid = &rule, p.Decision.To
		e.Detail = fmt.Sprintf("route said %s (rule %d %s); picked %s", p.Decision.To, p.Decision.Rule, p.Decision.Name, t.Role)
	}

	if p.Because != "" && e.RouteSaid != t.Role {
		e.Detail += "; because: " + p.Because
	}

	s.LogEvent(e)
}

// RouteTellError is the refusal of --route when the routes answer tell: the work is another crew's, or a seat that runs on another
// node. It keeps the answer, so a caller that is no hand (the review loop) can word it by what it was.
type RouteTellError struct {
	Decision route.Decision
	Msg      string
}

func (e *RouteTellError) Error() string { return e.Msg }

// DecideRoute answers for the work, reading the seats' state and the plans' limits and changing nothing.
func DecideRoute(errw io.Writer, s *shift.Shift, ask RouteAsk) (route.Decision, error) {
	in, err := routeInput(s, ask)
	if err != nil {
		return route.Decision{}, err
	}

	table := s.Crew.RouteTable()
	if len(table.Rules) == 0 {
		// Nothing to ask the seats or the plans.
		return route.Decide(table, in, route.Env{}), nil
	}

	now := s.Now()

	rep, err := limits.Collect(s.Crew.Layout().Limits(), s.Crew.CodexHomes(), s.Crew.LimitsPolicy(), now)
	if err != nil {
		fmt.Fprintln(errw, "zmina: warning:", err)
	}

	if err := rep.AddAntigravity(s.Crew.Layout().Limits(), s.Crew.AgyBin(), false, now); err != nil {
		fmt.Fprintln(errw, "zmina: warning:", err)
	}

	return route.Decide(table, in, route.Env{
		Seats:      RouteSeats(s, now),
		Limits:     rep,
		Dispatcher: s.Crew.Dispatcher,
		MaxCopy:    crew.MaxInstance,
		By:         s.By,
	}), nil
}

// routeInput checks the flags and turns them into the work the routes look at: the repo as an absolute path, the
// tasks --after and --of as the seats that held them.
func routeInput(s *shift.Shift, ask RouteAsk) (route.Input, error) {
	in := route.Input{Project: strings.TrimSpace(ask.Project), Kind: strings.TrimSpace(ask.Kind), Rereview: ask.Rereview}

	switch {
	case ask.Rereview && in.Kind != route.ReviewKind:
		return in, errors.New("--rereview is for --kind review: a review after the first one")
	case ask.Of != "" && in.Kind != route.ReviewKind:
		return in, errors.New("--of is for --kind review: the task under review")
	case in.Kind == route.ReviewKind && ask.Of == "" && ask.Branch == "":
		return in, errors.New("--kind review needs --of T-n (the seat that did that task may not review it) or --branch <name> " +
			"(a review of a whole branch)")
	}

	if err := ask.CheckBranch(); err != nil {
		return in, err
	}

	if ask.Repo != "" {
		in.Repo = crew.RouteRepo(s.Crew, ask.Repo)
	}

	for _, ref := range []struct {
		flag, id string
		into     **route.Task
	}{{"--after", ask.After, &in.After}, {"--of", ask.Of, &in.Of}} {
		if ref.id == "" {
			continue
		}

		t, err := cli.TaskStore(s.Crew).Get(ref.id)
		if err != nil {
			return in, fmt.Errorf("%s: %w", ref.flag, err)
		}

		*ref.into = &route.Task{ID: t.ID, Seat: t.Role}
	}

	return in, nil
}

// PickRole decides the role of a new task from its arguments: --route leaves the role out and the routes pick it;
// otherwise the first argument is the role, and when the crew file has routes they are asked all the same, so the
// event log shows where the table and the hand disagree. Without routes nothing is asked.
func PickRole(errw io.Writer, s *shift.Shift, ask RouteAsk, useRoute bool, because string, args []string) (RolePick, error) {
	p := RolePick{ByRoute: useRoute, Because: strings.TrimSpace(because)}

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
		return p, pickInstance(s, &p)
	}

	d, err := DecideRoute(errw, s, ask)
	if err != nil {
		return p, err
	}

	p.Decision = d

	// A role with instances: named by hand takes the instance the routes picked of it, else a free one.
	if !useRoute {
		if err := pickInstance(s, &p); err != nil {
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
				return p, &RouteTellError{Decision: d, Msg: fmt.Sprintf("the routes say %s: %s runs on another node (%s), not on this one: "+
					"a role here files it with zmina task new %s %s, and zmina carries it there", d.Headline(), d.AwaySeat,
					d.To, cli.ShellWord(d.AwaySeat), txt.QuoteArg(p.Asked))}
			}

			return p, &RouteTellError{Decision: d, Msg: fmt.Sprintf("the routes say %s: that is another crew's work, not a seat of this one: "+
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
func pickInstance(s *shift.Shift, p *RolePick) error {
	r, err := s.Role(p.Role)
	if err != nil || r.Instances == 0 || p.Role == s.Crew.Dispatcher {
		return nil
	}

	env := route.Env{Seats: RouteSeats(s, s.Now()), Dispatcher: s.Crew.Dispatcher, MaxCopy: crew.MaxInstance}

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
