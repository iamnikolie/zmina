package route

import (
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/iamnikolie/zmina/internal/limits"
)

// Env is how things stand: the seats, the plans' limits, and what a copy may be.
type Env struct {
	// Seats are every role of the crew and every live copy of one.
	Seats []Seat
	// Limits is what the plans are at, already judged for staleness (limits.Collect).
	Limits limits.Report
	// Dispatcher is the role that has no copies.
	Dispatcher string
	// MaxCopy is the highest copy number (dev#9); below 2 no copy is ever made.
	MaxCopy int
	// By is who asks for the work (a role, a copy of one, hand): a worker seat (Seat.Lead) is picked only for its lead.
	By string
}

// Hand and UI are the owner asking for work: his own hand (no role), his cockpit. They name him as the ledger does.
const (
	Hand = "hand"
	UI   = "ui"
)

func (e Env) seat(name string) (Seat, bool) {
	for _, s := range e.Seats {
		if s.Name == name {
			return s, true
		}
	}

	return Seat{}, false
}

// used is how full the plan a seat bills is (Seat.plan), in percent of its window (Claude's 7 days, Codex's week, the
// week of the agy pool its model draws on); known is false for a reading that is missing or stale. Nothing is guessed.
func (e Env) used(s Seat) (float64, bool) {
	week := func(w *limits.Window) (float64, bool) {
		if w == nil || w.Stale {
			return 0, false
		}

		return w.Used, true
	}

	switch s.plan() {
	case "claude":
		if c := e.Limits.Claude; c != nil {
			return week(c.SevenDay)
		}
	case "codex":
		if c := e.Limits.Codex; c != nil {
			return week(c.Week)
		}
	case string(limits.PlanAntigravityGemini):
		if a := e.Limits.AntigravityGemini; a != nil {
			return week(a.Week)
		}
	case string(limits.PlanAntigravity3P):
		if a := e.Limits.Antigravity3P; a != nil {
			return week(a.Week)
		}
	}

	return 0, false
}

// band is what the plan a seat bills takes at used percent: agy's pools have no routing policy, and are always open.
func (e Env) band(s Seat, used float64) limits.Band {
	switch s.plan() {
	case "claude":
		return e.Limits.Policy.Claude.Band(used)
	case "codex":
		return e.Limits.Policy.Codex.Band(used)
	}

	return limits.Open
}

// view is the plans' readings as the answer carries them; stale is true when either is unknown.
func (e Env) view() (LimitsView, bool) {
	var v LimitsView

	if u, ok := e.used(Seat{Runtime: "claude"}); ok {
		r := int(math.Round(u))
		v.Claude = &r
	}

	if u, ok := e.used(Seat{Runtime: "codex"}); ok {
		r := int(math.Round(u))
		v.Codex = &r
	}

	return v, v.Claude == nil || v.Codex == nil
}

// planText is a plan's share as the answer says it: claude 7d 41%, antigravity-gemini week 30%.
func planText(plan string, used float64) string {
	window := "week"
	if plan == "claude" {
		window = "7d"
	}

	return fmt.Sprintf("%s %s %d%%", plan, window, int(math.Round(used)))
}

// outcome is how one rule answered: a seat or a crew to tell, or why not.
type outcome struct {
	// why is why the rule did not answer, or why it picked what it did.
	why string
	// seen says the rule had an input of the work to look at: its reason counts when no rule answers.
	seen bool
	tell string
	// awaySeat is the seat a tell is for when it runs on another node: the work is its, and this node does not run it.
	awaySeat string
	seat     *Seat
	// fresh, when above 0, is the copy number a continuation takes instead of the seat itself.
	fresh int
	alts  []Alternative
}

func (o outcome) yields() bool { return o.tell != "" || o.seat != nil }

type engine struct {
	table Table
	in    Input
	env   Env
	// full is set by instance when every instance of the role is busy.
	full bool
	// resume has instance pass over an idle instance: its conversation is another's, and the work resumes its own.
	resume bool
	// same is the same_family of the rule being evaluated (Rule.SameFamily): false for every rule but a review rule that sets it.
	same bool
}

