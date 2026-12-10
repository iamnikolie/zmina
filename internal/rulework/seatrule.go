package rulework

import (
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
)

// SeatBackAfter is how long nothing must have waited at a role, its newest instance holding no task, before the seat rule takes
// back the instance it added.
const SeatBackAfter = 2 * time.Hour

// TakeSeat is the seat rule's yes, on, while the ask waits: with the ledger held, the facts zmina keeps are read again and the rule
// run again on them with the host's and the plan's as the gather found them; only a yes on the same role at the same instances:
// still sets instances: one up in the crew file (its history keeps the file before). Then the ask is closed by the rule, the
// journal keeps the instance to take back, and a decided item lands for the owner's digest. It says why it took nothing, "" when
// it took it. The caller holds the state lock.
func TakeSeat(s *shift.Shift, ask asks.Ask, f rule.SeatFacts, stop func(string) error) (string, error) {
	t, err := (&task.Store{Dir: s.Crew.Layout().Tasks(), Rename: s.Crew.Canonical}).Get(ask.Task)
	if err != nil {
		return "the task is gone", nil //nolint:nilerr // a task gone is a reason to take nothing
	}

	j := ReadRulesJournal(s.Crew)
	if j.Unread {
		return "rules.json does not read", nil
	}

	now := rule.SeatFacts{Decide: f.Decide, Security: f.Security, Host: f.Host, Avail: f.Avail, Seats: f.Seats, Full: f.Full,
		Level: f.Level, Pace: f.Pace, Windows: f.Windows, Checkpoint: f.Checkpoint}
	SeatLedgerFacts(&now, s, t)

	// The mode and the max from one read of the file: a max a role raised after the mode was read never passes for the owner's.
	r := ReadRule(s.Crew, rule.KindSeat)
	if r.Mode != crew.RuleOn {
		return "seat reads as " + string(r.Mode) + ": " + r.Why, nil
	}

	now.Max = r.Max

	if v := rule.Seat(now); v.Answer != rule.Yes || now.Role != f.Role || now.Instances != f.Instances || now.Plan != f.Plan {
		return "the role or its queue changed since the facts were gathered", nil
	}

	by, to := RuleVersion(ask.Rule), now.Instances+1

	if err := RuleIntent(s, ask, RulesEntry{Role: now.Role, From: now.Instances, To: to}); err != nil {
		return "", err
	}

	if why, err := SeatInstances(s, now.Role, to, fmt.Sprintf("%s, %s", by, ask.ID)); why != "" || err != nil {
		if err != nil {
			return "", err
		}

		return why, RuleEnd(s, ask.Rule.Kind, ask.ID, RuleNotTaken, why)
	}

	if err := stop("effect"); err != nil {
		return "", err
	}

	if err := seatRecorded(s, ask, now.Role, now.Instances, to); err != nil {
		return "", err
	}

	return "", RuleEnd(s, ask.Rule.Kind, ask.ID, RuleTaken, "")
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

	if err := RuleRecordedOnce(s, closed, RuleTake{
		Title: "One more " + role + " for " + t + " by rule",
		Did:   fmt.Sprintf("Set %s's instances to %d (from %d) for %s, queued at a busy one", role, to, from, t),
		Why: fmt.Sprintf("the rule takes it back once nothing waits at %s for %s; zmina seat set %s instances=%d takes it back now",
			role, txt.Age(SeatBackAfter), role, from),
		Short: item,
		Told:  fmt.Sprintf("%s has %d instances now (it had %d).", role, to, from),
	}); err != nil {
		return err
	}

	j := ReadRulesJournal(s.Crew)
	if slices.ContainsFunc(j.Entries, func(e RulesEntry) bool { return e.What == SeatAdded && e.Item == closed.ID }) {
		return nil
	}

	return RuleJournalAdd(s, RulesEntry{Kind: rule.KindSeat, What: SeatAdded, Item: closed.ID, By: RuleVersion(closed.Rule),
		Role: role, From: from, To: to})
}

// SeatInstances writes instances: n for role in the crew file, as zmina seat set does, with the history saying the seat rule did it
// (why: which rule, for which ask). It says why it wrote nothing, "" when it wrote it. The caller holds the state lock.
func SeatInstances(s *shift.Shift, role string, n int, why string) (string, error) {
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

	crew.LogVersions(&events.Log{Path: s.Crew.Layout().Events()}, e.Saved.Versions)
	s.Log(role, "seat", "", fmt.Sprintf("changed instances=%d (%s)", n, why))

	// A crew over nodes is one file on every node: the rule's edit, as zmina seat set's, is made on this node only. The edit is made
	// whatever becomes of the note.
	if s.Crew.Spread() {
		_, _ = s.Note("zmina", fmt.Sprintf("the seat rule set %s's instances=%d in the crew file on this node only (%s): this crew "+
			"declares nodes:, so zmina node ls says «differs from …» until zmina crew push <node> sends it", role, n, why), false)
	}

	return "", nil
}

