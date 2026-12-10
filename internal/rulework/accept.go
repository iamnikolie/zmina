package rulework

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/todoflow"
)

// ruleKindsGathered are the kinds whose facts this build gathers: the rest are refused by todo add --rule.
var ruleKindsGathered = []string{rule.KindAccept, rule.KindCrewSync, rule.KindSeat}

// RuleAsk is what todo add --rule <kind> (and todo decided --rule <kind>, ask.Kind decided) makes of an ask before it is added:
// its default words and recommendation, and its rule in the mode the crew file gives the kind. It says what to tell the asker when
// the kind does not run (off: an ordinary ask). accept is about the task's reviewed work; seat about one more instance of the
// task's role, which must have instances:; criteria:<kind> about the draft at draft (its task optional).
func RuleAsk(c *crew.Crew, kind string, ask *asks.Ask, noText bool, draft string) (string, error) {
	var path, sum string

	k, meaning := rule.MeaningOf(kind)

	switch {
	case !crew.ValidKind(kind):
		return "", fmt.Errorf("--rule %s: no such kind (%s)", kind, crew.KindsWord())
	case meaning:
		var err error
		if path, sum, err = meaningAsk(c, k, ask, noText, draft); err != nil {
			return "", err
		}
	case draft != "":
		return "", fmt.Errorf("--draft is the draft of a kind read by meaning: --rule criteria:<kind>, not %s", kind)
	default:
		if err := typedTaskAsk(c, kind, ask, noText); err != nil {
			return "", err
		}
	}

	var said string

	// On only where the owner's hand set it and nothing demoted it (readRule); a decided item is the role's own take, compared in
	// shadow whatever the mode.
	mode := asks.RuleShadow

	// The batch form's branch, head and base, read when it was filed (todo decided --branch), stay on the rule.
	where := ask.Rule
	ask.Rule = nil

	switch r := ReadRule(c, kind); {
	case r.Mode == crew.RuleOff:
		return "rules: " + kind + " is off in the crew file: asked as any question, no rule ran", nil
	case r.Mode == crew.RuleOn && ask.Kind != asks.Decided:
		mode = asks.RuleOn
	case r.Mode == crew.RuleOn:
		said = "rules: " + kind + " is on: a decided item is compared with the rule in shadow, as before"
	case r.File == crew.RuleOn:
		said = "rules: " + kind + " is on in the crew file, read as shadow: " + r.Why
	}

	ask.Rule = &asks.Rule{Kind: kind, Mode: mode, Draft: path, DraftSum: sum}

	switch {
	case where != nil:
		ask.Rule.Branch, ask.Rule.Head, ask.Rule.Base = where.Branch, where.Head, where.Base
	case kind == rule.KindAccept:
		ask.Rule.Base = taskBase(c, ask.Task)
	}

	return said, nil
}

// typedTaskAsk is ruleAsk for the kinds about a task (accept, seat): its words and recommendation.
func typedTaskAsk(c *crew.Crew, kind string, ask *asks.Ask, noText bool) error {
	switch {
	case !slices.Contains(ruleKindsGathered, kind):
		return fmt.Errorf("--rule %s: this build gathers the facts of %s and criteria:<kind> only", kind,
			strings.Join(ruleKindsGathered, ", "))
	case kind == rule.KindCrewSync:
		return errors.New("--rule crew-sync is a crew push the owner is asked: zmina todo add --rule crew-sync --action crew-push <node>")
	case ask.Rule != nil && ask.Rule.Branch != "":
		acceptBatchText(ask, noText)

		return nil
	case ask.Task == "":
		return fmt.Errorf("--rule %s is about a task: --task T-n", kind)
	}

	t, err := (&task.Store{Dir: c.Layout().Tasks(), Rename: c.Canonical}).Get(ask.Task)
	if err != nil {
		return fmt.Errorf("--rule %s: %w", kind, err)
	}

	switch kind {
	case rule.KindSeat:
		role, err := seatAskRole(c, t)
		if err != nil {
			return err
		}

		seatRuleText(ask, role, noText)
	default:
		acceptRuleText(ask, noText)
	}

	return nil
}

