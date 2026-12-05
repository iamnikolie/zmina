package cmd

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/criteria"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

// A rule's take is kept in rules.json as an intent before its effect and an end once its record is whole: taking (what it is
// about to do, with what the recovery needs to tell whether it was done), then taken or not-taken. A take that stopped between
// the two (a crash, a write that failed) leaves its intent open; the next pass of the rules reads the effect itself, and only
// when it is there completes the record (the ask closed by the rule, the owner's one item, the seat to take back), else ends it
// as not taken. Nothing is ever done again: a push is never sent twice.
const (
	ruleTaking   = "taking"
	ruleTaken    = "taken"
	ruleNotTaken = "not-taken"
)

// ruleJournalAdd appends e to rules.json as it reads now. A journal that does not read is not written over.
func ruleJournalAdd(s *shift.Shift, e rulesEntry) error {
	j := readRulesJournal(s.Crew)
	if j.unread {
		return errors.New("rules.json does not read")
	}

	if e.At.IsZero() {
		e.At = s.Now()
	}

	return j.add(s.Crew, e)
}

// ruleIntent keeps that ask's rule is about to take its action, e holding what tells afterwards whether it did. The caller holds
// the state lock.
func ruleIntent(s *shift.Shift, ask asks.Ask, e rulesEntry) error {
	e.Kind, e.What, e.Item, e.By = ask.Rule.Kind, ruleTaking, ask.ID, ruleVersion(ask.Rule)

	return ruleJournalAdd(s, e)
}

// ruleStop is the test's stop of a take at step (ruleFault); nil when no test stops it.
func (a *app) ruleStop(step string) error {
	if a.ruleFault == nil {
		return nil
	}

	return a.ruleFault(step)
}

// ruleEnd ends the take of item: what is taken or not-taken, why when not. The caller holds the state lock.
func ruleEnd(s *shift.Shift, kind, item, what, why string) error {
	return ruleJournalAdd(s, rulesEntry{Kind: kind, What: what, Item: item, Why: why})
}

// openIntents are the takes whose intent has no end, oldest first.
func (j rulesJournal) openIntents() []rulesEntry {
	if j.unread {
		return nil
	}

	var order []string

	open := map[string]rulesEntry{}

	for _, e := range j.Entries {
		switch e.What {
		case ruleTaking:
			if _, ok := open[e.Item]; !ok {
				order = append(order, e.Item)
			}

			open[e.Item] = e
		case ruleTaken, ruleNotTaken:
			delete(open, e.Item)
		}
	}

	var out []rulesEntry

	for _, item := range order {
		if e, ok := open[item]; ok {
			out = append(out, e)
		}
	}

	return out
}

// ruleClosed is the ask a rule took, closed by it: closed now when it is still open.
func ruleClosed(s *shift.Shift, id string) (asks.Ask, error) {
	store := askStore(s.Crew)

	a, err := store.Get(id)
	if err != nil || !a.Open() || a.Rule == nil {
		return a, err
	}

	return store.CloseBy(id, asks.Yes, "", ruleVersion(a.Rule), s.Now())
}

