package ruling

import (
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/crewpush"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
)

// What the crew-sync and seat rules take on a yes, on (see A kind on in the skill reference). crew-sync: the push the ask holds, run once and
// signed with owner.key, after the same checks the owner's yes through a plugin passes. seat: instances: one up in the crew file
// (its history keeps the file before), and taken back by the same rule once nothing has waited at the role and its newest
// instance has held no task for seatBackAfter, while the kind still reads on.

// crewSyncTake is the crew-sync rule's yes, on, while the ask waits: the checks the owner's yes passes (actionWhy) run again on the
// files as they are now, and only when they all pass is the ask closed by the rule, spent as his yes would be, and the push handed
// back to run once outside the state lock. It says why it took nothing, "" when it hands the push back. The caller holds the state
// lock.
func (a *area) crewSyncTake(s *shift.Shift, ask asks.Ask) (*crewpush.ActionRun, string, error) {
	act := ask.Action
	switch {
	case act == nil || act.Kind != asks.ActionCrewPush:
		return nil, "the ask is no crew push", nil
	case asks.ActionSum(ask.ID, *act) != act.Sum:
		return nil, "the ask does not hold together: its sum is not the one of its action", nil
	}

	set, why := crewpush.ActionWhy(a.App, *act)
	if why != "" {
		return nil, why, nil
	}

	by := rulework.RuleVersion(ask.Rule)
	run := &crewpush.ActionRun{ID: ask.ID, Via: by, Task: ask.Task, Act: *act, Set: set}
	run.Act.Result = asks.ActionPushing

	if err := rulework.RuleIntent(s, ask, rulework.RulesEntry{}); err != nil {
		return nil, "", err
	}

	closed, err := cli.AskStore(s.Crew).CloseBy(ask.ID, asks.Yes, asks.ActionPushing, by, s.Now())
	if err != nil {
		return nil, "", err
	}

	closed.Action = &run.Act
	if err := cli.AskStore(s.Crew).Put(closed); err != nil {
		return nil, "", err
	}

	if err := a.ruleStop("effect"); err != nil {
		return nil, "", err
	}

	s.Log("zmina", "crew-push", ask.Task, fmt.Sprintf("%s yes, %s: %s to %s, source %s, target %s, action %s", ask.ID, by, act.Crew,
		act.Node, txt.Short12(act.Source), txt.Short12(act.Target), txt.Short12(act.Sum)))

	return run, "", nil
}

// crewSyncTaken is the trail of a push the crew-sync rule ran: the result on the ask, the event, and, when it pushed, the decided
// item for the owner's digest; a push refused or failed took nothing, and the dispatcher is told how to ask again. The caller holds
// the state lock.
func crewSyncTaken(s *shift.Shift, run *crewpush.ActionRun, result string) error {
	store := cli.AskStore(s.Crew)

	ask, err := store.Get(run.ID)
	if err != nil {
		return err
	}

	if ask.Action != nil {
		ask.Action.Result = result
	}

	ask.Answer = result
	if err := store.Put(ask); err != nil {
		return err
	}

	act := run.Act
	s.Log("zmina", "crew-push", run.Task, run.ID+" "+result)

	if !strings.HasPrefix(result, "pushed") {
		s.Log("zmina", "rule-not-taken", run.Task, fmt.Sprintf("%s · %s said yes, the push %s", run.ID, run.Via, result))

		if _, err := s.Note("zmina", fmt.Sprintf("%s · crew push %s by %s: %s; a new ask shows the diff as it is now: zmina todo add "+
			"--rule crew-sync --action crew-push %s", run.ID, act.Node, run.Via, result, act.Node), false); err != nil {
			return err
		}

		return rulework.RuleEnd(s, rule.KindCrewSync, run.ID, rulework.RuleNotTaken, "the push "+result)
	}

	if err := rulework.RuleRecordedOnce(s, ask, rulework.CrewSyncRecord(act, result)); err != nil {
		return err
	}

	return rulework.RuleEnd(s, rule.KindCrewSync, run.ID, rulework.RuleTaken, "")
}

// seatBackBeat is the ticker's look at the instances the seat rule added: each still waits until nothing has waited at its role and
// its newest instance has held no task for seatBackAfter, and is then taken back by the rule while the kind reads on, or left as it
// is (and the dispatcher told) when the kind reads otherwise or instances: is no longer what the rule set.
func (a *area) seatBackBeat() {
	due := false

	if a.ReadState(func(s *shift.Shift) error {
		j := rulework.ReadRulesJournal(s.Crew)
		due = !j.Unread && len(j.SeatsOut()) > 0 && s.State.Stopped.IsZero() && !s.Crew.IsRetired()

		return nil
	}) != nil || !due {
		return
	}

	if err := a.WithState(rulework.SeatBackPass); err != nil {
		a.PrintTick([]string{"rules: seat: " + err.Error()})
	}
}