// Decide answers: the first rule of the table that matches and yields a seat wins, and the busy policy is applied to
// the seat it picked. With no rule left it says none, with why each rule that looked at something found no seat.
func Decide(t Table, in Input, env Env) Decision {
	d := Decision{Rule: -1, Action: ActionNone, Alternatives: []Alternative{}}
	d.Limits, d.Stale = env.view()

	if len(t.Rules) == 0 {
		d.Why = "no routes in the crew file"

		return d
	}

	e := &engine{table: t, in: in, env: env}

	var seen []string

	for _, r := range t.Rules {
		o := e.eval(r)

		if !o.yields() {
			d.Trace = addStep(d.Trace, Step{Rule: r.Kind.Number(), Name: r.Kind.Label(), Why: o.why}, r.Kind == OtherCrew)

			if o.seen {
				seen = append(seen, o.why)
			}

			continue
		}

		to, act, why, alts := e.settle(o)

		d.To, d.Action, d.Rule, d.Name, d.Why = to, act, r.Kind.Number(), r.Kind.Label(), why
		d.Full = e.full
		d.AwaySeat = o.awaySeat
		d.Alternatives = append(d.Alternatives, alts...)
		d.Trace = append(d.Trace, Step{Rule: d.Rule, Name: d.Name, Matched: true, Why: to + " (" + why + ")"})

		return d
	}

	if len(seen) == 0 {
		seen = []string{"nothing to route by: give --repo, --project, --kind, --after or --of"}
	}

	d.Why = strings.Join(seen, "; ") + ": pick by hand"

	return d
}

// addStep adds a rule that did not answer to the trace; with merge, a row that follows one of the same rule that did
// not answer either joins it (two other_crew rows read as one: repo not under a, b).
func addStep(trace []Step, s Step, merge bool) []Step {
	if n := len(trace); merge && n > 0 && trace[n-1].Rule == s.Rule && !trace[n-1].Matched {
		prev := &trace[n-1]

		switch {
		case prev.Why == s.Why:
		case strings.HasPrefix(prev.Why, notUnder) && strings.HasPrefix(s.Why, notUnder):
			prev.Why += ", " + strings.TrimPrefix(s.Why, notUnder)
		default:
			prev.Why += "; " + s.Why
		}

		return trace
	}

	return append(trace, s)
}

const notUnder = "repo not under "

// settle applies the busy policy to what a rule picked: the seat to give the task, how, and why.
func (e *engine) settle(o outcome) (to string, act Action, why string, alts []Alternative) {
	alts = o.alts

	if o.tell != "" {
		return o.tell, ActionTell, o.why, alts
	}

	s := *o.seat

	// A role with instances: any free instance takes the work, whichever of them the rule named; a fresh copy for a
	// continuation is one of them too.
	if s.Instances > 0 && s.Base() != e.env.Dispatcher {
		to, act, why := e.instance(s, o.why)

		return to, act, why, alts
	}

	if o.fresh > 0 {
		return fmt.Sprintf("%s#%d", s.Base(), o.fresh), ActionCopy, o.why, alts
	}

	switch s.State {
	case StateIdle:
		return s.Name, ActionTask, o.why, alts
	case StateDown:
		return s.Name, ActionUpTask, o.why, alts
	}

	return e.busy(s, o)
}

