package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/criteria"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/todoflow"
	"github.com/iamnikolie/zmina/internal/txt"
)

// Decisions by rules, in shadow (see Rules in the skill reference). A role asks a typed question (zmina todo add --rule accept --task T-n);
// the ask goes to whoever decides it today, as any ask does (the owner, or the asker's lead). The ticker gathers the facts
// itself, never from the role's words, and keeps the rule's verdict on the ask, out of every view until the ask is answered;
// the answer is then compared with it (asks.Rule.Agreed, event rule-shadow). A kind on by the owner's hand acts instead (rules_on.go):
// accept's yes merges into local main as the merge loop does; nothing is pushed or installed by a rule.

// ruleShadowLog writes the event that an answer was compared with the rule's verdict: what the rule said, who answered and how,
// and whether they agree. Nothing when it was not compared.
func ruleShadowLog(s *shift.Shift, a asks.Ask) {
	r := a.Rule
	if r == nil || r.Agreed == "" {
		return
	}

	answered := map[asks.State]string{asks.Yes: "yes", asks.Answered: "in words", asks.Done: "done", asks.Parked: "later",
		asks.Ignored: "set aside"}[a.State]

	s.Log("zmina", "rule-shadow", a.Task, fmt.Sprintf("%s · rule %s v%d said %s, %s answered %s: %s", a.ID, r.Kind, r.Version,
		r.Answer, txt.Dash(a.ClosedBy), txt.Dash(answered), r.Agreed))
}

// ownerDecided reports whether the answer an ask's rule is compared with is the owner's: his own ask answered (by him, through
// a plugin or the page, or a role recording what he said), or his redo of a decided item. A decided item a role took, and a
// worker's ask its lead answered, are a role's.
func ownerDecided(a asks.Ask) bool {
	if a.Kind == asks.Decided {
		return a.State == asks.Answered
	}

	return a.To == "" || !strings.HasPrefix(a.ClosedBy, "role "+todoflow.BaseRole(a.To))
}

// ruleSettled is what follows a shadow rule's comparison: the rule-shadow event; on a look, its answer carried to the item it is
// about (the owner's answer is that item's baseline); on an item a role or a lead decided and the rule did not agree with, one
// look for the owner, the verdict kept from it until he answers. An agreement adds none. byOwner: the answer compared is his.
func ruleSettled(s *shift.Shift, a asks.Ask, byOwner bool) error {
	r := a.Rule
	if r == nil || r.Agreed == "" {
		return nil
	}

	ruleShadowLog(s, a)

	switch {
	case r.Of != "":
		item, err := askStore(s.Crew).Get(r.Of)
		if err != nil || item.Rule == nil {
			return nil //nolint:nilerr // the item is gone: nothing to carry the answer to
		}

		item.Rule.Agreed = r.Agreed

		return askStore(s.Crew).Put(item)
	case byOwner || r.Agreed == asks.RuleAgree || r.Look != "":
		return nil
	}

	look, err := s.Asks.Add(ruleLook(a, lookRole(s, a)), s.Now())
	if err != nil {
		return err
	}

	a.Rule.Look = look.ID
	if err := askStore(s.Crew).Put(a); err != nil {
		return err
	}

	s.Log("zmina", "rule-look", a.Task, look.ID+" · a look for the owner on "+a.ID)

	return nil
}

// lookRole is the role a seat item is about (its task's role, without the copy number); "" for any other kind or a task gone.
func lookRole(s *shift.Shift, a asks.Ask) string {
	if a.Rule == nil || a.Rule.Kind != rule.KindSeat {
		return ""
	}

	t, err := taskStore(s.Crew).Get(a.Task)
	if err != nil {
		return ""
	}

	base, _, _ := shift.SplitInstance(t.Role)

	return base
}

