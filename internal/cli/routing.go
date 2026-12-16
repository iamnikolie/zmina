package cli

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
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
