package cli

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/coord"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/limits"
	"github.com/iamnikolie/zmina/internal/orgops"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/worktree"
	"github.com/spf13/cobra"
)

// Where a task or a line goes: the ask a route reads, the role it picks, the refusal it tells.

// RouteAsk is what the work is, as the flags of zmina route and zmina task new say it.
type RouteAsk struct {
	Repo, Project, Kind, After, Of, Branch string
	Rereview                               bool
}

// Flags adds the Flags that say what the work is and are not the task's own (--repo and --project are).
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

// PlainWord is a word a shell takes as it is, with no quotes.
var PlainWord = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./~-]+$`)

// ShellWord is a word as a shell takes it whole: quoted unless it is plain (dev#2 and ~ are not in zsh).
func ShellWord(w string) string {
	if PlainWord.MatchString(w) && !strings.HasPrefix(w, "~") && !strings.Contains(w, "#") {
		return w
	}

	return txt.QuoteArg(w)
}

// RolePick is the role a new task goes to and how that was decided: by the routes (--route), or by hand, with what
// the routes said beside it when the crew file has routes.
type RolePick struct {
	Role, Asked string
	// Routed is true when the crew file has routes; d is then what they said.
	Routed   bool
	Decision route.Decision
	// ByRoute is true when the routes picked the role (--route); because is why a role picked by hand is not theirs.
	ByRoute bool
	Because string
	// Outside is true when the hand picked a seat Outside the pool, said no kind of work, and only the pool
	// answered: the pool shares the work among its own seats and has no word on a specialist. own is the rule that
	// names the seat (a project's, a kind's, the first review's), empty when none does.
	Outside bool
	Own     string
	// Full says every instance of a role with instances: is busy: the task queues at the least loaded one (role), and the
	// dispatcher is told.
	Full bool
	// Instance is why a role with instances: named by hand went to the Instance it did, empty when none was picked.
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

// Said is what task new prints beside the role: the rule that picked it, or where the hand pick left the routes'.
func (p RolePick) Said() string {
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

// DispatcherWord is the word zmina send takes for this crew's dispatcher, whatever its key.
const DispatcherWord = "dispatcher"

// DecideRoute answers for the work, reading the seats' state and the plans' limits and changing nothing.
func (a *App) DecideRoute(s *shift.Shift, ask RouteAsk) (route.Decision, error) {
	in, err := a.RouteInput(s, ask)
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
		fmt.Fprintln(a.Err, "zmina: warning:", err)
	}

	if err := rep.AddAntigravity(s.Crew.Layout().Limits(), s.Crew.AgyBin(), false, now); err != nil {
		fmt.Fprintln(a.Err, "zmina: warning:", err)
	}

	return route.Decide(table, in, route.Env{
		Seats:      a.RouteSeats(s, now),
		Limits:     rep,
		Dispatcher: s.Crew.Dispatcher,
		MaxCopy:    crew.MaxInstance,
		By:         s.By,
	}), nil
}

// RouteInput checks the flags and turns them into the work the routes look at: the repo as an absolute path, the
// tasks --after and --of as the seats that held them.
func (a *App) RouteInput(s *shift.Shift, ask RouteAsk) (route.Input, error) {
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

		t, err := TaskStore(s.Crew).Get(ref.id)
		if err != nil {
			return in, fmt.Errorf("%s: %w", ref.flag, err)
		}

		*ref.into = &route.Task{ID: t.ID, Seat: t.Role}
	}

	return in, nil
}

// RouteSeats is every seat of the crew and every live copy, as the routes see them.
func (a *App) RouteSeats(s *shift.Shift, now time.Time) []route.Seat {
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

	return append(seats, a.HeldInstances(s, seats)...)
}

// HeldInstances are the instances of roles with instances: that hold an active task and are no seat yet: never started on it (a
// task a role gave, or reconcile: assign off) or gone without their state. Each is busy, so that no second task is given to it and
// its number is not given to a new one. None for a crew without the key.
func (a *App) HeldInstances(s *shift.Shift, seats []route.Seat) []route.Seat {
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
		s.State, s.Note = route.StateUnavailable, "asleep until "+ReaderClock(v.Asleep, now)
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

// PickRole decides the role of a new task from its arguments: --route leaves the role out and the routes pick it;
// otherwise the first argument is the role, and when the crew file has routes they are asked all the same, so the
// event log shows where the table and the hand disagree. Without routes nothing is asked.
func (a *App) PickRole(s *shift.Shift, ask RouteAsk, useRoute bool, because string, args []string) (RolePick, error) {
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
		return p, a.PickInstance(s, &p)
	}

	d, err := a.DecideRoute(s, ask)
	if err != nil {
		return p, err
	}

	p.Decision = d

	// A role with instances: named by hand takes the instance the routes picked of it, else a free one.
	if !useRoute {
		if err := a.PickInstance(s, &p); err != nil {
			return p, err
		}
	}

	if !useRoute && ask.Kind == "" {
		p.Outside, p.Own = OutsidePool(s.Crew.RouteTable(), d, p.Role)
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
					d.To, ShellWord(d.AwaySeat), txt.QuoteArg(p.Asked))}
			}

			return p, &RouteTellError{Decision: d, Msg: fmt.Sprintf("the routes say %s: that is another crew's work, not a seat of this one: "+
				"zmina send %s %s", d.Headline(), ShellWord(d.To), txt.QuoteArg(p.Asked))}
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

// PickInstance resolves a role with instances: picked by hand: its name goes to a free instance (route.Instance: idle, down, a new
// one up to the key, else the least loaded, p.full), and an instance named that holds a task, or closed one and goes down for a
// fresh one, is refused: a second task would land in a conversation that is not fresh. A role without the key is left as it is.
func (a *App) PickInstance(s *shift.Shift, p *RolePick) error {
	r, err := s.Role(p.Role)
	if err != nil || r.Instances == 0 || p.Role == s.Crew.Dispatcher {
		return nil
	}

	env := route.Env{Seats: a.RouteSeats(s, s.Now()), Dispatcher: s.Crew.Dispatcher, MaxCopy: crew.MaxInstance}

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

// OutsidePool reports whether the pool's answer d has no word on role: the pool is what answered and role is not one
// of its seats (a copy is its role). own is how the table names the seat elsewhere: the project, kind or review rule
// it stands in, so the reader sees which flag would have asked that rule.
func OutsidePool(t route.Table, d route.Decision, role string) (outside bool, own string) {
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
				if seat == base && (own == "" || name < OwnName(own)) {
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

// OwnName is the name a rule line of outsidePool ends on.
func OwnName(own string) string { return own[strings.LastIndex(own, " ")+1:] }

// OpenTask records a task for the role picked, as task new does: the role must exist and tmux must answer about it, the
// task is made and, when the crew has routes, the route event is logged. n names the rest of the task; its role, asked
// text, author and route are the pick's. The task exists on the ledger even when the error says something went wrong after
// it was made (a worktree that could not be made: its id is in the error and the task, dropped, is on the ledger).
func (a *App) OpenTask(s *shift.Shift, pick RolePick, n ledger.NewTask) (task.Task, tmux.Pane, error) {
	if _, err := s.Role(pick.Role); err != nil {
		return task.Task{}, tmux.Pane{}, err
	}

	// A task for a role the crew file places on another node is that node's ledger's: asked of it there (taskAcross), never here.
	if line := s.PlacedAway(pick.Role); line != "" {
		return task.Task{}, tmux.Pane{}, errors.New(line)
	}

	// Nor to one that is being moved: what is given to a role that is going down would be left behind.
	if line := s.MovingLine(pick.Role); line != "" {
		return task.Task{}, tmux.Pane{}, errors.New(line)
	}

	pane, err := s.Tmux.Probe(pick.Role)
	if err != nil {
		return task.Task{}, pane, err
	}

	n.Role, n.Asked, n.By, n.Route = pick.Role, pick.Asked, s.By, pick.Record()

	t, err := a.Ledger(s).New(n)
	if t.ID != "" {
		pick.Log(s, t)
		a.TellFull(s, pick, t)
	}

	return t, pane, err
}

// TellFull tells the dispatcher that a task for a role with instances: queues at its least loaded instance because every
// one of them is busy; the dispatcher that made the task reads it in the command's answer.
func (a *App) TellFull(s *shift.Shift, pick RolePick, t task.Task) {
	// A worker's task is filed by its lead or the owner, who read it in the command's answer.
	if !pick.Full || s.By == s.Crew.Dispatcher || s.Crew.LeadOf(t.Role) != "" {
		return
	}

	text := fmt.Sprintf("%s queues at %s: every instance of %s is busy (instances: %s)", t.ID, t.Role, route.Base(t.Role), InstancesOf(s, t.Role))
	if _, err := s.Note("zmina", text, false); err != nil {
		fmt.Fprintln(a.Err, "zmina: warning:", err)
	}
}

// InstancesOf is the instances: key of a seat's role, as a word.
func InstancesOf(s *shift.Shift, name string) string {
	if r, err := s.Role(name); err == nil {
		return strconv.Itoa(r.Instances)
	}

	return "?"
}

func (a *App) CoordHere() string { return txt.IfEmpty(NodeHere(), "here") + "/" + a.CrewKey() }

// CoordPlaces follows only places the caller explicitly includes. Ledger
// text never supplies a command, address, selection or file to read.
func (a *App) CoordPlaces(include []string, org string, local bool) ([]orgops.Place, error) {
	here := a.CoordHere()
	node, key, _ := strings.Cut(here, "/")
	places := map[string]orgops.Place{}
	if local {
		places[here] = orgops.Place{Node: node, Crew: key, File: a.CrewPath()}
	}
	if org != "" {
		o, err := OpenOrg(org)
		if err != nil {
			return nil, err
		}
		for _, p := range o.Places {
			name := p.Node + "/" + p.Crew
			if name != here {
				places[name] = p
			}
		}
	}
	for _, raw := range include {
		name, err := coord.Place(raw, node)
		if err != nil {
			return nil, err
		}
		if _, exists := places[name]; exists {
			continue
		}
		n, k, _ := strings.Cut(name, "/")
		p := orgops.Place{Node: n, Crew: k}
		if n == node {
			crewFile, err := LocalCrew(k)
			p.File, p.Err = crewFile.Path, err
		}
		places[name] = p
	}
	var out []orgops.Place
	for _, name := range slices.Sorted(maps.Keys(places)) {
		out = append(out, places[name])
	}
	return out, nil
}

// ReportLine records a keyed report from the calling role and says whether it was queued: identical repeats count instead of
// notifying again.
func (a *App) ReportLine(s *shift.Shift, key, text string) error {
	q, err := s.Report(s.By, key, text)
	if err != nil {
		return err
	}
	if q {
		// A new report goes to the dispatcher now when it can take one, else with the beat.
		s.Deliver()
	}
	fmt.Fprintf(a.Out, "report %s · queued: %t\n", key, q)
	return nil
}

// RouteLine is what a task keeps of the routes' answer, in a line: the rule and why, and where the hand pick left it.
func RouteLine(r *task.Route) string {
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

// ReopenSeat is the seat a task that is reopened goes to, to go on in the task's own conversation: its own, while that is an
// instance of a role with instances: that is gone, or down holding no other task, or up on that conversation still (it closed
// this task last and holds no other). Else an instance that is down, or a new one, starts on it and resumes the conversation
// (route.InstanceToResume: never an idle one, whose conversation is another's); full: every one is busy, it queues at the least
// loaded.
func (a *App) ReopenSeat(s *shift.Shift, t task.Task) (role string, full bool) {
	r, err := s.Role(t.Role)
	if err != nil || r.Instances == 0 {
		return t.Role, false
	}

	env := route.Env{Seats: a.RouteSeats(s, s.Now()), Dispatcher: s.Crew.Dispatcher, MaxCopy: crew.MaxInstance}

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