// SeatBackPass is one look at each instance the seat rule added, under the state lock (seatBackBeat).
func SeatBackPass(s *shift.Shift) error {
	j := ReadRulesJournal(s.Crew)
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

			j.Entries = append(j.Entries, seatEnd(*e, SeatLeft, now, "instances: is "+got+" now, not the "+strconv.Itoa(e.To)+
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
		case stacked, now.Sub(e.Empty) < SeatBackAfter:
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

// seatTakeBack takes back the instance entry e records, once nothing has waited for SeatBackAfter: instances: back to what it was,
// when the kind still reads on, with a decided item for the owner's digest (his redo of it demotes the kind, as any rule-taken item);
// otherwise the instance is left and the dispatcher told how to take it back by hand. It is the journal's entry that ends e.
func seatTakeBack(s *shift.Shift, e RulesEntry) (RulesEntry, error) {
	now, by := s.Now(), fmt.Sprintf("rule %s v%d", rule.KindSeat, rule.SeatVersion)
	since := e.Empty.Local().Format("2006-01-02 15:04")

	// The task the instance was added for, as the ask it answered names it: the event and the item carry it too.
	tk := ""
	if a, err := (&asks.Store{Dir: s.Crew.Layout().Asks(), Rename: s.Crew.Canonical}).Get(e.Item); err == nil {
		tk = a.Task
	}

	if r := ReadRule(s.Crew, rule.KindSeat); r.Mode != crew.RuleOn {
		why := "seat reads as " + string(r.Mode)
		if r.Why != "" {
			why += ": " + r.Why
		}

		s.Log("zmina", "rule-not-taken", tk, fmt.Sprintf("%s · nothing waits at %s since %s, but %s; the instance it added stays", e.Item,
			e.Role, since, why))

		_, err := s.Note("zmina", fmt.Sprintf("%s · the instance of %s the seat rule added stays: %s. Nothing waits at it since %s: "+
			"zmina seat set %s instances=%d takes it back", e.Item, e.Role, why, since, e.Role, e.From), false)

		return seatEnd(e, SeatLeft, now, why), err
	}

	if why, err := SeatInstances(s, e.Role, e.From, by+", taking back "+e.Item); why != "" || err != nil {
		if err != nil {
			return RulesEntry{}, err
		}

		s.Log("zmina", "rule-not-taken", tk, fmt.Sprintf("%s · %s not taken back: %s", e.Item, e.Role, why))

		_, err := s.Note("zmina", fmt.Sprintf("%s · the instance of %s the seat rule added was not taken back: %s; zmina seat set %s "+
			"instances=%d takes it back", e.Item, e.Role, why, e.Role, e.From), false)

		return seatEnd(e, SeatLeft, now, why), err
	}

	top := e.Role + "#" + strconv.Itoa(e.To)
	if e.To == 1 {
		top = e.Role
	}

	rr := asks.Rule{Kind: rule.KindSeat, Version: rule.SeatVersion, Answer: string(rule.Yes), Mode: asks.RuleOn, At: now, Of: e.Item,
		Facts: []asks.Fact{
			{Name: "instances", Want: "the " + strconv.Itoa(e.To) + " the rule set", Got: strconv.Itoa(e.To), Held: true},
			{Name: "idle", Want: "nothing queued at " + e.Role + " and nothing held by " + top + " for " + txt.Age(SeatBackAfter), Got: "since " +
				since, Held: true},
		}}

	item, err := s.Asks.Add(asks.Ask{Kind: asks.Decided, Role: "zmina", By: by, Task: tk, Title: "Took back the instance of " + e.Role +
		" by rule",
		Text: fmt.Sprintf("Set %s's instances back to %d (from %d): nothing waited at it and %s held no task since %s, %s taking back "+
			"what %s added", e.Role, e.From, e.To, top, since, by, e.Item),
		Reason: "the seat rule takes back what it added once its role is idle for " + txt.Age(SeatBackAfter) + ". Redo it to say it was " +
			"wrong: the kind goes back to shadow",
		Rule: &rr}, now)
	if err != nil {
		return RulesEntry{}, err
	}

	s.Log("zmina", "rule-taken", tk, fmt.Sprintf("%s · %s took back %s's instance %d (idle since %s); %s for the owner's digest", e.Item,
		by, e.Role, e.To, since, item.ID))

	_, err = s.Note("zmina", fmt.Sprintf("%s · %s took back the instance of %s it added (%d -> %d, idle since %s); %s records it for the "+
		"owner", e.Item, by, e.Role, e.To, e.From, since, item.ID), false)

	return seatEnd(e, SeatBack, now, item.ID), err
}

// seatEnd is the journal's entry that ends the added instance e: taken back (why: the decided item) or left (why: the reason).
func seatEnd(e RulesEntry, what string, at time.Time, why string) RulesEntry {
	return RulesEntry{Kind: rule.KindSeat, What: what, At: at, Item: e.Item, Role: e.Role, From: e.From, To: e.To, Why: why}
}
