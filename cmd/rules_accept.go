package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/criteria"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
)

// Decisions by rules, in shadow (see Rules in the skill reference). A role asks a typed question (zmina todo add --rule accept --task T-n);
// the ask goes to whoever decides it today, as any ask does (the owner, or the asker's lead). The ticker gathers the facts
// itself, never from the role's words, and keeps the rule's verdict on the ask, out of every view until the ask is answered;
// the answer is then compared with it (asks.Rule.Agreed, event rule-shadow). A kind on by the owner's hand acts instead (rules_on.go):
// accept's yes merges into local main as the merge loop does; nothing is pushed or installed by a rule.

// ruleBeat is the ticker's step of the rules: with no model and no wait, it spawns a pass (zmina _rules) when the crew file sets
// a kind of rules and a typed ask waits for its facts, or a rule's take stopped before its end. The pass runs on its own: the merge and make verify it runs take minutes.
func (a *app) ruleBeat() {
	var (
		c   *crew.Crew
		due bool
	)

	if a.ReadState(func(s *shift.Shift) error {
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

	spawn := a.Spawn
	if spawn == nil {
		spawn = cli.SpawnDetached
	}

	if err := spawn([]string{"--crew", c.Path, "_rules"}); err != nil {
		a.PrintTick([]string{"rules: no pass started: " + err.Error()})
	}
}

func init() { register(groupSetup, (*app).rulesCommand) }

// rulesCommand is one pass that gathers the facts of the typed asks waiting for them, as the ticker spawns it.
func (a *app) rulesCommand() *cobra.Command {
	return &cobra.Command{
		Use:    "_rules",
		Short:  "Gather the facts of the typed asks and keep each rule's verdict (the ticker starts it)",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			ctx, stop := signalContext(cli.CheckSignals...)
			lines, err := a.rulesPass(ctx)
			sig := stop()

			a.PrintTick(lines)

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
	c, err := crew.Load(a.CrewPath())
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
	if err := a.WithState(func(s *shift.Shift) error {
		done, err := rulework.RuleRecover(ctx, s, env)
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

	err := a.ReadState(func(s *shift.Shift) error {
		ask, err := cli.AskStore(s.Crew).Get(id)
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

		tasks, badTasks, err := cli.TaskStore(s.Crew).ScanFiles()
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

			l := rulework.ReadBatchLedger(s.Crew, repo, r.Branch, tasks, items, rulework.UnreadableLedger(badTasks, badAsks))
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
				rulework.AcceptLedgerFacts(&f, s.Crew, t, tasks, items)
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
		bf = rulework.BatchFacts(ctx, c, env, *held.Rule, *bl)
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

	err = a.WithState(func(s *shift.Shift) error {
		ask, err := cli.AskStore(s.Crew).Get(id)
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

		if err := cli.AskStore(s.Crew).Put(ask); err != nil {
			return err
		}

		if ask.Rule.Mode != asks.RuleOn {
			// What the rule said stays out of the log until the ask is answered: the log is one of the owner's views.
			s.Log(ask.Role, "rule", ask.Task, fmt.Sprintf("%s · %s ran on %d facts, its verdict kept until answered", ask.ID,
				v.By(), len(v.Facts)))

			return rulework.RuleSettled(s, ask, rulework.OwnerDecided(ask))
		}

		s.Log(ask.Role, "rule", ask.Task, fmt.Sprintf("%s · %s ran on %d facts: %s", ask.ID, v.By(), len(v.Facts), v.Answer))

		// On: a yes takes it while the ask still waits; an owner verdict leaves it to whoever decides it today, shown.
		if !ask.Open() || v.Answer != rule.Yes {
			return nil
		}

		var why string

		switch {
		case rulework.MeaningKind(kind):
			why, err = rulework.TakeCriteria(s, ask, chk, a.ruleStop)
		case bl != nil:
			why = "a batch goes into local main by its lander's merge, never by the rule"
		case kind == rule.KindAccept:
			why, err = a.takeAccept(ctx, s, env, ask, f, gate)
		case kind == rule.KindCrewSync:
			// Closed by the rule here; the push runs once, outside the lock, below.
			push, why, err = a.crewSyncTake(s, ask)
		case kind == rule.KindSeat:
			why, err = rulework.TakeSeat(s, ask, sf, a.ruleStop)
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

		err = a.WithState(func(s *shift.Shift) error { return crewSyncTaken(s, push, result) })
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