// busy is rule 7: a seat that is busy gives way to its copy (one that is idle, else a new one: copy-or-pool), else to
// a free seat of the same plan from the pool; with none of those the task queues behind its work.
func (e *engine) busy(s Seat, o outcome) (string, Action, string, []Alternative) {
	note := s.Name + " is " + s.why()
	alts := append(slices.Clone(o.alts), Alternative{To: s.Name, Why: s.why()})
	base := s.Base()

	if e.table.Busy != PoolOnly && base != e.env.Dispatcher {
		for _, c := range e.group(base) {
			if c.Name != s.Name && c.State == StateIdle {
				return c.Name, ActionTask, join(o.why, note, c.Name+" is idle: its copy takes it"), alts
			}
		}

		if n := e.freeCopy(base); n > 0 {
			name := fmt.Sprintf("%s#%d", base, n)

			return name, ActionCopy, join(o.why, note, "a new copy "+name+" takes it"), alts
		}
	}

	if alt := e.freeOfPlan(s); alt != nil {
		return alt.Name, taskFor(alt.State), join(o.why, note, alt.Name+" is "+string(alt.State)+", the same plan"), alts
	}

	return s.Name, ActionTask, join(o.why, note, "no copy or free seat of its plan: it queues behind its work"), alts
}

func taskFor(s State) Action {
	if s == StateDown {
		return ActionUpTask
	}

	return ActionTask
}

func join(parts ...string) string {
	var out []string

	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}

	return strings.Join(out, "; ")
}

// group is a role and its live copies, the role first, then by copy number.
func (e *engine) group(base string) []Seat {
	var out []Seat

	for _, s := range e.env.Seats {
		if s.Base() == base {
			out = append(out, s)
		}
	}

	sort.SliceStable(out, func(i, j int) bool { return copyNumber(out[i].Name) < copyNumber(out[j].Name) })

	return out
}

// freeCopy is the lowest copy number of a role no seat has, 0 when none may be made.
func (e *engine) freeCopy(base string) int {
	taken := map[int]bool{}

	for _, s := range e.group(base) {
		taken[copyNumber(s.Name)] = true
	}

	for n := 2; n <= e.env.MaxCopy; n++ {
		if !taken[n] {
			return n
		}
	}

	return 0
}

// Instance is the instance of a role with instances: that takes work given to the role by name (zmina task new <role>), with
// the action and why: as when a rule of the routes picks it. full says every instance is busy.
func Instance(name string, env Env) (to string, act Action, why string, full bool) {
	e := &engine{env: env}

	s, ok := env.seat(name)
	if !ok {
		return name, ActionTask, name + " is not a seat of this crew", false
	}

	to, act, why = e.instance(s, "")

	return to, act, why, e.full
}

// InstanceToResume is the instance of a role with instances: that takes a task back (reopened) to go on in the task's own
// conversation: as Instance, but never an idle one, whose conversation is another's. One that is down, or a new one, starts
// on the task and resumes it; with all of them busy it queues as any task does.
func InstanceToResume(name string, env Env) (to string, act Action, why string, full bool) {
	e := &engine{env: env, resume: true}

	s, ok := env.seat(name)
	if !ok {
		return name, ActionTask, name + " is not a seat of this crew", false
	}

	to, act, why = e.instance(s, "")

	return to, act, why, e.full
}

