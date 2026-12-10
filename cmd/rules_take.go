package cmd

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
)

// What the crew-sync and seat rules take on a yes, on (see A kind on in the skill reference). crew-sync: the push the ask holds, run once and
// signed with owner.key, after the same checks the owner's yes through a plugin passes. seat: instances: one up in the crew file
// (its history keeps the file before), and taken back by the same rule once nothing has waited at the role and its newest
// instance has held no task for seatBackAfter, while the kind still reads on.

// seatBackAfter is how long nothing must have waited at a role, its newest instance holding no task, before the seat rule takes
// back the instance it added.
const seatBackAfter = 2 * time.Hour

// crewSyncTake is the crew-sync rule's yes, on, while the ask waits: the checks the owner's yes passes (actionWhy) run again on the
// files as they are now, and only when they all pass is the ask closed by the rule, spent as his yes would be, and the push handed
// back to run once outside the state lock. It says why it took nothing, "" when it hands the push back. The caller holds the state
// lock.
func (a *app) crewSyncTake(s *shift.Shift, ask asks.Ask) (*actionRun, string, error) {
	act := ask.Action
	switch {
	case act == nil || act.Kind != asks.ActionCrewPush:
		return nil, "the ask is no crew push", nil
	case asks.ActionSum(ask.ID, *act) != act.Sum:
		return nil, "the ask does not hold together: its sum is not the one of its action", nil
	}

	set, why := a.actionWhy(*act)
	if why != "" {
		return nil, why, nil
	}

	by := rulework.RuleVersion(ask.Rule)
	run := &actionRun{id: ask.ID, via: by, task: ask.Task, act: *act, set: set}
	run.act.Result = actionPushing

	if err := rulework.RuleIntent(s, ask, rulework.RulesEntry{}); err != nil {
		return nil, "", err
	}

	closed, err := askStore(s.Crew).CloseBy(ask.ID, asks.Yes, actionPushing, by, s.Now())
	if err != nil {
		return nil, "", err
	}

	closed.Action = &run.act
	if err := askStore(s.Crew).Put(closed); err != nil {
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
func crewSyncTaken(s *shift.Shift, run *actionRun, result string) error {
	store := askStore(s.Crew)

	ask, err := store.Get(run.id)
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

	act := run.act
	s.Log("zmina", "crew-push", run.task, run.id+" "+result)

	if !strings.HasPrefix(result, "pushed") {
		s.Log("zmina", "rule-not-taken", run.task, fmt.Sprintf("%s · %s said yes, the push %s", run.id, run.via, result))

		if _, err := s.Note("zmina", fmt.Sprintf("%s · crew push %s by %s: %s; a new ask shows the diff as it is now: zmina todo add "+
			"--rule crew-sync --action crew-push %s", run.id, act.Node, run.via, result, act.Node), false); err != nil {
			return err
		}

		return rulework.RuleEnd(s, rule.KindCrewSync, run.id, rulework.RuleNotTaken, "the push "+result)
	}

	if err := ruleRecordedOnce(s, ask, crewSyncRecord(act, result)); err != nil {
		return err
	}

	return rulework.RuleEnd(s, rule.KindCrewSync, run.id, rulework.RuleTaken, "")
}

// crewSyncRecord is how a crew push the rule ran is told to the owner.
func crewSyncRecord(act asks.Action, result string) rulework.RuleTake {
	return rulework.RuleTake{
		Title: "Pushed the crew file to " + act.Node + " by rule",
		Did:   fmt.Sprintf("Pushed this crew's file (%s) to %s: %s replaced by %s", act.Crew, act.Node, txt.Short12(act.Target), txt.Short12(act.Source)),
		Why: "signed with owner.key for the diff the rule checked; to undo, push " + act.Node + "'s file before (" + txt.Short12(act.Target) +
			") from zmina crew history",
		Short: fmt.Sprintf("crew push %s: %s", act.Node, result),
		Told:  fmt.Sprintf("this crew's file is on %s (%s).", act.Node, result),
	}
}

// takeSeat is the seat rule's yes, on, while the ask waits: with the ledger held, the facts zmina keeps are read again and the rule
// run again on them with the host's and the plan's as the gather found them; only a yes on the same role at the same instances:
// still sets instances: one up in the crew file (its history keeps the file before). Then the ask is closed by the rule, the
// journal keeps the instance to take back, and a decided item lands for the owner's digest. It says why it took nothing, "" when
// it took it. The caller holds the state lock.
func takeSeat(s *shift.Shift, ask asks.Ask, f rule.SeatFacts, stop func(string) error) (string, error) {
	t, err := taskStore(s.Crew).Get(ask.Task)
	if err != nil {
		return "the task is gone", nil //nolint:nilerr // a task gone is a reason to take nothing
	}

	j := rulework.ReadRulesJournal(s.Crew)
	if j.Unread {
		return "rules.json does not read", nil
	}

	now := rule.SeatFacts{Decide: f.Decide, Security: f.Security, Host: f.Host, Avail: f.Avail, Seats: f.Seats, Full: f.Full,
		Level: f.Level, Pace: f.Pace, Windows: f.Windows, Checkpoint: f.Checkpoint}
	rulework.SeatLedgerFacts(&now, s, t)

	// The mode and the max from one read of the file: a max a role raised after the mode was read never passes for the owner's.
	r := rulework.ReadRule(s.Crew, rule.KindSeat)
	if r.Mode != crew.RuleOn {
		return "seat reads as " + string(r.Mode) + ": " + r.Why, nil
	}

	now.Max = r.Max

	if v := rule.Seat(now); v.Answer != rule.Yes || now.Role != f.Role || now.Instances != f.Instances || now.Plan != f.Plan {
		return "the role or its queue changed since the facts were gathered", nil
	}

	by, to := rulework.RuleVersion(ask.Rule), now.Instances+1

	if err := rulework.RuleIntent(s, ask, rulework.RulesEntry{Role: now.Role, From: now.Instances, To: to}); err != nil {
		return "", err
	}

	if why, err := seatInstances(s, now.Role, to, fmt.Sprintf("%s, %s", by, ask.ID)); why != "" || err != nil {
		if err != nil {
			return "", err
		}

		return why, rulework.RuleEnd(s, ask.Rule.Kind, ask.ID, rulework.RuleNotTaken, why)
	}

	if err := stop("effect"); err != nil {
		return "", err
	}

	if err := seatRecorded(s, ask, now.Role, now.Instances, to); err != nil {
		return "", err
	}

	return "", rulework.RuleEnd(s, ask.Rule.Kind, ask.ID, rulework.RuleTaken, "")
}

// seatRecorded is the trail of the instance the seat rule added, each part written when it is not there yet: the ask closed by the
// rule, the owner's item, and the journal's seat-added that the rule takes it back by. The caller holds the state lock.
func seatRecorded(s *shift.Shift, ask asks.Ask, role string, from, to int) error {
	closed, err := ruleClosed(s, ask.ID)
	if err != nil {
		return err
	}

	t := closed.Task
	item := fmt.Sprintf("%s instances %d -> %d", role, from, to)

	if err := ruleRecordedOnce(s, closed, rulework.RuleTake{
		Title: "One more " + role + " for " + t + " by rule",
		Did:   fmt.Sprintf("Set %s's instances to %d (from %d) for %s, queued at a busy one", role, to, from, t),
		Why: fmt.Sprintf("the rule takes it back once nothing waits at %s for %s; zmina seat set %s instances=%d takes it back now",
			role, txt.Age(seatBackAfter), role, from),
		Short: item,
		Told:  fmt.Sprintf("%s has %d instances now (it had %d).", role, to, from),
	}); err != nil {
		return err
	}

	j := rulework.ReadRulesJournal(s.Crew)
	if slices.ContainsFunc(j.Entries, func(e rulework.RulesEntry) bool { return e.What == rulework.SeatAdded && e.Item == closed.ID }) {
		return nil
	}

	return rulework.RuleJournalAdd(s, rulework.RulesEntry{Kind: rule.KindSeat, What: rulework.SeatAdded, Item: closed.ID, By: rulework.RuleVersion(closed.Rule),
		Role: role, From: from, To: to})
}

// seatInstances writes instances: n for role in the crew file, as zmina seat set does, with the history saying the seat rule did it
// (why: which rule, for which ask). It says why it wrote nothing, "" when it wrote it. The caller holds the state lock.
func seatInstances(s *shift.Shift, role string, n int, why string) (string, error) {
	e, err := crew.Open(s.Crew.Path)
	if err != nil {
		return "the crew file does not read: " + err.Error(), nil
	}

	if err := e.Set(role, map[string]string{"instances": strconv.Itoa(n)}); err != nil {
		return "instances: not set: " + err.Error(), nil
	}

	e.Note("zmina", fmt.Sprintf("zmina seat set %s instances=%d (%s)", role, n, why))

	if err := e.Save(); err != nil {
		return "the crew file was not written: " + err.Error(), nil
	}

	logCrewVersions(eventLog(s.Crew), e.Saved.Versions)
	s.Log(role, "seat", "", fmt.Sprintf("changed instances=%d (%s)", n, why))

	// A crew over nodes is one file on every node: the rule's edit, as zmina seat set's, is made on this node only. The edit is made
	// whatever becomes of the note.
	if s.Crew.Spread() {
		_, _ = s.Note("zmina", fmt.Sprintf("the seat rule set %s's instances=%d in the crew file on this node only (%s): this crew "+
			"declares nodes:, so zmina node ls says «differs from …» until zmina crew push <node> sends it", role, n, why), false)
	}

	return "", nil
}

// seatBackBeat is the ticker's look at the instances the seat rule added: each still waits until nothing has waited at its role and
// its newest instance has held no task for seatBackAfter, and is then taken back by the rule while the kind reads on, or left as it
// is (and the dispatcher told) when the kind reads otherwise or instances: is no longer what the rule set.
func (a *app) seatBackBeat() {
	due := false

	if a.readState(func(s *shift.Shift) error {
		j := rulework.ReadRulesJournal(s.Crew)
		due = !j.Unread && len(j.SeatsOut()) > 0 && s.State.Stopped.IsZero() && !s.Crew.IsRetired()

		return nil
	}) != nil || !due {
		return
	}

	if err := a.withState(seatBackPass); err != nil {
		a.printTick([]string{"rules: seat: " + err.Error()})
	}
}

// seatBackPass is one look at each instance the seat rule added, under the state lock (seatBackBeat).
func seatBackPass(s *shift.Shift) error {
	j := rulework.ReadRulesJournal(s.Crew)
	if j.Unread {
		return nil
	}

	now, wrote := s.Now(), false
	out := j.SeatsOut()

	for n, i := range out {
		e := &j.Entries[i]

		// An addition the rule stacked a newer one on (its To is the newer one's From) waits under it: only the newest of a role is
		// taken back, so they unwind newest first; its idle clock runs meanwhile.
		stacked := slices.ContainsFunc(out[n+1:], func(k int) bool { return j.Entries[k].Role == e.Role && j.Entries[k].From == e.To })

		r, ok := s.Crew.Roles[e.Role]
		if !stacked && (!ok || r.Instances != e.To) {
			got := "gone"
			if ok {
				got = strconv.Itoa(r.Instances)
			}

			j.Entries = append(j.Entries, seatEnd(*e, rulework.SeatLeft, now, "instances: is "+got+" now, not the "+strconv.Itoa(e.To)+
				" the rule set: left to whoever changed it"))
			wrote = true

			continue
		}

		if seatBusy(s, e.Role, e.To) {
			if !e.Empty.IsZero() {
				e.Empty, wrote = time.Time{}, true
			}

			continue
		}

		switch {
		case e.Empty.IsZero():
			e.Empty, wrote = now, true

			continue
		case stacked, now.Sub(e.Empty) < seatBackAfter:
			continue
		}

		end, err := seatTakeBack(s, *e)
		if err != nil {
			return err
		}

		j.Entries, wrote = append(j.Entries, end), true
	}

	if !wrote {
		return nil
	}

	return j.Write(s.Crew)
}

// seatBusy reports whether a task waits at role, or its newest instance (the to-th) holds one.
func seatBusy(s *shift.Shift, role string, to int) bool {
	if s.Tasks == nil || len(s.Queued(role)) > 0 {
		return true
	}

	top := role
	if to > 1 {
		top = role + "#" + strconv.Itoa(to)
	}

	return slices.ContainsFunc(s.Tasks.Active(), func(t task.Task) bool { return t.Role == top })
}

// seatTakeBack takes back the instance entry e records, once nothing has waited for seatBackAfter: instances: back to what it was,
// when the kind still reads on, with a decided item for the owner's digest (his redo of it demotes the kind, as any rule-taken item);
// otherwise the instance is left and the dispatcher told how to take it back by hand. It is the journal's entry that ends e.
func seatTakeBack(s *shift.Shift, e rulework.RulesEntry) (rulework.RulesEntry, error) {
	now, by := s.Now(), fmt.Sprintf("rule %s v%d", rule.KindSeat, rule.SeatVersion)
	since := e.Empty.Local().Format("2006-01-02 15:04")

	// The task the instance was added for, as the ask it answered names it: the event and the item carry it too.
	tk := ""
	if a, err := askStore(s.Crew).Get(e.Item); err == nil {
		tk = a.Task
	}

	if r := rulework.ReadRule(s.Crew, rule.KindSeat); r.Mode != crew.RuleOn {
		why := "seat reads as " + string(r.Mode)
		if r.Why != "" {
			why += ": " + r.Why
		}

		s.Log("zmina", "rule-not-taken", tk, fmt.Sprintf("%s · nothing waits at %s since %s, but %s; the instance it added stays", e.Item,
			e.Role, since, why))

		_, err := s.Note("zmina", fmt.Sprintf("%s · the instance of %s the seat rule added stays: %s. Nothing waits at it since %s: "+
			"zmina seat set %s instances=%d takes it back", e.Item, e.Role, why, since, e.Role, e.From), false)

		return seatEnd(e, rulework.SeatLeft, now, why), err
	}

	if why, err := seatInstances(s, e.Role, e.From, by+", taking back "+e.Item); why != "" || err != nil {
		if err != nil {
			return rulework.RulesEntry{}, err
		}

		s.Log("zmina", "rule-not-taken", tk, fmt.Sprintf("%s · %s not taken back: %s", e.Item, e.Role, why))

		_, err := s.Note("zmina", fmt.Sprintf("%s · the instance of %s the seat rule added was not taken back: %s; zmina seat set %s "+
			"instances=%d takes it back", e.Item, e.Role, why, e.Role, e.From), false)

		return seatEnd(e, rulework.SeatLeft, now, why), err
	}

	top := e.Role + "#" + strconv.Itoa(e.To)
	if e.To == 1 {
		top = e.Role
	}

	rr := asks.Rule{Kind: rule.KindSeat, Version: rule.SeatVersion, Answer: string(rule.Yes), Mode: asks.RuleOn, At: now, Of: e.Item,
		Facts: []asks.Fact{
			{Name: "instances", Want: "the " + strconv.Itoa(e.To) + " the rule set", Got: strconv.Itoa(e.To), Held: true},
			{Name: "idle", Want: "nothing queued at " + e.Role + " and nothing held by " + top + " for " + txt.Age(seatBackAfter), Got: "since " +
				since, Held: true},
		}}

	item, err := s.Asks.Add(asks.Ask{Kind: asks.Decided, Role: "zmina", By: by, Task: tk, Title: "Took back the instance of " + e.Role +
		" by rule",
		Text: fmt.Sprintf("Set %s's instances back to %d (from %d): nothing waited at it and %s held no task since %s, %s taking back "+
			"what %s added", e.Role, e.From, e.To, top, since, by, e.Item),
		Reason: "the seat rule takes back what it added once its role is idle for " + txt.Age(seatBackAfter) + ". Redo it to say it was " +
			"wrong: the kind goes back to shadow",
		Rule: &rr}, now)
	if err != nil {
		return rulework.RulesEntry{}, err
	}

	s.Log("zmina", "rule-taken", tk, fmt.Sprintf("%s · %s took back %s's instance %d (idle since %s); %s for the owner's digest", e.Item,
		by, e.Role, e.To, since, item.ID))

	_, err = s.Note("zmina", fmt.Sprintf("%s · %s took back the instance of %s it added (%d -> %d, idle since %s); %s records it for the "+
		"owner", e.Item, by, e.Role, e.To, e.From, since, item.ID), false)

	return seatEnd(e, rulework.SeatBack, now, item.ID), err
}

// seatEnd is the journal's entry that ends the added instance e: taken back (why: the decided item) or left (why: the reason).
func seatEnd(e rulework.RulesEntry, what string, at time.Time, why string) rulework.RulesEntry {
	return rulework.RulesEntry{Kind: rule.KindSeat, What: what, At: at, Item: e.Item, Role: e.Role, From: e.From, To: e.To, Why: why}
}
