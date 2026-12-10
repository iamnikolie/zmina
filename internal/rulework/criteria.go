package rulework

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/criteria"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
)

// SampleFirst is how many drafts a rule accepts, from the kind's start or its last resume, that all go to the owner as samples;
// after them, one of every sampleEvery does, which one drawn as they come.
const (
	SampleFirst = 10
	SampleEvery = 5
)

// meaningAsk is what todo add --rule criteria:<k> (and todo decided) makes of an ask about a draft: the draft's absolute path and
// the sum of its text now, and its default words and recommendation.
func meaningAsk(c *crew.Crew, k string, ask *asks.Ask, noText bool, draft string) (string, string, error) {
	if draft == "" {
		return "", "", fmt.Errorf("--rule %s is about a draft: --draft <path>", rule.Meaning(k))
	}

	path, err := filepath.Abs(draft)
	if err != nil {
		return "", "", err
	}

	text, err := os.ReadFile(path)
	if err != nil {
		return "", "", fmt.Errorf("--draft: %w", err)
	}

	if err := criteria.CheckDraft(text); err != nil {
		return "", "", fmt.Errorf("--draft %s: %w", path, err)
	}

	if ask.Task != "" {
		if _, err := (&task.Store{Dir: c.Layout().Tasks(), Rename: c.Canonical}).Get(ask.Task); err != nil {
			return "", "", fmt.Errorf("--rule %s: %w", rule.Meaning(k), err)
		}
	}

	switch {
	case ask.Kind == asks.Decided && noText:
		ask.Text = "Accepted the " + k + " draft " + path
	case ask.Kind == asks.Decided:
	case noText:
		ask.Text = "Accept the " + k + " draft " + path + ": does it meet the owner's criteria?"
	}

	if ask.Rec == "" && ask.Kind != asks.Decided {
		ask.Rec = "accept it"
	}

	return path, criteria.Sum(text), nil
}

// CriteriaStoreOf is the crew's criteria and their checks.
func CriteriaStoreOf(c *crew.Crew) criteria.Store { return criteria.Store{Dir: c.Layout().Criteria()} }

// CheckCriteria warns of each kind whose latest criteria version the owner's zmina criteria set did not write (a file written
// or rewritten by another hand): no rule holds a draft to it, every ask of the kind goes to the owner. Nothing when every kind's
// latest is his, or none is written.
func CheckCriteria(c *crew.Crew, add func(name, level, format string, args ...any)) {
	store := CriteriaStoreOf(c)

	kinds, err := store.Kinds()
	if err != nil {
		add("criteria", "warn", "criteria: %s does not read: %v", c.Layout().Criteria(), err)

		return
	}

	for _, k := range kinds {
		v, err := store.Latest(k)
		if err != nil {
			add("criteria", "warn", "criteria: %s does not read: %v", k, err)

			continue
		}

		if why := store.Owned(v); why != "" {
			add("criteria", "warn", "criteria: %s %s; no rule holds a draft to it, its asks go to the owner: zmina criteria set %s "+
				"--file <the text> from his shell writes the text he means", k, why, k)
		}
	}
}

// Sampled reports whether the n-th draft a rule accepted goes to the owner as a sample: each of the first ten, then one of each
// five after (11-15, 16-20, ...), drawn as they come so that the count tells no role which draft he reads: none when taken (one
// of n's five was a sample already), else one chance in the drafts left in the five, the last of them sure. draw(k) is a random
// number in [0, k).
func Sampled(n int, taken bool, draw func(int) int) bool {
	switch {
	case n <= SampleFirst:
		return true
	case taken:
		return false
	}

	return draw(SampleEvery-(n-SampleFirst-1)%SampleEvery) == 0
}

// SampleTaken reports whether one of the five the n-th accepted draft is in was a sample already, out of the samples the rule
// added since the kind's start or last resume: one a five after the first ten.
func SampleTaken(n, samples int) bool {
	return n > SampleFirst && samples > SampleFirst+(n-SampleFirst-1)/SampleEvery
}

// AcceptedSince is how many drafts the rule of kind accepted at or after since (the decided items and the samples it added), and
// how many of them were samples.
func AcceptedSince(items []asks.Ask, kind string, since time.Time) (int, int) {
	n, samples := 0, 0

	for _, it := range items {
		r := it.Rule
		if r == nil || r.Kind != kind || r.Mode != asks.RuleOn || r.Of == "" || it.Created.Before(since) {
			continue
		}

		if it.Kind == asks.Decided || r.Sampled() {
			n++
		}

		if r.Sampled() {
			samples++
		}
	}

	return n, samples
}