// instance picks the instance of s's role that takes the work: an idle one that holds no task, else one that is down (the
// role itself, or a copy whose state is still kept), else a new copy up to the role's instances:, else, all of them busy,
// the least loaded (fewest tasks, then the lowest number), where the work queues (e.full). One that goes down after its task
// (Done) is never free: work queued at it starts in a fresh session once it is down. An instance that cannot take work
// (asleep, broken) is never picked, and its number is not given to a new one.
func (e *engine) instance(s Seat, why string) (string, Action, string) {
	base := s.Base()
	group := e.group(base)

	free := []State{StateIdle, StateDown}
	if e.resume {
		free = free[1:]
	}

	for _, want := range free {
		for _, c := range group {
			if c.State == want && c.Away == "" {
				return c.Name, taskFor(c.State), join(why, c.Name+" is "+string(c.State)+": a free instance of "+base)
			}
		}
	}

	taken := map[int]bool{}
	for _, c := range group {
		taken[copyNumber(c.Name)] = true
	}

	// The role itself is instance 1; its copies #2 … are the others.
	for n := 2; n <= s.Instances && n <= e.env.MaxCopy; n++ {
		if !taken[n] {
			name := fmt.Sprintf("%s#%d", base, n)

			return name, ActionCopy, join(why, fmt.Sprintf("no instance of %s is free: a new one, %s (%d of %d)", base, name, n, s.Instances))
		}
	}

	var least *Seat

	for i := range group {
		c := &group[i]
		if c.State != StateBusy || c.Away != "" {
			continue
		}

		if least == nil || len(c.Tasks) < len(least.Tasks) {
			least = c
		}
	}

	if least == nil {
		// Work that resumes its own conversation and finds every instance idle in another's waits at the first: it is recorded for
		// it, not handed, and the instance goes down and starts on it in the task's conversation (zmina's beat).
		if e.resume {
			for _, c := range group {
				if c.State == StateIdle && c.Away == "" {
					return c.Name, ActionTask, join(why, fmt.Sprintf("every instance of %s is idle in another conversation: it waits at %s, "+
						"which goes down and resumes it", base, c.Name))
				}
			}
		}

		return s.Name, ActionTask, join(why, "no instance of "+base+" can take work: it queues at "+s.Name)
	}

	e.full = true

	return least.Name, ActionTask, join(why, fmt.Sprintf("all %d instances of %s are taken: it queues at the least loaded, %s (%s)",
		s.Instances, base, least.Name, least.why()))
}

// freeOfPlan is a seat of the first pool that bills the plan s bills (Seat.plan) and is not of s's role, nor barred from the review the
// work is (barred): an idle one, else a down one, in the pool's order.
func (e *engine) freeOfPlan(s Seat) *Seat {
	for _, r := range e.table.Rules {
		if r.Kind != Pool {
			continue
		}

		for _, want := range []State{StateIdle, StateDown} {
			for _, name := range r.Seats {
				if c, ok := e.env.seat(name); ok && c.State == want && c.plan() == s.plan() && c.Base() != s.Base() && c.Away == "" &&
					e.barred(c.Name) == "" && e.notLead(c) == "" {
					return &c
				}
			}
		}

		return nil
	}

	return nil
}

func (e *engine) eval(r Rule) outcome {
	e.same = r.SameFamily

	switch r.Kind {
	case OtherCrew:
		return e.otherCrew(r)
	case Continuation:
		return e.continuation(r)
	case Project:
		return e.project(r)
	case WorkKind:
		return e.workKind(r)
	case Review:
		return e.review(r)
	case Pool:
		return e.pool(r)
	}

	return outcome{why: "unknown rule kind " + string(r.Kind)}
}

