package cmd

import (
	"context"
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
)

// ruleStop is the test's stop of a take at step (ruleFault); nil when no test stops it.
func (a *app) ruleStop(step string) error {
	if a.ruleFault == nil {
		return nil
	}

	return a.ruleFault(step)
}

// ruleClosed is the ask a rule took, closed by it: closed now when it is still open.
func ruleClosed(s *shift.Shift, id string) (asks.Ask, error) {
	store := askStore(s.Crew)

	a, err := store.Get(id)
	if err != nil || !a.Open() || a.Rule == nil {
		return a, err
	}

	return store.CloseBy(id, asks.Yes, "", rulework.RuleVersion(a.Rule), s.Now())
}

// ruleRecordedOnce is ruleRecorded, unless the owner's item that records the take is there already.
func ruleRecordedOnce(s *shift.Shift, closed asks.Ask, tk rulework.RuleTake) error {
	items, _, err := s.Asks.Scan()
	if err != nil {
		return err
	}

	for _, it := range items {
		if rulework.RuleRedoable(it) && it.Rule.Of == closed.ID {
			return nil
		}
	}

	return ruleRecorded(s, closed, tk)
}

// ruleRecover ends every take that stopped between its intent and its end: the effect read where it lives (main, the crew file,
// the ask), the record completed when it is there, not-taken when it is not. A take whose effect cannot be read now stays open
// for the next pass. It says what it did, a line a take. The caller holds the state lock.
func ruleRecover(ctx context.Context, s *shift.Shift, env loop.Env) ([]string, error) {
	var lines []string

	for _, e := range rulework.ReadRulesJournal(s.Crew).OpenIntents() {
		done, why, err := ruleRecoverOne(ctx, s, env, e)
		if err != nil {
			return lines, fmt.Errorf("%s: %w", e.Item, err)
		}

		switch {
		case done:
			if err := rulework.RuleEnd(s, e.Kind, e.Item, rulework.RuleTaken, "recovered"); err != nil {
				return lines, err
			}

			s.Log("zmina", "rule-recovered", "", fmt.Sprintf("%s · %s: its take stopped before its record; the record is whole now",
				e.Item, e.By))
			lines = append(lines, "rules "+e.Item+": the take of "+e.By+" was done, its record is whole now")
		case why != "":
			if err := rulework.RuleEnd(s, e.Kind, e.Item, rulework.RuleNotTaken, why); err != nil {
				return lines, err
			}

			s.Log("zmina", "rule-not-taken", "", fmt.Sprintf("%s · %s said yes, nothing taken: %s; it waits for its answer as any ask",
				e.Item, e.By, why))
			lines = append(lines, "rules "+e.Item+": the take of "+e.By+" was not done: "+why)
		}
	}

	return lines, nil
}

// ruleRecoverOne reads whether e's effect is there: done when it is and the record is whole now; why when it is not; neither when
// it cannot be told now.
func ruleRecoverOne(ctx context.Context, s *shift.Shift, env loop.Env, e rulework.RulesEntry) (bool, string, error) {
	ask, err := askStore(s.Crew).Get(e.Item)
	if err != nil {
		return false, "the ask does not read: " + err.Error(), nil
	}

	if ask.Rule == nil {
		return false, "the ask has no rule", nil
	}

	switch {
	case e.Kind == rule.KindAccept:
		if e.Repo == "" || e.Merge == "" {
			return false, "the intent names no merge", nil
		}

		if _, err := env.Git(ctx, e.Repo, "rev-parse", "--verify", loop.Main); err != nil {
			return false, "", nil //nolint:nilerr // main does not read now: told on a later pass
		}

		if _, err := env.Git(ctx, e.Repo, "merge-base", "--is-ancestor", e.Merge, loop.Main); err != nil {
			return false, "main never reached the merge", nil //nolint:nilerr // not in main: not taken
		}

		return true, "", acceptRecorded(s, ask, rulework.AcceptGate{Repo: e.Repo, Base: e.Base, Merge: e.Merge, Head: e.Head})
	case e.Kind == rule.KindSeat:
		if r, ok := s.Crew.Roles[e.Role]; !ok || r.Instances != e.To {
			return false, fmt.Sprintf("%s's instances are not %d", e.Role, e.To), nil
		}

		// The number is the rule's only when the rule's own edit wrote it: one a person set meanwhile is his, never taken back.
		if !rulework.SeatSetByRule(s.Crew, e, rulework.RuleVersion(ask.Rule)) {
			return false, fmt.Sprintf("%s's instances: %d was not written by %s for %s", e.Role, e.To, rulework.RuleVersion(ask.Rule), e.Item), nil
		}

		return true, "", seatRecorded(s, ask, e.Role, e.From, e.To)
	case rulework.MeaningKind(e.Kind):
		if ask.Open() || ask.ClosedBy != rulework.RuleVersion(ask.Rule) {
			return false, "the ask was not closed by the rule", nil
		}

		ch, err := rulework.CriteriaCheckOf(s, ask)
		if err != nil {
			return false, "", err
		}

		if ch == nil {
			return false, "its check does not read", nil
		}

		return true, "", criteriaRecorded(s, ask, ch, e.N)
	case e.Kind == rule.KindCrewSync:
		return crewSyncRecover(s, ask)
	}

	return false, "this build takes no action of " + e.Kind, nil
}