// ruleLook is the look put to the owner on an item a role decided otherwise than the rule: the same question, put to him, with
// what the decider did, and the verdict kept on it hidden until he answers. On accept a yes takes the work into local main; on
// seat (role: the task's role) it is one more instance of the role; on crew-sync the push to the ask's node.
func ruleLook(a asks.Ask, role string) asks.Ask {
	took, _ := a.Baseline()

	decider, did := todoflow.BaseRole(a.Role), "took it"
	if a.Kind != asks.Decided {
		decider = strings.TrimPrefix(a.ClosedBy, "role ")
	}

	if !took {
		did = "did not take it"
		if a.Answer != "" {
			did = "answered «" + txt.Clip(a.Answer, 120) + "»"
		}
	}

	rr := *a.Rule
	rr.Agreed, rr.Look, rr.Of, rr.Facts = "", "", a.ID, slices.Clone(a.Rule.Facts)

	title, question, rec := "Look: "+a.Task+" into local main?", "Should "+a.Task+"'s reviewed work go into local main?",
		"merge it into local main"
	switch {
	case rr.Branch != "":
		// A batch: how many tasks only; which, and the facts that failed, he sees after he answers.
		n := rulework.BatchMembers(rr.Facts)
		batch := fmt.Sprintf("%s (%d %s)", rr.Branch, n, txt.Plural(n, "task", "tasks"))
		title, question = "Look: "+batch+" into local main?", "Should "+batch+" go into local main?"
	case rr.Kind == rule.KindSeat:
		role = txt.Dash(role)
		title, question, rec = "Look: one more "+role+" for "+a.Task+"?",
			"Should "+role+" get one more instance for "+a.Task+", queued at a busy one?", "add one instance of "+role
	case rulework.MeaningKind(rr.Kind):
		k, _ := rule.MeaningOf(rr.Kind)
		title, question, rec = "Look: accept the "+k+" draft?", "Should the "+k+" draft "+txt.Dash(rr.Draft)+" be accepted?", "accept it"
	case rr.Kind == rule.KindCrewSync:
		node := "the node"
		if a.Action != nil && a.Action.Node != "" {
			node = a.Action.Node
		}

		title, question, rec = "Look: crew push "+node+"?", "Should this crew's file have been pushed to "+node+"?", "push it"
	}

	return asks.Ask{Kind: asks.Decision, Class: asks.Look, Role: "zmina", By: "zmina rules", Task: a.Task, Project: a.Project,
		Title: title,
		Text: fmt.Sprintf("%s (%s) decided by %s, who %s. %s Your answer is the one the rule is measured by.", a.ID,
			txt.Clip(oneLine(a.Text), 160), txt.Dash(decider), did, question),
		Rec: rec, Rule: &rr}
}

// ruleBeat is the ticker's step of the rules: with no model and no wait, it spawns a pass (zmina _rules) when the crew file sets
// a kind of rules and a typed ask waits for its facts, or a rule's take stopped before its end. The pass runs on its own: the merge and make verify it runs take minutes.
func (a *app) ruleBeat() {
	var (
		c   *crew.Crew
		due bool
	)

	if a.readState(func(s *shift.Shift) error {
		c = s.Crew
		if !s.State.Stopped.IsZero() || c.IsRetired() {
			return nil
		}

		// A take that stopped before its end is ended by a pass, whatever the crew file says now.
		due = len(rulework.ReadRulesJournal(c).OpenIntents()) > 0 || len(c.Rules.Set()) > 0 && len(rulework.RulePending(c)) > 0

		return nil
	}) != nil || !due {
		return
	}

	unlock, err := tryLockFile(c.Layout().RulesLock())
	if err != nil {
		return
	}

	unlock()

	spawn := a.spawn
	if spawn == nil {
		spawn = spawnDetached
	}

	if err := spawn([]string{"--crew", c.Path, "_rules"}); err != nil {
		a.printTick([]string{"rules: no pass started: " + err.Error()})
	}
}

// rulesCommand is one pass that gathers the facts of the typed asks waiting for them, as the ticker spawns it.
func (a *app) rulesCommand() *cobra.Command {
	return &cobra.Command{
		Use:    "_rules",
		Short:  "Gather the facts of the typed asks and keep each rule's verdict (the ticker starts it)",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			ctx, stop := signalContext(checkSignals...)
			lines, err := a.rulesPass(ctx)
			sig := stop()

			a.printTick(lines)

			if sig != nil {
				raise(sig)
			}

			return err
		},
	}
}