// acceptRuleText is what a typed accept ask says when it is given no words, and its recommendation.
func acceptRuleText(ask *asks.Ask, noText bool) {
	switch {
	case ask.Kind == asks.Decided && noText:
		ask.Text = "Took " + ask.Task + "'s reviewed work into local main"
	case ask.Kind == asks.Decided:
	case noText:
		ask.Text = "Accept " + ask.Task + ": merge its reviewed work into local main?"
	}

	if ask.Rec == "" && ask.Kind != asks.Decided {
		ask.Rec = "merge it into local main"
	}
}

// RuleWords is a typed ask's verdict as a card says it, "accept v1: owner (review, verify) · agree"; empty while it may not be
// shown (a shadow ask still open) or before the rule ran.
func RuleWords(a asks.Ask) string {
	r := a.Rule
	if r == nil || a.RuleHidden() || !r.Gathered() {
		return ""
	}

	w := fmt.Sprintf("%s v%d: %s", r.Kind, r.Version, r.Answer)

	var failed []string

	for _, f := range r.Facts {
		if !f.Held {
			failed = append(failed, f.Name)
		}
	}

	if len(failed) > 0 {
		w += " (" + strings.Join(failed, ", ") + ")"
	}

	if r.Agreed != "" {
		w += " · " + r.Agreed
	}

	return w
}

// VerdictWait is how long a role's typed accept take stays off the owner's list waiting for the rule's verdict: a pass waits one
// done_check run (30m) and the machine's test turn (1h at most). Past it with no verdict (the pass could not run, or failed) the
// item shows as any decided item, for what is left of its week.
const VerdictWait = 24 * time.Hour

// ShadowHidden reports whether a decided item is kept off the owner's list (todo ls, its JSON, the page, what plugins and pushes
// read of it): a role's take recorded with --rule accept, while the crew file does not set accept off, that the rule agreed with or
// has not judged yet (verdictWait at most). A disagreement shows it, beside its one look; todo ls --all shows them all. A batch
// item (a branch into main) always shows, whatever the verdict: his list is the one place a shadow yes on a merge reaches him.
func ShadowHidden(c *crew.Crew, a asks.Ask, now time.Time) bool {
	r := a.Rule
	if a.Kind != asks.Decided || !a.Open() || r == nil || r.Kind != rule.KindAccept || r.Of != "" || r.Branch != "" ||
		c.Rules.Mode(rule.KindAccept) == crew.RuleOff {
		return false
	}

	switch r.Agreed {
	case asks.RuleAgree:
		return true
	case "":
		return !r.Gathered() && now.Sub(a.Created) <= VerdictWait
	}

	return false
}

// RulePending is the typed asks of crew c whose facts are not gathered yet and whose kind the crew file does not set off, oldest
// first: an ask of a kind set off waits for the owner as any other, and nothing is gathered or spent for it.
func RulePending(c *crew.Crew) []string {
	items, _, err := (&asks.Store{Dir: c.Layout().Asks(), Rename: c.Canonical}).Scan()
	if err != nil {
		return nil
	}

	var ids []string

	for _, it := range items {
		if it.Rule != nil && !it.Rule.Gathered() && c.Rules.Mode(it.Rule.Kind) != crew.RuleOff {
			ids = append(ids, it.ID)
		}
	}

	return ids
}

// NoReplace is env whose every git command reads a repository's own objects: git --no-replace-objects, which also passes
// GIT_NO_REPLACE_OBJECTS=1 to what it runs. A replace ref over a commit never changes what a rule reads of it.
type NoReplace struct{ loop.Env }

// Git runs git in dir with --no-replace-objects first.
func (e NoReplace) Git(ctx context.Context, dir string, args ...string) (string, error) {
	return e.Env.Git(ctx, dir, append([]string{"--no-replace-objects"}, args...)...)
}

// KeepVerdict writes the rule's verdict on the ask's rule, when it ran.
func KeepVerdict(r *asks.Rule, v rule.Verdict, now time.Time) {
	r.Kind, r.Version, r.Answer, r.At = v.Kind, v.Version, string(v.Answer), now
	r.Facts = make([]asks.Fact, 0, len(v.Facts))

	for _, f := range v.Facts {
		r.Facts = append(r.Facts, asks.Fact{Name: f.Name, Want: f.Want, Got: f.Got, Held: f.Held})
	}
}

// UnreadableLedger names each task file (by its file name) and each ask file (by the head of what the scan said of it) that did not
// load, tasks first.
func UnreadableLedger(tasks map[string]string, askProblems []string) []string {
	var out []string

	for _, name := range slices.Sorted(maps.Keys(tasks)) {
		out = append(out, "task "+name)
	}

	for _, p := range askProblems {
		head, _, _ := strings.Cut(p, ": ")
		out = append(out, head)
	}

	return out
}