// ruleRecordedOnce is ruleRecorded, unless the owner's item that records the take is there already.
func ruleRecordedOnce(s *shift.Shift, closed asks.Ask, tk ruleTake) error {
	items, _, err := s.Asks.Scan()
	if err != nil {
		return err
	}

	for _, it := range items {
		if ruleRedoable(it) && it.Rule.Of == closed.ID {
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

	for _, e := range readRulesJournal(s.Crew).openIntents() {
		done, why, err := ruleRecoverOne(ctx, s, env, e)
		if err != nil {
			return lines, fmt.Errorf("%s: %w", e.Item, err)
		}

		switch {
		case done:
			if err := ruleEnd(s, e.Kind, e.Item, ruleTaken, "recovered"); err != nil {
				return lines, err
			}

			s.Log("zmina", "rule-recovered", "", fmt.Sprintf("%s · %s: its take stopped before its record; the record is whole now",
				e.Item, e.By))
			lines = append(lines, "rules "+e.Item+": the take of "+e.By+" was done, its record is whole now")
		case why != "":
			if err := ruleEnd(s, e.Kind, e.Item, ruleNotTaken, why); err != nil {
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
func ruleRecoverOne(ctx context.Context, s *shift.Shift, env loop.Env, e rulesEntry) (bool, string, error) {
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

		return true, "", acceptRecorded(s, ask, acceptGate{Repo: e.Repo, Base: e.Base, Merge: e.Merge, Head: e.Head})
	case e.Kind == rule.KindSeat:
		if r, ok := s.Crew.Roles[e.Role]; !ok || r.Instances != e.To {
			return false, fmt.Sprintf("%s's instances are not %d", e.Role, e.To), nil
		}

		// The number is the rule's only when the rule's own edit wrote it: one a person set meanwhile is his, never taken back.
		if !seatSetByRule(s.Crew, e, ruleVersion(ask.Rule)) {
			return false, fmt.Sprintf("%s's instances: %d was not written by %s for %s", e.Role, e.To, ruleVersion(ask.Rule), e.Item), nil
		}

		return true, "", seatRecorded(s, ask, e.Role, e.From, e.To)
	case meaningKind(e.Kind):
		if ask.Open() || ask.ClosedBy != ruleVersion(ask.Rule) {
			return false, "the ask was not closed by the rule", nil
		}

		ch, err := criteriaCheckOf(s, ask)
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

// seatSetByRule reports whether the crew history's newest change of e's role's instances: is the seat rule's edit for e's ask (by
// zmina, the note seatInstances writes), to e.To. A history that does not read tells nothing, and nothing is the rule's then.
func seatSetByRule(c *crew.Crew, e rulesEntry, by string) bool {
	h := c.History()

	vs, err := h.List()
	if err != nil {
		return false
	}

	at := func(i int) (int, bool) {
		raw, err := h.Bytes(vs[i])
		if err != nil {
			return 0, false
		}

		var top struct {
			Roles map[string]struct {
				Instances int `yaml:"instances"`
			} `yaml:"roles"`
		}

		if yaml.Unmarshal(raw, &top) != nil {
			return 0, false
		}

		return top.Roles[e.Role].Instances, true
	}

	for i := range vs {
		n, ok := at(i)
		if !ok || n != e.To {
			return false
		}

		if i+1 < len(vs) {
			if before, ok := at(i + 1); ok && before == e.To {
				continue
			}
		}

		return vs[i].By == "zmina" && strings.Contains(vs[i].How, fmt.Sprintf("instances=%d (%s, %s)", e.To, by, e.Item))
	}

	return false
}

// criteriaCheckOf is the check the ask's rule read, nil when it is not kept.
func criteriaCheckOf(s *shift.Shift, ask asks.Ask) (*criteria.Check, error) {
	k, _ := rule.MeaningOf(ask.Rule.Kind)

	checks, err := criteriaStoreOf(s.Crew).Checks(k)
	if err != nil {
		return nil, err
	}

	for i := range checks {
		if checks[i].N == ask.Rule.Check {
			return &checks[i], nil
		}
	}

	return nil, nil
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
			"back", act.Crew, act.Node, short12(act.Source), short12(act.Target))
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
func acceptRecorded(s *shift.Shift, ask asks.Ask, g acceptGate) error {
	t, err := taskStore(s.Crew).Get(ask.Task)
	if err != nil {
		return err
	}

	merged := fmt.Sprintf("main %s -> %s", shortSHA(g.Base), shortSHA(g.Merge))

	if t.Loop == nil || t.Loop.Merge != g.Merge {
		at := s.Now()
		t.Loop = &task.Loop{Head: g.Head, Gate: task.GateGreen, GateAt: at, Merge: g.Merge, Merged: at}

		if err := s.Tasks.Put(t); err != nil {
			return err
		}

		s.Log(t.Role, "loop-merged", t.ID, merged+" (the crew's done_check green on the merge, "+ruleVersion(ask.Rule)+")")
	}

	closed, err := ruleClosed(s, ask.ID)
	if err != nil {
		return err
	}

	return ruleRecordedOnce(s, closed, ruleTake{
		Title: "Took " + t.ID + " into local main by rule",
		Did:   fmt.Sprintf("Took %s's reviewed work into local main (%s)", t.ID, merged),
		Why:   "nothing pushed or installed",
		Short: fmt.Sprintf("%s merged into local main (%s)", t.ID, merged),
		Told:  fmt.Sprintf("%s's reviewed work is in local main (%s). Nothing was pushed or installed.", t.ID, merged),
	})
}
