package cmd

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/criteria"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/todoflow"
)

// Decisions by rules, in shadow (see Rules in the skill reference). A role asks a typed question (zmina todo add --rule accept --task T-n);
// the ask goes to whoever decides it today, as any ask does (the owner, or the asker's lead). The ticker gathers the facts
// itself, never from the role's words, and keeps the rule's verdict on the ask, out of every view until the ask is answered;
// the answer is then compared with it (asks.Rule.Agreed, event rule-shadow). A kind on by the owner's hand acts instead (rules_on.go):
// accept's yes merges into local main as the merge loop does; nothing is pushed or installed by a rule.

// ruleKindsGathered are the kinds whose facts this build gathers: the rest are refused by todo add --rule.
var ruleKindsGathered = []string{rule.KindAccept, rule.KindCrewSync, rule.KindSeat}

// ruleAsk is what todo add --rule <kind> (and todo decided --rule <kind>, ask.Kind decided) makes of an ask before it is added:
// its default words and recommendation, and its rule in the mode the crew file gives the kind. It says what to tell the asker when
// the kind does not run (off: an ordinary ask). accept is about the task's reviewed work; seat about one more instance of the
// task's role, which must have instances:; criteria:<kind> about the draft at draft (its task optional).
func ruleAsk(c *crew.Crew, kind string, ask *asks.Ask, noText bool, draft string) (string, error) {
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

	switch r := readRule(c, kind); {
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

	t, err := taskStore(c).Get(ask.Task)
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

// ruleWords is a typed ask's verdict as a card says it, "accept v1: owner (review, verify) · agree"; empty while it may not be
// shown (a shadow ask still open) or before the rule ran.
func ruleWords(a asks.Ask) string {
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
		r.Answer, dash(a.ClosedBy), dash(answered), r.Agreed))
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

// verdictWait is how long a role's typed accept take stays off the owner's list waiting for the rule's verdict: a pass waits one
// done_check run (30m) and the machine's test turn (1h at most). Past it with no verdict (the pass could not run, or failed) the
// item shows as any decided item, for what is left of its week.
const verdictWait = 24 * time.Hour

// shadowHidden reports whether a decided item is kept off the owner's list (todo ls, its JSON, the page, what plugins and pushes
// read of it): a role's take recorded with --rule accept, while the crew file does not set accept off, that the rule agreed with or
// has not judged yet (verdictWait at most). A disagreement shows it, beside its one look; todo ls --all shows them all. A batch
// item (a branch into main) always shows, whatever the verdict: his list is the one place a shadow yes on a merge reaches him.
func shadowHidden(c *crew.Crew, a asks.Ask, now time.Time) bool {
	r := a.Rule
	if a.Kind != asks.Decided || !a.Open() || r == nil || r.Kind != rule.KindAccept || r.Of != "" || r.Branch != "" ||
		c.Rules.Mode(rule.KindAccept) == crew.RuleOff {
		return false
	}

	switch r.Agreed {
	case asks.RuleAgree:
		return true
	case "":
		return !r.Gathered() && now.Sub(a.Created) <= verdictWait
	}

	return false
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
			did = "answered «" + clip(a.Answer, 120) + "»"
		}
	}

	rr := *a.Rule
	rr.Agreed, rr.Look, rr.Of, rr.Facts = "", "", a.ID, slices.Clone(a.Rule.Facts)

	title, question, rec := "Look: "+a.Task+" into local main?", "Should "+a.Task+"'s reviewed work go into local main?",
		"merge it into local main"
	switch {
	case rr.Branch != "":
		// A batch: how many tasks only; which, and the facts that failed, he sees after he answers.
		n := batchMembers(rr.Facts)
		batch := fmt.Sprintf("%s (%d %s)", rr.Branch, n, plural(n, "task", "tasks"))
		title, question = "Look: "+batch+" into local main?", "Should "+batch+" go into local main?"
	case rr.Kind == rule.KindSeat:
		role = dash(role)
		title, question, rec = "Look: one more "+role+" for "+a.Task+"?",
			"Should "+role+" get one more instance for "+a.Task+", queued at a busy one?", "add one instance of "+role
	case meaningKind(rr.Kind):
		k, _ := rule.MeaningOf(rr.Kind)
		title, question, rec = "Look: accept the "+k+" draft?", "Should the "+k+" draft "+dash(rr.Draft)+" be accepted?", "accept it"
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
			clip(oneLine(a.Text), 160), dash(decider), did, question),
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
		due = len(readRulesJournal(c).openIntents()) > 0 || len(c.Rules.Set()) > 0 && len(rulePending(c)) > 0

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