// OwnerOrZmina reports whether by is the owner (his hand, his cockpit) or zmina's own machinery: no seat.
func OwnerOrZmina(by string) bool { return by == "" || by == "hand" || by == "ui" || by == "zmina" }

// LastReviewOf is the review task of id in the highest round, as the merge loop takes it.
func LastReviewOf(id string, tasks []task.Task) (task.Task, bool) {
	var (
		last  task.Task
		found bool
	)

	for _, t := range tasks {
		if r := t.Review; r != nil && r.Of == id && (!found || r.Round > last.Review.Round) {
			last, found = t, true
		}
	}

	return last, found
}

// AcceptGitFacts are the accept rule's facts from git: the head the task's worktree stands at, the merge loop's gate run on that
// head merged with main (clean, the crew's done_check), and the diff the merge makes against main, with the heading of every Markdown
// section it touches. stored is main as the ask read it when filed: the gate merges onto it, so a pass after the merge still sees the
// work's own changes; "" (an older ask) reads main now, and so does current (an item the rule takes: main moved by another landing
// since the filing would refuse the take, so the gate and its check run on the merge the take makes).
func AcceptGitFacts(ctx context.Context, f *rule.AcceptFacts, c *crew.Crew, env loop.Env, t task.Task, stored string,
	current bool) AcceptGate {
	git := func(dir string, args ...string) (string, bool) {
		out, err := env.Git(ctx, dir, args...)

		return out, err == nil
	}

	if t.Worktree == "" {
		return AcceptGate{}
	}

	head, ok := git(t.Worktree, "rev-parse", "--verify", "HEAD")
	if f.Head = strings.TrimSpace(head); !ok {
		f.Head = ""

		return AcceptGate{}
	}

	if t.Repo == "" {
		return AcceptGate{}
	}

	repo := crew.ResolvePath(c.Dir, t.Repo)

	base := stored
	if current || base == "" {
		now, ok := git(repo, "rev-parse", "--verify", loop.Main)
		if base = strings.TrimSpace(now); !ok || base == "" {
			return AcceptGate{}
		}
	}

	check := AcceptCheck(c, env)
	g := loop.GateWith(ctx, env, repo, base, f.Head, loop.MergeMessage(t), check)
	// An older ask (no stored base) is judged as before; on a stored base, or main now for an ask that has one, a merge that brings
	// nothing says nothing of the work.
	f.MergeClean, f.MergeEmpty = g.Merge != "", stored != "" && g.Merge == base

	if check.Run != nil {
		f.VerifyBy = check.Name

		switch g.Gate {
		case task.GateGreen:
			f.Verify = &rule.CheckRun{Head: g.Merge, Pass: true}
		case task.GateRed:
			f.Verify = &rule.CheckRun{Head: g.Merge}
		}
	}

	if g.Merge == "" {
		return AcceptGate{}
	}

	f.Diff = MergeDiff(ctx, env, repo, base, g.Merge)

	ran, _ := crew.DoneCheckWords(c.DoneCheck)
	if check.Run == nil {
		ran = ""
	}

	return AcceptGate{Repo: repo, Base: base, Merge: g.Merge, Head: f.Head, Check: ran}
}

// DoneChecker runs a crew's done_check in a directory, as closing a task runs it: the loop's env on this machine does.
type DoneChecker interface {
	DoneCheck(ctx context.Context, dir string, s donecheck.Spec) (out string, err error)
}

// AcceptCheck is the check the accept rule's gate runs on its merge: the crew's own done_check, where the crew sends its checks
// (a server's run, never a make verify of the crew's machine). None, no Run, when the crew has no done_check or env cannot run
// one: the merge is still built for its diff, and the verify fact fails to the owner.
func AcceptCheck(c *crew.Crew, env loop.Env) loop.Check {
	s := c.DoneCheck
	if s == nil || s.Off() || strings.TrimSpace(s.Run) == "" {
		return loop.Check{}
	}

	dc, ok := env.(DoneChecker)
	if !ok {
		return loop.Check{}
	}

	spec := *s

	return loop.Check{Name: donecheck.Line(spec.Run), Run: func(ctx context.Context, dir string) (string, error) {
		return dc.DoneCheck(ctx, dir, spec)
	}}
}

