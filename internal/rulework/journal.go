package rulework

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/shift"
)

// RulesJournal is rules.json: each demotion of a kind by the owner's redo of an item a rule took, and each resume, oldest first; and
// each instance the seat rule added, until it is taken back or left. A kind is demoted while its last demotion or resume is a
// demotion.
type RulesJournal struct {
	Entries []RulesEntry `json:"entries"`

	// Unread: the file is there and does not read; the journal holds a demotion of every kind that can act, and nothing of seats.
	Unread bool `json:"-"`
}

// RulesEntry is one line of the journal: a kind demoted (the item the owner redid, his words) or resumed (by whom); an instance the
// seat rule added (the decided item that records it, the role, its instances: before and after, and since when nothing waits at it)
// and how that ended (back: taken back by the rule; left: left as it is, why); a rule's take of an ask: its intent before the
// effect and its end (rules_recover.go).
type RulesEntry struct {
	Kind  string    `json:"kind"`
	What  string    `json:"what"`
	At    time.Time `json:"at"`
	Item  string    `json:"item,omitempty"`
	By    string    `json:"by,omitempty"`
	Why   string    `json:"why,omitempty"`
	Role  string    `json:"role,omitempty"`
	From  int       `json:"from,omitempty"`
	To    int       `json:"to,omitempty"`
	Empty time.Time `json:"empty,omitzero"`

	// A take's intent (taking): the accept rule's repository, main before, the merge it moves main to and the head merged; the
	// number of a draft a meaning rule accepts.
	Repo  string `json:"repo,omitempty"`
	Base  string `json:"base,omitempty"`
	Merge string `json:"merge,omitempty"`
	Head  string `json:"head,omitempty"`
	N     int    `json:"n,omitempty"`

	// Mend is what a demotion that a file which does not read holds the kind under waits for: that file read again. No resume
	// ends it; it is never written.
	Mend string `json:"-"`
}

// The What of an entry that is no take: a kind demoted or resumed, and an instance the seat rule added, taken back or left.
const (
	RuleDemoted = "demoted"
	RuleResumed = "resumed"
	SeatAdded   = "seat-added"
	SeatBack    = "seat-back"
	SeatLeft    = "seat-left"
)

// ReadRulesJournal reads rules.json; empty when it is missing. A journal that does not read demotes every kind that can act, the
// kinds read by meaning the crew file names too: a lost demotion must not let a rule act again.
func ReadRulesJournal(c *crew.Crew) RulesJournal {
	var j RulesJournal

	raw, err := os.ReadFile(c.Layout().RulesJournal())
	if errors.Is(err, os.ErrNotExist) {
		return j
	}

	if err == nil && json.Unmarshal(raw, &j) == nil {
		return j
	}

	j.Unread = true

	for _, k := range c.Rules.Kinds() {
		if ruleActs(k) {
			j.Entries = append(j.Entries, RulesEntry{Kind: k, What: RuleDemoted, Item: "rules.json (it does not read)",
				Mend: c.Layout().RulesJournal()})
		}
	}

	return j
}

// Demoted is the demotion kind is under, when it is.
func (j RulesJournal) Demoted(kind string) (RulesEntry, bool) {
	for _, e := range slices.Backward(j.Entries) {
		if e.Kind == kind && (e.What == RuleDemoted || e.What == RuleResumed) {
			return e, e.What == RuleDemoted
		}
	}

	return RulesEntry{}, false
}

// LastDemoted is when the journal's latest demotion of kind was written, whether resumed since or not; zero when it keeps none.
func (j RulesJournal) LastDemoted(kind string) time.Time {
	var at time.Time

	for _, e := range j.Entries {
		if e.Kind == kind && e.What == RuleDemoted && e.At.After(at) {
			at = e.At
		}
	}

	return at
}

// RuleDemotion is the demotion kind is under now, when it is: the journal's, or the owner's redo an item keeps. His answer in words
// to an item a rule took demotes its kind whatever rules.json says: such an item closed after the kind's last resume demotes it as
// well, so a journal that did not read when he answered, or one lost since, never lets the rule act again on its own. Asks that do
// not read may hold such a redo: they demote it too.
func RuleDemotion(c *crew.Crew, kind string) (RulesEntry, bool) {
	j := ReadRulesJournal(c)
	if d, ok := j.Demoted(kind); ok {
		return d, true
	}

	items, problems, err := (&asks.Store{Dir: c.Layout().Asks(), Rename: c.Canonical}).Scan()
	if err != nil || len(problems) > 0 {
		return unreadAsks(c, kind, err), true
	}

	since := ResumedAt(j, kind)

	for _, it := range slices.Backward(items) {
		if RuleRedoable(it) && it.State == asks.Answered && it.Rule.Kind == kind && it.Updated.After(since) {
			return RulesEntry{Kind: kind, What: RuleDemoted, At: it.Updated, Item: it.ID, By: it.ClosedBy}, true
		}
	}

	return RulesEntry{}, false
}