// rulePending is the typed asks of crew c whose facts are not gathered yet and whose kind the crew file does not set off, oldest
// first: an ask of a kind set off waits for the owner as any other, and nothing is gathered or spent for it.
func rulePending(c *crew.Crew) []string {
	items, _, err := askStore(c).Scan()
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

	for _, id := range rulePending(c) {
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

	if dc, ok := env.(doneChecker); ok {
		return struct {
			noReplace
			doneChecker
		}{noReplace{env}, dc}
	}

	return noReplace{env}
}

// noReplace is env whose every git command reads a repository's own objects: git --no-replace-objects, which also passes
// GIT_NO_REPLACE_OBJECTS=1 to what it runs. A replace ref over a commit never changes what a rule reads of it.
type noReplace struct{ loop.Env }

func (e noReplace) Git(ctx context.Context, dir string, args ...string) (string, error) {
	return e.Env.Git(ctx, dir, append([]string{"--no-replace-objects"}, args...)...)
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
		bl   *batchLedger
		sf   rule.SeatFacts
		cf   rule.CriteriaFacts
		chk  *criteria.Check
		pids []int
		t    task.Task
		kind string
		now  time.Time
		held asks.Ask
		gate acceptGate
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
		acts = ask.Open() && ask.Rule.Mode == asks.RuleOn && readRule(s.Crew, kind).Mode == crew.RuleOn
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

			l := readBatchLedger(s.Crew, repo, r.Branch, tasks, items, unreadableLedger(badTasks, badAsks))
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

			if f.Unreadable = unreadableLedger(badTasks, badAsks); i >= 0 {
				t = tasks[i]
				acceptLedgerFacts(&f, s.Crew, t, tasks, items)
			}

			return nil
		}

		if i >= 0 {
			t = tasks[i]
			pids = seatLedgerFacts(&sf, s, t)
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
	case meaningKind(kind):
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
			gate = acceptGitFacts(ctx, &f, c, env, t, held.Rule.Base, acts)
		}

		v = rule.Accept(f)
	case kind == rule.KindCrewSync:
		v = rule.CrewSync(a.crewSyncFacts(ctx, c, held))
	case kind == rule.KindSeat:
		if t.ID != "" {
			seatHostFacts(&sf, c, a.hostForRules(), pids, now)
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
		if readRule(s.Crew, kind).File == crew.RuleOff {
			s.Log(ask.Role, "rule", ask.Task, fmt.Sprintf("%s · %s is off now: its facts gathered, no verdict kept", ask.ID, kind))

			return nil
		}

		keepVerdict(ask.Rule, v, s.Now())

		if chk != nil {
			ask.Rule.Check = chk.N
		}

		// Asked while the kind was on, and on no more (the owner set it otherwise, or his redo demoted it): shadow, as asked now.
		if ask.Rule.Mode == asks.RuleOn && readRule(s.Crew, kind).Mode != crew.RuleOn {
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
		case meaningKind(kind):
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
	case taken && meaningKind(kind):
		line = "rules " + id + ": " + v.By() + " accepted the draft"
	case taken:
		line = "rules " + id + ": " + v.By() + " took it"
	default:
		line = "rules " + id + ": " + v.By() + " ran"
	}

	return line, err
}

// keepVerdict writes the rule's verdict on the ask's rule, when it ran.
func keepVerdict(r *asks.Rule, v rule.Verdict, now time.Time) {
	r.Kind, r.Version, r.Answer, r.At = v.Kind, v.Version, string(v.Answer), now
	r.Facts = make([]asks.Fact, 0, len(v.Facts))

	for _, f := range v.Facts {
		r.Facts = append(r.Facts, asks.Fact{Name: f.Name, Want: f.Want, Got: f.Got, Held: f.Held})
	}
}

// acceptLedgerFacts are the accept rule's facts zmina keeps itself: the task's state and author, its last review, auto_review's
// rounds, who set its criteria and check, the check that closed it, and the author's decided items still open on it.
func acceptLedgerFacts(f *rule.AcceptFacts, c *crew.Crew, t task.Task, tasks []task.Task, items []asks.Ask) {
	f.Status, f.Author = string(t.State), t.Role
	f.Worktree = t.Worktree != ""
	f.MaxRounds = c.AutoReview.Rounds

	// Who closed the work and who closed its review, not only whom each was given to: a role with no lead may close another's
	// task, so the author could close its own review with an accept.
	if cl := t.Closed; cl != nil && !ownerOrZmina(cl.By) {
		f.Closer = cl.By
	}

	if rev, ok := lastReviewOf(t.ID, tasks); ok {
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

// unreadableLedger names each task file (by its file name) and each ask file (by the head of what the scan said of it) that did not
// load, tasks first.
func unreadableLedger(tasks map[string]string, askProblems []string) []string {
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

// ownerOrZmina reports whether by is the owner (his hand, his cockpit) or zmina's own machinery: no seat.
func ownerOrZmina(by string) bool { return by == "" || by == "hand" || by == "ui" || by == "zmina" }

// lastReviewOf is the review task of id in the highest round, as the merge loop takes it.
func lastReviewOf(id string, tasks []task.Task) (task.Task, bool) {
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

// acceptGitFacts are the accept rule's facts from git: the head the task's worktree stands at, the merge loop's gate run on that
// head merged with main (clean, the crew's done_check), and the diff the merge makes against main, with the heading of every Markdown
// section it touches. stored is main as the ask read it when filed: the gate merges onto it, so a pass after the merge still sees the
// work's own changes; "" (an older ask) reads main now, and so does current (an item the rule takes: main moved by another landing
// since the filing would refuse the take, so the gate and its check run on the merge the take makes).
func acceptGitFacts(ctx context.Context, f *rule.AcceptFacts, c *crew.Crew, env loop.Env, t task.Task, stored string,
	current bool) acceptGate {
	git := func(dir string, args ...string) (string, bool) {
		out, err := env.Git(ctx, dir, args...)

		return out, err == nil
	}

	if t.Worktree == "" {
		return acceptGate{}
	}

	head, ok := git(t.Worktree, "rev-parse", "--verify", "HEAD")
	if f.Head = strings.TrimSpace(head); !ok {
		f.Head = ""

		return acceptGate{}
	}

	if t.Repo == "" {
		return acceptGate{}
	}

	repo := crew.ResolvePath(c.Dir, t.Repo)

	base := stored
	if current || base == "" {
		now, ok := git(repo, "rev-parse", "--verify", loop.Main)
		if base = strings.TrimSpace(now); !ok || base == "" {
			return acceptGate{}
		}
	}

	check := acceptCheck(c, env)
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
		return acceptGate{}
	}

	f.Diff = mergeDiff(ctx, env, repo, base, g.Merge)

	ran, _ := crew.DoneCheckWords(c.DoneCheck)
	if check.Run == nil {
		ran = ""
	}

	return acceptGate{Repo: repo, Base: base, Merge: g.Merge, Head: f.Head, Check: ran}
}

// doneChecker runs a crew's done_check in a directory, as closing a task runs it: the loop's env on this machine does.
type doneChecker interface {
	DoneCheck(ctx context.Context, dir string, s donecheck.Spec) (out string, err error)
}

// acceptCheck is the check the accept rule's gate runs on its merge: the crew's own done_check, where the crew sends its checks
// (a server's run, never a make verify of the crew's machine). None, no Run, when the crew has no done_check or env cannot run
// one: the merge is still built for its diff, and the verify fact fails to the owner.
func acceptCheck(c *crew.Crew, env loop.Env) loop.Check {
	s := c.DoneCheck
	if s == nil || s.Off() || strings.TrimSpace(s.Run) == "" {
		return loop.Check{}
	}

	dc, ok := env.(doneChecker)
	if !ok {
		return loop.Check{}
	}

	spec := *s

	return loop.Check{Name: donecheck.Line(spec.Run), Run: func(ctx context.Context, dir string) (string, error) {
		return dc.DoneCheck(ctx, dir, spec)
	}}
}

// meaningKind reports whether kind is read by meaning: criteria:<kind>.
func meaningKind(kind string) bool {
	_, ok := rule.MeaningOf(kind)

	return ok
}