// ResumedAt is when kind was last resumed (zero: never): the count of accepted drafts starts again there, the first ten sampled
// again.
func ResumedAt(j RulesJournal, kind string) time.Time {
	for _, e := range slices.Backward(j.Entries) {
		if e.Kind == kind && e.What == RuleResumed {
			return e.At
		}
	}

	return time.Time{}
}

// SamplesAtOnce is how many samples of accepted drafts went to the owner at once (decides) in the 24 hours before now, every kind
// read by meaning together: rules.pings caps them.
func SamplesAtOnce(items []asks.Ask, now time.Time) int {
	n := 0

	for _, it := range items {
		if it.Rule.Sampled() && it.Class == asks.Decide && it.Created.After(now.Add(-24*time.Hour)) {
			n++
		}
	}

	return n
}

// CriteriaCheckOf is the check the ask's rule read, nil when it is not kept.
func CriteriaCheckOf(s *shift.Shift, ask asks.Ask) (*criteria.Check, error) {
	k, _ := rule.MeaningOf(ask.Rule.Kind)

	checks, err := CriteriaStoreOf(s.Crew).Checks(k)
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

// CriteriaAuthor is whose draft it is, as the checker is asked: the role that asked (a draft is its own author's ask) and its
// model family. A draft the owner's hand asked about has no author to set the checker's family by: no check runs.
func CriteriaAuthor(c *crew.Crew, held asks.Ask) (criteria.Ask, string) {
	author := shift.RoleOf(held.Role)
	if author == "" || author == "zmina" {
		return criteria.Ask{}, "the draft's author is no role of the crew (" + txt.Dash(held.Role) + ")"
	}

	r, err := c.Role(shift.SeatBase(author))
	if err != nil {
		return criteria.Ask{}, "the draft's author " + author + " is no role of the crew"
	}

	ask := criteria.Ask{Author: author, AuthorFamily: criteria.Claude}
	if r.IsCodex() {
		ask.AuthorFamily = criteria.Codex
	}

	return ask, ""
}

// TakeCriteria is a meaning rule's yes, on, while the ask waits: with the ledger held, the check is read again against the files (the
// version file still the text it read, the draft still the text it read), the kind's latest version is still the one it read, and
// rules.json reads; only then is the ask closed by the rule, the draft accepted. A decided item lands for the owner's digest, or, for
// the first ten accepted since the kind's start or last resume and one of each five after, a look that shows him the draft in full,
// at once while rules.pings allows that day. It says why it took nothing, "" when it took it. The caller holds the state lock.
func TakeCriteria(s *shift.Shift, ask asks.Ask, ch *criteria.Check, stop func(string) error) (string, error) {
	if ch == nil {
		return "no check ran", nil
	}

	store := CriteriaStoreOf(s.Crew)

	why, err := store.Stale(*ch)
	if err != nil {
		return "the check does not read against its files: " + err.Error(), nil //nolint:nilerr // a reason to take nothing
	}

	if why != "" {
		return why, nil
	}

	v, err := store.Latest(ch.Kind)
	if err != nil || v.N != ch.Version {
		return fmt.Sprintf("criteria %s v%d is no longer the latest", ch.Kind, ch.Version), nil //nolint:nilerr // a reason to take nothing
	}

	if why := store.Owned(v); why != "" {
		return "criteria " + ch.Kind + " " + why, nil
	}

	if ch.Bounds == "" {
		return "the checker was held to no spend cap and to no two texts", nil
	}

	if ch.DraftSum != ask.Rule.DraftSum {
		return "the draft checked is not the text asked about", nil
	}

	j := ReadRulesJournal(s.Crew)
	if j.Unread {
		return "rules.json does not read", nil
	}

	items, _, err := s.Asks.Scan()
	if err != nil {
		return "", err
	}

	n, _ := AcceptedSince(items, ask.Rule.Kind, ResumedAt(j, ask.Rule.Kind))
	n++

	if err := RuleIntent(s, ask, RulesEntry{N: n}); err != nil {
		return "", err
	}

	closed, err := (&asks.Store{Dir: s.Crew.Layout().Asks(), Rename: s.Crew.Canonical}).CloseBy(ask.ID, asks.Yes, "", RuleVersion(ask.Rule), s.Now())
	if err != nil {
		return "", err
	}

	if err := stop("effect"); err != nil {
		return "", err
	}

	if err := criteriaRecorded(s, closed, ch, n); err != nil {
		return "", err
	}

	return "", RuleEnd(s, ask.Rule.Kind, ask.ID, RuleTaken, "")
}

// criteriaRecorded is the trail of the n-th draft a meaning rule accepted, closed: the owner's item (a sample, the first ones and
// one of each five after, at once while rules.pings allows that day; else a decided item for his digest), unless it is there
// already.
// The caller holds the state lock.
func criteriaRecorded(s *shift.Shift, closed asks.Ask, ch *criteria.Check, n int) error {
	items, _, err := s.Asks.Scan()
	if err != nil {
		return err
	}

	by := RuleVersion(closed.Rule)
	draft := ch.Draft
	met := fmt.Sprintf("%d of %d criteria of %s v%d met (check %d, checker %s for %s, %s)", len(ch.Results), len(ch.Results), ch.Kind,
		ch.Version, ch.N, ch.Family, ch.Author, ch.AuthorFamily)

	tk := RuleTake{
		Title: "Accepted the " + ch.Kind + " draft " + filepath.Base(draft) + " by rule",
		Did:   "Accepted the " + ch.Kind + " draft " + draft + ": " + met,
		Why:   "accepted no. " + strconv.Itoa(n) + " of the kind since its start or last resume",
		Short: fmt.Sprintf("%s draft %s accepted (no. %d)", ch.Kind, draft, n),
		Told:  "your draft " + draft + " is accepted: " + met + ".",
	}

	_, samples := AcceptedSince(items, closed.Rule.Kind, ResumedAt(ReadRulesJournal(s.Crew), closed.Rule.Kind))

	if Sampled(n, SampleTaken(n, samples), rand.IntN) {
		tk.Sample = true
		tk.Class = asks.Look

		// rules.pings as the owner's hand last wrote it: a cap raised by anyone else reads as none.
		if pings, _ := RulePings(s.Crew); SamplesAtOnce(items, s.Now()) < pings {
			tk.Class = asks.Decide
		}

		tk.Title = "Look: " + ch.Kind + " draft " + filepath.Base(draft) + " accepted by rule (no. " + strconv.Itoa(n) + ")"
		tk.Full = SampleText(*ch, closed, n, by)
	}

	return RuleRecordedOnce(s, closed, tk)
}

// SampleText is a sample as the owner reads it: what was accepted and by which check, each criterion the checker answered with
// its quote, how to answer, and the draft whole as the checker read it.
func SampleText(ch criteria.Check, closed asks.Ask, n int, by string) string {
	var b strings.Builder

	fmt.Fprintf(&b, "%s accepted the %s draft %s answering %s (accepted no. %d; the first %d come to you, then one of each %d, "+
		"drawn at random). Criteria v%d %s, check %d by a %s checker for %s (%s):\n", by, ch.Kind, ch.Draft, closed.ID, n, SampleFirst, SampleEvery,
		ch.Version, txt.Short12(ch.Sum), ch.N, ch.Family, ch.Author, ch.AuthorFamily)

	for _, r := range ch.Results {
		fmt.Fprintf(&b, "  %d. %s", r.N, oneLine(r.Text))

		if r.Quote != "" {
			fmt.Fprintf(&b, " · «%s»", oneLine(r.Quote))
		}

		b.WriteString("\n")
	}

	// The answer before the draft: a view that clips the text (a phone, a plugin) still says what a yes and words do.
	b.WriteString("\nYes: it is fine. Answer in words if it should not have been accepted: " + ch.Kind + " goes back to shadow.\n")

	// The draft whole, as the checker read it: the item keeps it, whatever becomes of the file.
	text, err := os.ReadFile(ch.Draft)

	switch {
	case err != nil:
		fmt.Fprintf(&b, "\nThe draft does not read now (%v); the checker read the text of sum %s.\n", err, txt.Short12(ch.DraftSum))
	case criteria.Sum(text) != ch.DraftSum:
		fmt.Fprintf(&b, "\nThe draft changed since the check: the checker read the text of sum %s, the file is %s now.\n",
			txt.Short12(ch.DraftSum), txt.Short12(criteria.Sum(text)))
	default:
		fmt.Fprintf(&b, "\nThe draft, whole, as the checker read it (%d bytes, sum %s):\n%s\n", len(text), txt.Short12(ch.DraftSum), text)
	}

	return b.String()
}