// Within reports whether path is dir or below it, both absolute and cleaned.
func Within(path, dir string) bool {
	path, dir = filepath.Clean(path), filepath.Clean(dir)
	if path == dir {
		return true
	}

	rel, err := filepath.Rel(dir, path)

	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func (e *engine) otherCrew(r Rule) outcome {
	if e.in.Repo == "" {
		return outcome{why: "no --repo"}
	}

	// The task under review is this crew's, wherever its repo is: its review is the review rule's.
	if e.in.reviewOf() != "" {
		return outcome{why: "a review is the review rule's"}
	}

	if !Within(e.in.Repo, r.Under) {
		return outcome{why: notUnder + r.UnderText}
	}

	return outcome{tell: r.Tell, why: "repo under " + r.UnderText}
}

// awayTell is the answer for a seat that runs on another node: tell that crew's dispatcher, which owns the seat.
func awayTell(s Seat, why string) outcome {
	return outcome{tell: s.Away, awaySeat: s.Name, why: join(why, s.Name+" is placed on "+s.Away+", not on this node")}
}

// seat is the seat of a name as a rule sees it. An instance of a role with instances: that cannot take work (asleep,
// broken) stands for its role: the first other instance that can is in its place, since any instance takes the role's work.
func (e *engine) seat(name string) (Seat, bool) {
	s, ok := e.env.seat(name)
	if !ok || s.State != StateUnavailable || s.Away != "" || s.Instances == 0 || s.Base() == e.env.Dispatcher {
		return s, ok
	}

	for _, c := range e.group(s.Base()) {
		if c.State != StateUnavailable && c.Away == "" {
			return c, true
		}
	}

	return s, ok
}

// usable is the seat of a name when work can be given to it, else why not.
func (e *engine) usable(name string) (Seat, string) {
	s, ok := e.seat(name)

	switch {
	case !ok:
		return Seat{}, name + " is not a seat of this crew"
	case s.State == StateUnavailable:
		return Seat{}, name + " is " + s.why()
	case e.notLead(s) != "":
		return Seat{}, e.notLead(s)
	}

	return s, ""
}

// notLead says why a worker seat takes no work from whoever asks: only its lead gives it work. Empty for an ordinary seat,
// for the lead (or a copy of it) asking, and for the owner (his hand, his cockpit), who may file a worker's task as the ledger
// lets him (ledger.RefuseFiler); a review is never a worker's, whoever asks for it.
func (e *engine) notLead(s Seat) string {
	owner := (e.env.By == Hand || e.env.By == UI) && e.in.Kind != ReviewKind
	if s.Lead == "" || Base(e.env.By) == s.Lead || owner {
		return ""
	}

	return s.Name + " works under " + s.Lead + ": only " + s.Lead + " gives it work"
}

func (e *engine) continuation(r Rule) outcome {
	t := e.in.After
	if t == nil {
		return outcome{why: "no --after"}
	}

	if e.in.reviewOf() != "" {
		return outcome{why: "a review is the review rule's"}
	}

	// The seat that did it: the copy if it is still there, else its role.
	target, ok := e.seat(t.Seat)
	if !ok {
		target, ok = e.seat(Base(t.Seat))
	}

	if !ok {
		return outcome{seen: true, why: fmt.Sprintf("%s was done by %s, which is not a seat of this crew", t.ID, t.Seat)}
	}

	if target.Away != "" {
		return awayTell(target, fmt.Sprintf("goes on from %s, done by %s", t.ID, target.Name))
	}

	if target.State == StateUnavailable {
		return outcome{seen: true, why: fmt.Sprintf("%s was done by %s, which is %s", t.ID, target.Name, target.why())}
	}

	if why := e.notLead(target); why != "" {
		return outcome{seen: true, why: fmt.Sprintf("%s was done by %s", t.ID, why)}
	}

	fresh := r.FreshOver
	if fresh <= 0 {
		fresh = DefaultFreshOver
	}

	why := fmt.Sprintf("goes on from %s, done by %s", t.ID, target.Name)

	share, known := target.ContextShare()
	if known {
		why += fmt.Sprintf(", context %d%%", share)
	}

	if known && share > fresh {
		if n := e.freeCopy(target.Base()); n > 0 && target.Base() != e.env.Dispatcher {
			return outcome{seat: &target, fresh: n, why: fmt.Sprintf("%s was done by %s, whose context %d%% is over %d%%: a fresh copy",
				t.ID, target.Name, share, fresh)}
		}

		why += fmt.Sprintf(" is over %d%%, but no copy can be made", fresh)
	}

	return outcome{seat: &target, why: why}
}

// projectOf is the project the work is for: the one named, else the repo's directory name.
func (in Input) projectOf() string {
	if in.Project != "" {
		return in.Project
	}

	if in.Repo != "" {
		return filepath.Base(in.Repo)
	}

	return ""
}

func (e *engine) project(r Rule) outcome {
	name := e.in.projectOf()
	if name == "" {
		return outcome{why: "no --project or --repo"}
	}

	// The project's owner is most often the author: a review of its work is never the project rule's.
	if e.in.reviewOf() != "" {
		return outcome{why: "a review is the review rule's"}
	}

	seat, ok := r.Owners[name]
	if !ok {
		return outcome{why: fmt.Sprintf("project %s has no owner", name)}
	}

	if a, ok := e.env.seat(seat); ok && a.Away != "" {
		return awayTell(a, fmt.Sprintf("project %s is owned by %s", name, seat))
	}

	s, why := e.usable(seat)
	if why != "" {
		return outcome{seen: true, why: fmt.Sprintf("project %s: %s", name, why)}
	}

	return outcome{seat: &s, why: fmt.Sprintf("project %s is owned by %s", name, seat)}
}

func (e *engine) workKind(r Rule) outcome {
	kind := e.in.Kind
	if kind == "" {
		return outcome{why: "no --kind"}
	}

	// A review of a task is the review rule's alone, whatever seat a kind names for reviews: the route and zmina's own review
	// loop, which takes only rule 5's answer, then pick the same seat.
	if e.in.reviewOf() != "" {
		return outcome{why: "a review is the review rule's"}
	}

	seat, ok := r.Owners[kind]
	if !ok {
		if kind == ReviewKind {
			return outcome{why: "a review is the review rule's"}
		}

		return outcome{seen: true, why: fmt.Sprintf("kind %s has no seat in routes (%s)", kind, ownerNames(r.Owners))}
	}

	if a, ok := e.env.seat(seat); ok && a.Away != "" {
		return awayTell(a, fmt.Sprintf("kind %s goes to %s", kind, seat))
	}

	s, why := e.usable(seat)
	if why != "" {
		return outcome{seen: true, why: fmt.Sprintf("kind %s: %s", kind, why)}
	}

	return outcome{seat: &s, why: fmt.Sprintf("kind %s goes to %s", kind, seat)}
}

// ownerNames lists the names a map of owners knows, sorted, six at most.
func ownerNames(m map[string]string) string {
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}

	sort.Strings(names)

	if len(names) > 6 {
		return strings.Join(names[:6], ", ") + ", …"
	}

	return strings.Join(names, ", ")
}

