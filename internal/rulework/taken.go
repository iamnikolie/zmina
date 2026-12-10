package rulework

import (
	"fmt"
	"slices"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/todoflow"
	"github.com/iamnikolie/zmina/internal/txt"
)

// RuleDemote writes the demotion the owner's answer in words to an item a rule took makes, by is who answers: before the item closes,
// so a close that fails or stops halfway leaves the kind demoted, never the answer kept without its demotion. Nothing when the kind
// is demoted already. The caller holds the state lock.
func RuleDemote(s *shift.Shift, item asks.Ask, by, words string) error {
	if !RuleRedoable(item) {
		return nil
	}

	// A journal that does not read demotes every kind already, and is not written over.
	j := ReadRulesJournal(s.Crew)
	if _, ok := j.Demoted(item.Rule.Kind); ok {
		return nil
	}

	return j.Add(s.Crew, RulesEntry{Kind: item.Rule.Kind, What: RuleDemoted, At: s.Now(), Item: item.ID, By: by,
		Why: txt.Clip(oneLine(words), 200)})
}

// RuleRedone is the owner's redo of an item a rule took, or his answer in words to a sample of a draft a rule accepted (a look,
// criteria:<kind>), once the item is closed: the kind is demoted to shadow (RuleDemote wrote it before the close; written here
// too when it is not there), and the item keeps that its rule's yes was wrong. It says what to add to the dispatcher's note, ""
// when the item is no such one. The caller holds the state lock.
func RuleRedone(s *shift.Shift, item asks.Ask, words string) (string, error) {
	if !RuleRedoable(item) || item.State != asks.Answered {
		return "", nil
	}

	r := item.Rule

	if err := RuleDemote(s, item, item.ClosedBy, words); err != nil {
		return "", err
	}

	r.Agreed = asks.RuleFalseYes
	if err := (&asks.Store{Dir: s.Crew.Layout().Asks(), Rename: s.Crew.Canonical}).Put(item); err != nil {
		return "", err
	}

	s.Log("zmina", "rule-demoted", item.Task, fmt.Sprintf("%s · %s redone: %s is shadow until zmina rules resume %s", item.ID,
		RuleVersion(r), r.Kind, r.Kind))

	return "; rules: " + r.Kind + " is shadow again until the owner runs zmina rules resume " + r.Kind, nil
}

// ruleRecorded is the trail of an ask its rule closed with a yes and took: a decided item for the owner's digest (his redo of it
// demotes the kind), the event, the dispatcher's note and a line to the role that asked. The caller holds the state lock.
func ruleRecorded(s *shift.Shift, closed asks.Ask, tk RuleTake) error {
	by := RuleVersion(closed.Rule)

	rr := *closed.Rule
	rr.Of, rr.Look, rr.Agreed, rr.Facts = closed.ID, "", "", slices.Clone(closed.Rule.Facts)

	add := asks.Ask{Kind: asks.Decided, Role: "zmina", By: by, Task: closed.Task, Project: closed.Project,
		Title:  tk.Title,
		Text:   fmt.Sprintf("%s, %s answering %s", tk.Did, by, closed.ID),
		Reason: fmt.Sprintf("every fact of %s held (%d facts); %s. Redo it to say it was wrong: the kind goes back to shadow", by, len(rr.Facts), tk.Why),
		Rule:   &rr}

	where := "for the owner's digest"

	if tk.Sample {
		rr.Sample = true
		add.Kind, add.Class, add.Text, add.Rec = asks.Decision, tk.Class, tk.Full, "fine"
		add.Reason = fmt.Sprintf("every fact of %s held (%d facts); %s. Answer in words to say it was wrong: the kind goes back to "+
			"shadow", by, len(rr.Facts), tk.Why)

		where = "a sample for the owner"
		if tk.Class == asks.Decide {
			where += ", at once"
		}
	}

	item, err := s.Asks.Add(add, s.Now())
	if err != nil {
		return err
	}

	s.Log("zmina", "rule-taken", closed.Task, fmt.Sprintf("%s · closed by %s: %s; %s %s", closed.ID, by, tk.Short, item.ID, where))

	if asker := todoflow.AskerOf(s, closed, "zmina"); asker != "" && todoflow.AskerUp(s, asker) {
		todoflow.QueueAsker(s, asker, closed, fmt.Sprintf("[zmina] Your %s («%s») was taken by %s: %s It is recorded in the ledger (zmina log).",
			closed.ID, todoflow.Quoted(closed.Text, todoflow.TurnHeadMax), by, tk.Told))
	}

	_, err = s.Note("zmina", fmt.Sprintf("%s · taken by %s: %s; %s records it for the owner", closed.ID, by, tk.Short, item.ID), false)

	return err
}

// ruleClosed is the ask a rule took, closed by it: closed now when it is still open.
func ruleClosed(s *shift.Shift, id string) (asks.Ask, error) {
	store := &asks.Store{Dir: s.Crew.Layout().Asks(), Rename: s.Crew.Canonical}

	a, err := store.Get(id)
	if err != nil || !a.Open() || a.Rule == nil {
		return a, err
	}

	return store.CloseBy(id, asks.Yes, "", RuleVersion(a.Rule), s.Now())
}

// RuleRecordedOnce is ruleRecorded, unless the owner's item that records the take is there already.
func RuleRecordedOnce(s *shift.Shift, closed asks.Ask, tk RuleTake) error {
	items, _, err := s.Asks.Scan()
	if err != nil {
		return err
	}

	for _, it := range items {
		if RuleRedoable(it) && it.Rule.Of == closed.ID {
			return nil
		}
	}

	return ruleRecorded(s, closed, tk)
}

// AcceptRecorded is the trail of the accept rule's merge, each part written when it is not there yet: the task's loop record, the
// ask closed by the rule, the owner's item. The caller holds the state lock.
func AcceptRecorded(s *shift.Shift, ask asks.Ask, g AcceptGate) error {
	t, err := (&task.Store{Dir: s.Crew.Layout().Tasks(), Rename: s.Crew.Canonical}).Get(ask.Task)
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

		s.Log(t.Role, "loop-merged", t.ID, merged+" (the crew's done_check green on the merge, "+RuleVersion(ask.Rule)+")")
	}

	closed, err := ruleClosed(s, ask.ID)
	if err != nil {
		return err
	}

	return RuleRecordedOnce(s, closed, RuleTake{
		Title: "Took " + t.ID + " into local main by rule",
		Did:   fmt.Sprintf("Took %s's reviewed work into local main (%s)", t.ID, merged),
		Why:   "nothing pushed or installed",
		Short: fmt.Sprintf("%s merged into local main (%s)", t.ID, merged),
		Told:  fmt.Sprintf("%s's reviewed work is in local main (%s). Nothing was pushed or installed.", t.ID, merged),
	})
}

// CrewSyncRecord is how a crew push the rule ran is told to the owner.
func CrewSyncRecord(act asks.Action, result string) RuleTake {
	return RuleTake{
		Title: "Pushed the crew file to " + act.Node + " by rule",
		Did:   fmt.Sprintf("Pushed this crew's file (%s) to %s: %s replaced by %s", act.Crew, act.Node, txt.Short12(act.Target), txt.Short12(act.Source)),
		Why: "signed with owner.key for the diff the rule checked; to undo, push " + act.Node + "'s file before (" + txt.Short12(act.Target) +
			") from zmina crew history",
		Short: fmt.Sprintf("crew push %s: %s", act.Node, result),
		Told:  fmt.Sprintf("this crew's file is on %s (%s).", act.Node, result),
	}
}