// unreadAsks is the demotion asks that do not read hold kind under: they may hold the owner's redo, so it lasts until they read
// again. It names the files to mend, or the asks' directory when that does not read.
func unreadAsks(c *crew.Crew, kind string, err error) RulesEntry {
	st := &asks.Store{Dir: c.Layout().Asks(), Rename: c.Canonical}
	e := RulesEntry{Kind: kind, What: RuleDemoted, Item: "the asks (not all of them read)", Mend: st.Dir}

	if bad, uerr := st.Unreadable(); err == nil && uerr == nil && len(bad) > 0 {
		paths := make([]string, 0, len(bad))
		for _, name := range slices.Sorted(maps.Keys(bad)) {
			paths = append(paths, filepath.Join(st.Dir, name))
		}

		e.Mend = strings.Join(paths, ", ")
	}

	return e
}

// Add appends e to the crew's journal. The caller holds the state lock.
func (j RulesJournal) Add(c *crew.Crew, e RulesEntry) error {
	j.Entries = append(j.Entries, e)

	return j.Write(c)
}

// Write writes the journal as it is. The caller holds the state lock.
func (j RulesJournal) Write(c *crew.Crew) error {
	raw, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return err
	}

	return fsx.WriteFile(c.Layout().RulesJournal(), append(raw, '\n'), 0o600)
}

// RuleRedoable is an item a rule took (a decided item zmina added when a rule in on closed an ask, or a sample of a draft a rule
// accepted): the owner's answer in words to it says the rule's yes was wrong.
func RuleRedoable(item asks.Ask) bool {
	r := item.Rule

	return r != nil && (item.Kind == asks.Decided || r.Sampled()) && r.Mode == asks.RuleOn && r.Of != ""
}

// RuleVersion is how a rule signs what it took: "rule accept v1".
func RuleVersion(r *asks.Rule) string { return fmt.Sprintf("rule %s v%d", r.Kind, r.Version) }

// RuleTake is what a rule in on took, in words: the decided item's title, what was done, what was not (or how to undo it), the gist
// for the log and the dispatcher, and what the role that asked is told. Sample: a draft a rule accepted goes to the owner as a look
// of class Class, its text Full, instead of the decided item.
type RuleTake struct {
	Title, Did, Why, Short, Told string

	Sample bool
	Class  asks.Class
	Full   string
}

// A rule's take is kept in rules.json as an intent before its effect and an end once its record is whole: taking (what it is
// about to do, with what the recovery needs to tell whether it was done), then taken or not-taken. A take that stopped between
// the two (a crash, a write that failed) leaves its intent open; the next pass of the rules reads the effect itself, and only
// when it is there completes the record (the ask closed by the rule, the owner's one item, the seat to take back), else ends it
// as not taken. Nothing is ever done again: a push is never sent twice.
const (
	ruleTaking   = "taking"
	RuleTaken    = "taken"
	RuleNotTaken = "not-taken"
)

// RuleJournalAdd appends e to rules.json as it reads now. A journal that does not read is not written over.
func RuleJournalAdd(s *shift.Shift, e RulesEntry) error {
	j := ReadRulesJournal(s.Crew)
	if j.Unread {
		return errors.New("rules.json does not read")
	}

	if e.At.IsZero() {
		e.At = s.Now()
	}

	return j.Add(s.Crew, e)
}

// RuleIntent keeps that ask's rule is about to take its action, e holding what tells afterwards whether it did. The caller holds
// the state lock.
func RuleIntent(s *shift.Shift, ask asks.Ask, e RulesEntry) error {
	e.Kind, e.What, e.Item, e.By = ask.Rule.Kind, ruleTaking, ask.ID, RuleVersion(ask.Rule)

	return RuleJournalAdd(s, e)
}

// RuleEnd ends the take of item: what is taken or not-taken, why when not. The caller holds the state lock.
func RuleEnd(s *shift.Shift, kind, item, what, why string) error {
	return RuleJournalAdd(s, RulesEntry{Kind: kind, What: what, Item: item, Why: why})
}

// OpenIntents are the takes whose intent has no end, oldest first.
func (j RulesJournal) OpenIntents() []RulesEntry {
	if j.Unread {
		return nil
	}

	var order []string

	open := map[string]RulesEntry{}

	for _, e := range j.Entries {
		switch e.What {
		case ruleTaking:
			if _, ok := open[e.Item]; !ok {
				order = append(order, e.Item)
			}

			open[e.Item] = e
		case RuleTaken, RuleNotTaken:
			delete(open, e.Item)
		}
	}

	var out []RulesEntry

	for _, item := range order {
		if e, ok := open[item]; ok {
			out = append(out, e)
		}
	}

	return out
}

// SeatsOut are the indexes of the instances the seat rule added that are neither taken back nor left.
func (j RulesJournal) SeatsOut() []int {
	ended := map[string]bool{}

	for _, e := range j.Entries {
		if e.Kind == rule.KindSeat && (e.What == SeatBack || e.What == SeatLeft) {
			ended[e.Item] = true
		}
	}

	var out []int

	for i, e := range j.Entries {
		if e.Kind == rule.KindSeat && e.What == SeatAdded && !ended[e.Item] {
			out = append(out, i)
		}
	}

	return out
}