// hasReview reports whether the table has a review rule.
func (t Table) hasReview() bool {
	for _, r := range t.Rules {
		if r.Kind == Review {
			return true
		}
	}

	return false
}

// reviewOf is the role (a copy's base) whose work a review is of; empty when the work is no review of a task.
func (in Input) reviewOf() string {
	if in.Kind != ReviewKind || in.Of == nil {
		return ""
	}

	return Base(in.Of.Seat)
}

// authorText is "T-14 by dev (claude)": the task, its seat and the seat's model family.
func (e *engine) authorText(t *Task) string {
	out := t.ID + " by " + t.Seat

	if fam, ok := e.familyOf(t.Seat); ok {
		out += " (" + fam + ")"
	}

	return out
}

// familyOf is the model family of a seat by its name, a copy that is gone read as its role; ok is false when neither is a
// seat of this crew.
func (e *engine) familyOf(name string) (string, bool) {
	if s, ok := e.env.seat(name); ok {
		return s.family(), true
	}

	if s, ok := e.env.seat(Base(name)); ok {
		return s.family(), true
	}

	return "", false
}

// barred is why a seat may not review the work: it is the author or a copy of it, or it runs the author's model family (a
// review is the other family's eyes, unless the review rule being evaluated has same_family), or the author's family is not
// known (nobody may then: the route does not guess). Empty when it may, and for every seat when the work is no review of a task.
func (e *engine) barred(name string) string {
	author := e.in.reviewOf()

	switch {
	case author == "":
		return ""
	case Base(name) == author:
		return "the author"
	}

	fam, ok := e.familyOf(e.in.Of.Seat)
	if !ok {
		return "the author's model family is not known: " + e.in.Of.Seat + " is not a seat of this crew"
	}

	if f, ok := e.familyOf(name); ok && f == fam && !e.same {
		return "the author's model family (" + fam + ")"
	}

	return ""
}

// familyText is how a review's seat stands to the author's model family fam, in a why.
func (e *engine) familyText(s Seat, fam string) string {
	if s.family() == fam {
		return "a separate seat of the author's model family (same_family)"
	}

	return "not the author's model family"
}