// MeaningKind reports whether kind is read by meaning: criteria:<kind>.
func MeaningKind(kind string) bool {
	_, ok := rule.MeaningOf(kind)

	return ok
}

// AcceptGate is what the accept rule's gather built and the take moves main to: the repository, main when the gate ran, the merge
// commit it built and the head it merged; Check is the done_check the gate ran, in crew.DoneCheckWords ("" none).
type AcceptGate struct {
	Repo, Base, Merge, Head, Check string
}

// DoneCheckWhy says why the crew's done_check is not one the accept rule may take a yes on, "" when it is: the gate's check must be
// the one the crew file said when the owner's hand last wrote accept's mode. A done_check put in or changed since (by a role's
// command, or an edit of the file zmina only noticed) is his to take: zmina rules set accept on, again. owners is that check, in
// crew.DoneCheckWords, when why is "".
func DoneCheckWhy(c *crew.Crew) (owners, why string) {
	raw, err := os.ReadFile(c.Path)
	if err != nil {
		return "", "the crew file does not read: " + err.Error()
	}

	h := c.History()

	w, err := h.RuleWriter(raw, rule.KindAccept)

	switch {
	case err != nil:
		return "", "the crew history does not read: " + err.Error()
	case !w.ByOwner():
		return "", "accept was last changed " + w.Says() + ", not by the owner's hand"
	}

	then, err := h.Bytes(w.Version)
	if err != nil {
		return "", "the crew history does not read: " + err.Error()
	}

	was, errWas := crew.DoneCheckIn(then)
	now, errNow := crew.DoneCheckIn(raw)

	switch {
	case errWas != nil || errNow != nil:
		return "", "done_check does not read"
	case was != now:
		return "", fmt.Sprintf("done_check changed since the owner's hand set accept on (%s): zmina rules set accept on takes it",
			w.At.Local().Format("2006-01-02 15:04"))
	}

	return was, ""
}

// DoneCheckOwners reports whether the crew's done_check is the one the owner's hand set accept on with (doneCheckWhy says none).
func DoneCheckOwners(c *crew.Crew) bool {
	_, why := DoneCheckWhy(c)

	return why == ""
}

// AcceptLedgerFacts are the accept rule's facts zmina keeps itself: the task's state and author, its last review, auto_review's
// rounds, who set its criteria and check, the check that closed it, and the author's decided items still open on it.
func AcceptLedgerFacts(f *rule.AcceptFacts, c *crew.Crew, t task.Task, tasks []task.Task, items []asks.Ask) {
	f.Status, f.Author = string(t.State), t.Role
	f.Worktree = t.Worktree != ""
	f.MaxRounds = c.AutoReview.Rounds

	// Who closed the work and who closed its review, not only whom each was given to: a role with no lead may close another's
	// task, so the author could close its own review with an accept.
	if cl := t.Closed; cl != nil && !OwnerOrZmina(cl.By) {
		f.Closer = cl.By
	}

	if rev, ok := LastReviewOf(t.ID, tasks); ok {
		f.Review = &rule.AcceptReview{Assignee: rev.Role, Passes: rev.State == task.Done && rev.Review.Passes(),
			Head: rev.Review.Head, Round: rev.Review.Round}

		if cl := rev.Closed; cl != nil {
			f.Review.Reviewer, f.Review.Bound = cl.By, !cl.Unbound
		}
	}

	f.Criteria, f.CriteriaBy = len(t.Criteria) > 0, t.CriteriaBy
	f.Check, f.CheckBy = t.Check != nil, t.CheckBy

	if cl := t.Closed; cl != nil && cl.State == task.Done {
		if cl.CheckBy != "" {
			f.CheckBy = cl.CheckBy
		}

		if r := cl.Check; r != nil {
			f.CheckRun = &rule.CheckRun{Head: r.Commit, Pass: r.Passed()}
		}
	}

	for _, it := range items {
		// A typed decided item of accept is the merge decided, the very thing judged, not a decision the work still waits on.
		if it.Rule != nil && it.Rule.Kind == rule.KindAccept {
			continue
		}

		if it.Kind == asks.Decided && it.Open() && task.Normalize(it.Task) == t.ID && todoflow.BaseRole(it.Role) == todoflow.BaseRole(t.Role) {
			f.OpenDecided++
		}
	}
}
