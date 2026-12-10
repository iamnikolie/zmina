package rulework

import (
	"context"
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
)

// RuleRecover ends every take that stopped between its intent and its end: the effect read where it lives (main, the crew file,
// the ask), the record completed when it is there, not-taken when it is not. A take whose effect cannot be read now stays open
// for the next pass. It says what it did, a line a take. The caller holds the state lock.
func RuleRecover(ctx context.Context, s *shift.Shift, env loop.Env) ([]string, error) {
	var lines []string

	for _, e := range ReadRulesJournal(s.Crew).OpenIntents() {
		done, why, err := ruleRecoverOne(ctx, s, env, e)
		if err != nil {
			return lines, fmt.Errorf("%s: %w", e.Item, err)
		}

		switch {
		case done:
			if err := RuleEnd(s, e.Kind, e.Item, RuleTaken, "recovered"); err != nil {
				return lines, err
			}

			s.Log("zmina", "rule-recovered", "", fmt.Sprintf("%s · %s: its take stopped before its record; the record is whole now",
				e.Item, e.By))
			lines = append(lines, "rules "+e.Item+": the take of "+e.By+" was done, its record is whole now")
		case why != "":
			if err := RuleEnd(s, e.Kind, e.Item, RuleNotTaken, why); err != nil {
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
func ruleRecoverOne(ctx context.Context, s *shift.Shift, env loop.Env, e RulesEntry) (bool, string, error) {
	ask, err := (&asks.Store{Dir: s.Crew.Layout().Asks(), Rename: s.Crew.Canonical}).Get(e.Item)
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

		return true, "", AcceptRecorded(s, ask, AcceptGate{Repo: e.Repo, Base: e.Base, Merge: e.Merge, Head: e.Head})
	case e.Kind == rule.KindSeat:
		if r, ok := s.Crew.Roles[e.Role]; !ok || r.Instances != e.To {
			return false, fmt.Sprintf("%s's instances are not %d", e.Role, e.To), nil
		}

		// The number is the rule's only when the rule's own edit wrote it: one a person set meanwhile is his, never taken back.
		if !SeatSetByRule(s.Crew, e, RuleVersion(ask.Rule)) {
			return false, fmt.Sprintf("%s's instances: %d was not written by %s for %s", e.Role, e.To, RuleVersion(ask.Rule), e.Item), nil
		}

		return true, "", seatRecorded(s, ask, e.Role, e.From, e.To)
	case MeaningKind(e.Kind):
		if ask.Open() || ask.ClosedBy != RuleVersion(ask.Rule) {
			return false, "the ask was not closed by the rule", nil
		}

		ch, err := CriteriaCheckOf(s, ask)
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
	case result == asks.ActionPushing:
		result = "result unknown: the pass stopped before the push's result came back; it is not sent again"
		act.Result, ask.Answer = result, result

		if err := (&asks.Store{Dir: s.Crew.Layout().Asks(), Rename: s.Crew.Canonical}).Put(ask); err != nil {
			return false, "", err
		}

		s.Log("zmina", "crew-push", ask.Task, ask.ID+" "+result)

		tk := CrewSyncRecord(*act, result)
		tk.Title = "A crew push to " + act.Node + " by rule: whether it went is unknown"
		tk.Did = fmt.Sprintf("Began pushing this crew's file (%s) to %s (%s to replace %s); the pass stopped before its result came "+
			"back", act.Crew, act.Node, txt.Short12(act.Source), txt.Short12(act.Target))
		tk.Why = "zmina crew pull " + act.Node + " shows whether it went; it is not sent again"

		return true, "", RuleRecordedOnce(s, ask, tk)
	case strings.HasPrefix(result, "pushed"):
		return true, "", RuleRecordedOnce(s, ask, CrewSyncRecord(*act, result))
	default:
		return false, "the push " + result, nil
	}
}