// rulesPass ends, under the rules' lock, every take that stopped before its end, then gathers every typed ask that waits for its
// facts, one at a time.
func (a *app) rulesPass(ctx context.Context) ([]string, error) {
	c, err := crew.Load(a.crewPath())
	if err != nil {
		return nil, err
	}

	unlock, err := tryLockFile(c.Layout().RulesLock())
	if err != nil {
		return nil, nil //nolint:nilerr // busy: the pass that runs gathers them
	}

	defer unlock()

	env := a.ruleEnv(c)

	var lines []string

	// First the takes that stopped before their end: each is ended by what is there, before any ask is gathered.
	if err := a.withState(func(s *shift.Shift) error {
		done, err := ruleRecover(ctx, s, env)
		lines = append(lines, done...)

		return err
	}); err != nil {
		lines = append(lines, "rules: a stopped take was not ended: "+err.Error())
	}

	for _, id := range rulework.RulePending(c) {
		if ctx.Err() != nil {
			break
		}

		line, err := a.gatherRule(ctx, c, env, id)
		if err != nil {
			lines = append(lines, "rules "+id+": "+err.Error())

			continue
		}

		if line != "" {
			lines = append(lines, line)
		}
	}

	return lines, nil
}

// ruleEnv is git and make as the rules run them: the merge loop's (nil ruleEnvFor: this machine's), git on the objects alone. The
// gate's done_check is told so too (GIT_NO_REPLACE_OBJECTS=1): a git it runs reads the objects as the rule's own git does.
func (a *app) ruleEnv(c *crew.Crew) loop.Env {
	var env loop.Env = newLoopEnv(c, append(tmux.CleanEnv(os.Environ(), c.DropEnv), "GIT_NO_REPLACE_OBJECTS=1"))
	if a.ruleEnvFor != nil {
		env = a.ruleEnvFor(c)
	}

	if dc, ok := env.(rulework.DoneChecker); ok {
		return struct {
			rulework.NoReplace
			rulework.DoneChecker
		}{rulework.NoReplace{Env: env}, dc}
	}

	return rulework.NoReplace{Env: env}
}

// errNotTyped is an ask that has no rule waiting for its facts any more: another pass gathered them, or its kind is off now, or the
// crew stopped.
var errNotTyped = errors.New("not waiting for its facts")