// crewSyncRecover reads a crew push the rule began: open, it never closed, so no push was sent; closed and pushed, its record is
// completed; closed with its result never written back, it is not sent again: the owner is told it may have gone.
func crewSyncRecover(s *shift.Shift, ask asks.Ask) (bool, string, error) {
	if ask.Open() {
		return false, "the ask was never closed: no push was sent", nil
	}

	act := ask.Action
	if act == nil {
		return false, "the ask holds no push", nil
	}

	switch result := act.Result; {
	case result == actionPushing:
		result = "result unknown: the pass stopped before the push's result came back; it is not sent again"
		act.Result, ask.Answer = result, result

		if err := askStore(s.Crew).Put(ask); err != nil {
			return false, "", err
		}

		s.Log("zmina", "crew-push", ask.Task, ask.ID+" "+result)

		tk := crewSyncRecord(*act, result)
		tk.Title = "A crew push to " + act.Node + " by rule: whether it went is unknown"
		tk.Did = fmt.Sprintf("Began pushing this crew's file (%s) to %s (%s to replace %s); the pass stopped before its result came "+
			"back", act.Crew, act.Node, txt.Short12(act.Source), txt.Short12(act.Target))
		tk.Why = "zmina crew pull " + act.Node + " shows whether it went; it is not sent again"

		return true, "", ruleRecordedOnce(s, ask, tk)
	case strings.HasPrefix(result, "pushed"):
		return true, "", ruleRecordedOnce(s, ask, crewSyncRecord(*act, result))
	default:
		return false, "the push " + result, nil
	}
}

// acceptRecorded is the trail of the accept rule's merge, each part written when it is not there yet: the task's loop record, the
// ask closed by the rule, the owner's item. The caller holds the state lock.
func acceptRecorded(s *shift.Shift, ask asks.Ask, g rulework.AcceptGate) error {
	t, err := taskStore(s.Crew).Get(ask.Task)
	if err != nil {
		return err
	}

	merged := fmt.Sprintf("main %s -> %s", txt.ShortSHA(g.Base), txt.ShortSHA(g.Merge))

	if t.Loop == nil || t.Loop.Merge != g.Merge {
		at := s.Now()
		t.Loop = &task.Loop{Head: g.Head, Gate: task.GateGreen, GateAt: at, Merge: g.Merge, Merged: at}

		if err := s.Tasks.Put(t); err != nil {
			return err
		}

		s.Log(t.Role, "loop-merged", t.ID, merged+" (the crew's done_check green on the merge, "+rulework.RuleVersion(ask.Rule)+")")
	}

	closed, err := ruleClosed(s, ask.ID)
	if err != nil {
		return err
	}

	return ruleRecordedOnce(s, closed, rulework.RuleTake{
		Title: "Took " + t.ID + " into local main by rule",
		Did:   fmt.Sprintf("Took %s's reviewed work into local main (%s)", t.ID, merged),
		Why:   "nothing pushed or installed",
		Short: fmt.Sprintf("%s merged into local main (%s)", t.ID, merged),
		Told:  fmt.Sprintf("%s's reviewed work is in local main (%s). Nothing was pushed or installed.", t.ID, merged),
	})
}
