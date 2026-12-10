// Package rulework is the work zmina does around the decisions by rules, where internal/rule only decides (facts in, a verdict
// out, no I/O): how a kind of rule is run now (the mode the crew file writes, the mode it acts in, and whose hand set it),
// rules.json (the journal of demotions, resumes and takes), the asks a typed question is filed as, and the facts gathered from
// the ledger, git, the crew file and the host that internal/rule is handed. It reads and writes files and runs git; it keeps
// no command, no flag and no output: cmd keeps those, the ticker's beats and the pass that calls it.
package rulework

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/rule"
)

// ruleKindsActing are the kinds whose action this build takes on a yes, with every kind read by meaning (criteria:<kind>: the
// draft accepted, ruleActs): every other kind set on reads as shadow.
var ruleKindsActing = []string{rule.KindAccept, rule.KindCrewSync, rule.KindSeat}

// ruleActs reports whether this build takes kind's action on a yes.
func ruleActs(kind string) bool { return MeaningKind(kind) || slices.Contains(ruleKindsActing, kind) }

// RuleRead is how a kind is run now: the mode the crew file writes, the mode it acts in, and, when that is shadow for a kind the
// file sets on, why.
type RuleRead struct {
	File crew.RuleMode
	Mode crew.RuleMode
	Why  string
	// Max is rules.seat.max as the same bytes say it: a bound acts only as read with the mode beside it.
	Max int
}

// ReadRule is the mode kind acts in now, in crew c: on only when the crew file as it is now says on, this build acts on the kind,
// the owner's hand last wrote its value (crew history) and no redo of his demoted it (rules.json). The mode is read from the same
// bytes the history is asked about, never from c alone: c may have been loaded before the state lock was got, and an off the
// owner wrote meanwhile must not pass for his on.
func ReadRule(c *crew.Crew, kind string) RuleRead {
	raw, fresh, rerr := FreshRules(c)

	r := RuleRead{File: c.Rules.Mode(kind), Max: c.Rules.SeatMax()}
	if rerr == nil {
		r.File, r.Max = fresh.Mode(kind), fresh.SeatMax()
	}

	r.Mode = r.File

	if r.File != crew.RuleOn {
		return r
	}

	r.Mode = crew.RuleShadow

	if !ruleActs(kind) {
		r.Why = "this build acts on " + strings.Join(ruleKindsActing, ", ") + " and criteria:<kind> only"

		return r
	}

	if rerr != nil {
		r.Why = "the crew file does not read: " + rerr.Error()

		return r
	}

	w, err := c.History().RuleWriter(raw, kind)

	switch {
	case err != nil:
		r.Why = "the crew history does not read: " + err.Error()

		return r
	case !w.ByOwner():
		r.Why = "last changed " + w.Says() + ", not by the owner's hand (zmina rules set " + kind + " on, from his shell)"

		return r
	}

	if d, ok := RuleDemotion(c, kind); ok {
		if d.Mend != "" {
			r.Why = fmt.Sprintf("demoted: %s: mend or move %s; the demotion ends once it reads", d.Item, d.Mend)

			return r
		}

		r.Why = fmt.Sprintf("demoted %s by the owner's redo of %s: zmina rules resume %s", d.At.Local().Format("2006-01-02 15:04"),
			d.Item, kind)
		if d.At.IsZero() {
			r.Why = fmt.Sprintf("demoted: %s: zmina rules resume %s", d.Item, kind)
		}

		return r
	}

	r.Mode = crew.RuleOn

	return r
}

// FreshRules is the crew file's bytes as they are now and the rules: they say.
func FreshRules(c *crew.Crew) ([]byte, crew.Rules, error) {
	raw, err := os.ReadFile(c.Path)
	if err != nil {
		return nil, crew.Rules{}, err
	}

	r, err := crew.RulesIn(raw)

	return raw, r, err
}

// ruleSeatMax is rules.seat.max as the crew file says it now (c's when the file does not read): a bound is read fresh, as the mode
// beside it is.
func ruleSeatMax(c *crew.Crew) int {
	if _, r, err := FreshRules(c); err == nil {
		return r.SeatMax()
	}

	return c.Rules.SeatMax()
}

// RulePings is rules.pings as it acts: the file's value now when the owner's hand last wrote it, else 0 (every sample a look for
// his digest), with why when the file's value is not taken.
func RulePings(c *crew.Crew) (int, string) {
	raw, r, err := FreshRules(c)
	if err != nil {
		return 0, "the crew file does not read: " + err.Error()
	}

	if r.Pings() == 0 {
		return 0, ""
	}

	w, err := c.History().RuleWriter(raw, crew.RulePings)

	switch {
	case err != nil:
		return 0, "the crew history does not read: " + err.Error()
	case !w.ByOwner():
		return 0, "last changed " + w.Says() + ", not by the owner's hand (zmina rules set pings " + fmt.Sprint(r.Pings()) +
			", from his shell)"
	}

	return r.Pings(), ""
}

// RuleOwnerWrote reports whether the newest change of kind's value in the crew file was the owner's hand's.
func RuleOwnerWrote(c *crew.Crew, kind string) bool {
	raw, err := os.ReadFile(c.Path)
	if err != nil {
		return false
	}

	w, err := c.History().RuleWriter(raw, kind)

	return err == nil && w.ByOwner()
}