// gatherRule gathers the facts of one typed ask, runs its rule and keeps the verdict on the ask, compared with the answer when
// the ask was answered meanwhile. Facts it cannot gather stay unset, and an unset fact never holds.
func (a *app) gatherRule(ctx context.Context, c *crew.Crew, env loop.Env, id string) (string, error) {
	var (
		f    rule.AcceptFacts
		bf   rule.BatchFacts
		bl   *rulework.BatchLedger
		sf   rule.SeatFacts
		cf   rule.CriteriaFacts
		chk  *criteria.Check
		pids []int
		t    task.Task
		kind string
		now  time.Time
		held asks.Ask
		gate rulework.AcceptGate
		// acts: an item the rule acts on if it says yes: on as asked and as the crew reads it now, still open.
		acts bool
	)

	err := a.readState(func(s *shift.Shift) error {
		ask, err := askStore(s.Crew).Get(id)
		if err != nil {
			return err
		}

		if ask.Rule == nil || ask.Rule.Gathered() {
			return errNotTyped
		}

		// The crew file as it is now (read fresh, the state read without its lock): a kind set off since the pass began, or a crew
		// stopped or retired, gathers nothing (no checker, no gate, no peer read) and keeps no verdict. An off set while the facts
		// are gathered is read again under the lock, before the verdict is kept.
		if s.Crew.Rules.Mode(ask.Rule.Kind) == crew.RuleOff || !s.State.Stopped.IsZero() || s.Crew.IsRetired() {
			return errNotTyped
		}

		kind, held, now = ask.Rule.Kind, ask, s.Now()
		acts = ask.Open() && ask.Rule.Mode == asks.RuleOn && rulework.ReadRule(s.Crew, kind).Mode == crew.RuleOn
		f.Decide, f.Security = ask.Class == asks.Decide, ask.Security
		sf.Decide, sf.Security = f.Decide, f.Security

		if kind != rule.KindAccept && kind != rule.KindSeat {
			return nil
		}

		tasks, badTasks, err := taskStore(s.Crew).ScanFiles()
		if err != nil {
			return err
		}

		if r := ask.Rule; kind == rule.KindAccept && r.Branch != "" {
			items, badAsks, err := s.Asks.Scan()
			if err != nil {
				return err
			}

			repo := ""
			if r.Snapshot != nil {
				repo = r.Snapshot.Repo
			}

			l := readBatchLedger(s.Crew, repo, r.Branch, tasks, items, rulework.UnreadableLedger(badTasks, badAsks))
			bl = &l

			return nil
		}

		i := slices.IndexFunc(tasks, func(x task.Task) bool { return x.ID == ask.Task })

		if kind == rule.KindAccept {
			// A file that did not load may be the task, a later review or a decided item of its author: the rule is told.
			items, badAsks, err := s.Asks.Scan()
			if err != nil {
				return err
			}

			if f.Unreadable = rulework.UnreadableLedger(badTasks, badAsks); i >= 0 {
				t = tasks[i]
				acceptLedgerFacts(&f, s.Crew, t, tasks, items)
			}

			return nil
		}

		if i >= 0 {
			t = tasks[i]
			pids = rulework.SeatLedgerFacts(&sf, s, t)
		}

		return nil
	})

	switch {
	case errors.Is(err, errNotTyped):
		return "", nil
	case err != nil:
		return "", err
	}

	var v rule.Verdict

	switch {
	case rulework.MeaningKind(kind):
		cf, chk = a.criteriaGather(ctx, c, held, now)
		v = rule.Criteria(kind, cf)
	case kind == rule.KindAccept && bl != nil:
		bf = batchFacts(ctx, c, env, *held.Rule, *bl)
		bf.Decide, bf.Security = f.Decide, f.Security
		v = rule.AcceptBatch(bf)
	case kind == rule.KindAccept:
		// No gate runs on a ledger read in part: the rule says owner on it whatever git says. An item the rule takes gates on main
		// as it is now, the merge the take makes; one it only judges keeps the base it was filed on.
		if t.ID != "" && len(f.Unreadable) == 0 {
			gate = rulework.AcceptGitFacts(ctx, &f, c, env, t, held.Rule.Base, acts)
		}

		v = rule.Accept(f)
	case kind == rule.KindCrewSync:
		v = rule.CrewSync(a.crewSyncFacts(ctx, c, held))
	case kind == rule.KindSeat:
		if t.ID != "" {
			rulework.SeatHostFacts(&sf, c, a.hostForRules(), pids, now)
		}

		v = rule.Seat(sf)
	default:
		v = rule.Verdict{Kind: kind, Version: 1, Answer: rule.Owner, Facts: []rule.Fact{{Name: "kind", Want: "a kind this build gathers",
			Got: kind}}}
	}

	if ctx.Err() != nil {
		return "", ctx.Err()
	}

	var (
		line  string
		taken bool
		push  *actionRun
	)

	err = a.withState(func(s *shift.Shift) error {
		ask, err := askStore(s.Crew).Get(id)
		if err != nil {
			return err
		}

		if ask.Rule == nil || ask.Rule.Gathered() {
			return nil
		}

		// Set off while its facts were gathered (a checker run is minutes): the ask is an ordinary one now, no verdict kept.
		if rulework.ReadRule(s.Crew, kind).File == crew.RuleOff {
			s.Log(ask.Role, "rule", ask.Task, fmt.Sprintf("%s · %s is off now: its facts gathered, no verdict kept", ask.ID, kind))

			return nil
		}

		rulework.KeepVerdict(ask.Rule, v, s.Now())

		if chk != nil {
			ask.Rule.Check = chk.N
		}

		// Asked while the kind was on, and on no more (the owner set it otherwise, or his redo demoted it): shadow, as asked now.
		if ask.Rule.Mode == asks.RuleOn && rulework.ReadRule(s.Crew, kind).Mode != crew.RuleOn {
			ask.Rule.Mode = asks.RuleShadow
		}

		ask.Settle()

		if err := askStore(s.Crew).Put(ask); err != nil {
			return err
		}

		if ask.Rule.Mode != asks.RuleOn {
			// What the rule said stays out of the log until the ask is answered: the log is one of the owner's views.
			s.Log(ask.Role, "rule", ask.Task, fmt.Sprintf("%s · %s ran on %d facts, its verdict kept until answered", ask.ID,
				v.By(), len(v.Facts)))

			return ruleSettled(s, ask, ownerDecided(ask))
		}

		s.Log(ask.Role, "rule", ask.Task, fmt.Sprintf("%s · %s ran on %d facts: %s", ask.ID, v.By(), len(v.Facts), v.Answer))

		// On: a yes takes it while the ask still waits; an owner verdict leaves it to whoever decides it today, shown.
		if !ask.Open() || v.Answer != rule.Yes {
			return nil
		}

		var why string

		switch {
		case rulework.MeaningKind(kind):
			why, err = takeCriteria(s, ask, chk, a.ruleStop)
		case bl != nil:
			why = "a batch goes into local main by its lander's merge, never by the rule"
		case kind == rule.KindAccept:
			why, err = a.takeAccept(ctx, s, env, ask, f, gate)
		case kind == rule.KindCrewSync:
			// Closed by the rule here; the push runs once, outside the lock, below.
			push, why, err = a.crewSyncTake(s, ask)
		case kind == rule.KindSeat:
			why, err = takeSeat(s, ask, sf, a.ruleStop)
		default:
			why = "this build takes no action of " + kind
		}

		if err != nil || why == "" {
			taken = err == nil

			return err
		}

		s.Log(ask.Role, "rule-not-taken", ask.Task, fmt.Sprintf("%s · %s said yes, nothing taken: %s; it waits for its answer as any ask",
			ask.ID, v.By(), why))

		return nil
	})

	if err == nil && push != nil {
		// The one try, outside the lock, as the owner's yes runs it.
		result, _ := a.actionPush(ctx, push)

		err = a.withState(func(s *shift.Shift) error { return crewSyncTaken(s, push, result) })
		line = "rules " + id + ": " + v.By() + " ran the push: " + result

		return line, err
	}

	switch {
	case err != nil:
	case taken && kind == rule.KindAccept:
		line = "rules " + id + ": " + v.By() + " took it into local main"
	case taken && rulework.MeaningKind(kind):
		line = "rules " + id + ": " + v.By() + " accepted the draft"
	case taken:
		line = "rules " + id + ": " + v.By() + " took it"
	default:
		line = "rules " + id + ": " + v.By() + " ran"
	}

	return line, err
}

// acceptLedgerFacts are the accept rule's facts zmina keeps itself: the task's state and author, its last review, auto_review's
// rounds, who set its criteria and check, the check that closed it, and the author's decided items still open on it.
func acceptLedgerFacts(f *rule.AcceptFacts, c *crew.Crew, t task.Task, tasks []task.Task, items []asks.Ask) {
	f.Status, f.Author = string(t.State), t.Role
	f.Worktree = t.Worktree != ""
	f.MaxRounds = c.AutoReview.Rounds

	// Who closed the work and who closed its review, not only whom each was given to: a role with no lead may close another's
	// task, so the author could close its own review with an accept.
	if cl := t.Closed; cl != nil && !rulework.OwnerOrZmina(cl.By) {
		f.Closer = cl.By
	}

	if rev, ok := rulework.LastReviewOf(t.ID, tasks); ok {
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