func (e *engine) review(r Rule) outcome {
	if e.in.Kind != ReviewKind {
		return outcome{why: "not a review"}
	}

	of := e.in.Of
	if of == nil {
		return outcome{seen: true, why: "a review needs --of: the author may not review"}
	}

	text := e.authorText(of)

	fam, known := e.familyOf(of.Seat)
	if !known {
		return outcome{seen: true, why: "review of " + text + ": the author's model family is not known (" + of.Seat +
			" is not a seat of this crew), and a review goes to the other one"}
	}

	var alts []Alternative

	// A seat is out when it is the author, a copy of it, of its model family, or cannot take work; why says it.
	out := func(name string) (Seat, string) {
		if why := e.barred(name); why != "" {
			return Seat{}, why
		}

		if a, ok := e.env.seat(name); ok && a.Away != "" {
			return Seat{}, "placed on " + a.Away + ", not on this node"
		}

		return e.usable(name)
	}

	first, again := r.First, r.Again
	if len(again) == 0 {
		again = []string{first}
	}

	// awayFirst is the first review's seat when it runs on another node: it is passed over like a seat that cannot take work, and
	// the seats this node runs take the review; only with none of them is the other crew the answer (the caller tells nobody).
	var awayFirst *Seat

	if !e.in.Rereview && first != "" {
		if a, ok := e.env.seat(first); ok && a.Away != "" && e.barred(first) == "" {
			awayFirst = &a

			alts = append(alts, Alternative{To: first, Why: "placed on " + a.Away + ", not on this node"})
		} else {
			s, why := out(first)
			if why == "" {
				return outcome{seat: &s, why: fmt.Sprintf("%s, first review by %s (%s)", text, s.Name, s.family())}
			}

			alts = append(alts, Alternative{To: first, Why: why})
		}
	}

	var free []Seat

	for _, name := range again {
		if s, why := out(name); why == "" {
			free = append(free, s)
		}
	}

	var chosen *Seat

	for _, want := range []State{StateIdle, StateDown, StateBusy} {
		for i := range free {
			if free[i].State == want && chosen == nil {
				chosen = &free[i]
			}
		}
	}

	if chosen == nil {
		if awayFirst != nil {
			o := awayTell(*awayFirst, "first review of "+text+", and no seat of this node can take it")
			o.alts = dedupeAlts(alts)

			return o
		}

		none := "no seat of another model family than " + fam + " can take it"
		if e.same {
			none = "no seat but the author and its copies can take it"
		}

		return outcome{seen: true, why: "review of " + text + ": " + none, alts: dedupeAlts(alts)}
	}

	// Seats listed before the pick that were passed over because they are busy, and the rest as alternatives.
	var passed []string

	for _, name := range again {
		if name == chosen.Name {
			break
		}

		if s, why := out(name); why == "" && s.State == StateBusy {
			passed = append(passed, name+" "+s.why())
		}
	}

	for _, name := range again {
		if name == chosen.Name {
			continue
		}

		if s, why := out(name); why != "" {
			alts = append(alts, Alternative{To: name, Why: why})
		} else {
			alts = append(alts, Alternative{To: name, Why: s.why()})
		}
	}

	kind := "review"
	if e.in.Rereview {
		kind = "re-review"
	}

	why := join(kind+", "+text, strings.Join(passed, "; "),
		fmt.Sprintf("%s (%s) %s, %s", chosen.Name, chosen.family(), chosen.State, e.familyText(*chosen, fam)))
	if awayFirst != nil {
		why = join(why, "the first review seat "+awayFirst.Name+" is placed on "+awayFirst.Away+", not on this node")
	}

	return outcome{seat: chosen, why: why, alts: dedupeAlts(alts)}
}

// dedupeAlts keeps the first of each seat, in order.
func dedupeAlts(in []Alternative) []Alternative {
	seen := map[string]bool{}

	var out []Alternative

	for _, a := range in {
		if !seen[a.To] {
			seen[a.To] = true
			out = append(out, a)
		}
	}

	return out
}
