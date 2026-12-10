package cmd

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/criteria"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/todoflow"
)

// Drafts accepted by criteria (see Rules, A kind read by meaning, in the skill reference). A role asks a typed question about a draft it wrote:
// zmina todo add --rule criteria:<kind> --draft <path>. The ask open is the draft's mark: its readers see it is not accepted yet
// (zmina criteria drafts). The rules' pass runs zmina's checker on it (the other model family than the author's, the owner's
// latest criteria and the draft alone) and reads the check as the rule's facts. In shadow it is measured as any typed ask. On, by
// the owner's hand, a yes accepts the draft: the ask closes by the rule (the mark goes), and a decided item lands for his digest;
// the first ten accepted since the kind was last resumed, and one of each five after (drawn at random), go to him in full as a look
// instead, at once (a decide) while rules.pings allows that day. His answer in words to a sample, or his redo of the decided item,
// demotes the kind.

// sampleFirst is how many drafts a rule accepts, from the kind's start or its last resume, that all go to the owner as samples;
// after them, one of every sampleEvery does, which one drawn as they come.
const (
	sampleFirst = 10
	sampleEvery = 5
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
		if _, err := taskStore(c).Get(ask.Task); err != nil {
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

// criteriaStoreOf is the crew's criteria and their checks.
func criteriaStoreOf(c *crew.Crew) criteria.Store { return criteria.Store{Dir: c.Layout().Criteria()} }

// checkCriteria warns of each kind whose latest criteria version the owner's zmina criteria set did not write (a file written
// or rewritten by another hand): no rule holds a draft to it, every ask of the kind goes to the owner. Nothing when every kind's
// latest is his, or none is written.
func checkCriteria(c *crew.Crew, add func(name, level, format string, args ...any)) {
	store := criteriaStoreOf(c)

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

// criteriaGather runs zmina's checker on the draft a typed ask of a kind read by meaning names, and reads what the rule needs: the
// check (nil when none ran), the kind's latest version, the version file's sum now, the draft's sum now, and the earlier checks of
// the same text under the same version that failed. It runs with no lock but the rules' own: the checker may take minutes.
func (a *app) criteriaGather(ctx context.Context, c *crew.Crew, held asks.Ask, now time.Time) (rule.CriteriaFacts, *criteria.Check) {
	f := rule.CriteriaFacts{Decide: held.Class == asks.Decide, Security: held.Security, Asked: held.Rule.DraftSum}
	k, _ := rule.MeaningOf(held.Rule.Kind)
	store := criteriaStoreOf(c)

	if v, err := store.Latest(k); err == nil {
		f.Latest, f.NotOwners = v.N, store.Owned(v)
	}

	if text, err := os.ReadFile(held.Rule.Draft); err == nil {
		f.Now = criteria.Sum(text)
	}

	// Criteria the owner's set did not write are no one's to hold a draft to: no checker is paid to read them.
	if f.NotOwners != "" {
		f.NoCheck = k + " v" + strconv.Itoa(f.Latest) + " is not the owner's: " + f.NotOwners

		return f, nil
	}

	ask, why := criteriaAuthor(c, held)
	if why != "" {
		f.NoCheck = why

		return f, nil
	}

	ask.Kind, ask.Draft, ask.By, ask.Task, ask.AskID, ask.At = k, held.Rule.Draft, "zmina rules", held.Task, held.ID, now
	ask.Budget, ask.Namespace = criteria.DefaultBudget, crew.ExpandHome(c.Namespace)

	run := a.checker
	if run == nil {
		run = criteria.Exec
	}

	ch, err := store.Hold(ctx, ask, run)

	switch {
	case errors.Is(err, criteria.ErrNone):
		f.NoCheck = k + " has no criteria"

		return f, nil
	case err != nil:
		f.NoCheck = err.Error()

		return f, nil
	}

	if text, err := os.ReadFile(held.Rule.Draft); err == nil {
		f.Now = criteria.Sum(text)
	}

	if v, err := store.Latest(k); err == nil {
		f.Latest, f.NotOwners = v.N, store.Owned(v)
	}

	cc := &rule.CriteriaCheck{N: ch.N, Version: ch.Version, Sum: ch.Sum, DraftSum: ch.DraftSum, Outcome: ch.Outcome, Problem: ch.Problem,
		Items: len(ch.Results), Family: string(ch.Family), AuthorFamily: string(ch.AuthorFamily), Author: ch.Author, Bounds: ch.Bounds}

	if v, err := store.Get(k, ch.Version); err == nil {
		cc.VersionSum = v.Sum
	}

	for _, r := range ch.Failed() {
		cc.Failed = append(cc.Failed, r.N)
	}

	f.Check = cc

	if earlier, err := store.Checks(k); err == nil {
		for _, e := range earlier {
			if e.N < ch.N && e.Version == ch.Version && e.DraftSum == ch.DraftSum && e.Outcome == criteria.Fail {
				f.EarlierMisses++
			}
		}
	}

	return f, &ch
}

// criteriaAuthor is whose draft it is, as the checker is asked: the role that asked (a draft is its own author's ask) and its
// model family. A draft the owner's hand asked about has no author to set the checker's family by: no check runs.
func criteriaAuthor(c *crew.Crew, held asks.Ask) (criteria.Ask, string) {
	author := roleOf(held.Role)
	if author == "" || author == "zmina" {
		return criteria.Ask{}, "the draft's author is no role of the crew (" + dash(held.Role) + ")"
	}

	r, err := c.Role(seatBase(author))
	if err != nil {
		return criteria.Ask{}, "the draft's author " + author + " is no role of the crew"
	}

	ask := criteria.Ask{Author: author, AuthorFamily: criteria.Claude}
	if r.IsCodex() {
		ask.AuthorFamily = criteria.Codex
	}

	return ask, ""
}

// takeCriteria is a meaning rule's yes, on, while the ask waits: with the ledger held, the check is read again against the files (the
// version file still the text it read, the draft still the text it read), the kind's latest version is still the one it read, and
// rules.json reads; only then is the ask closed by the rule, the draft accepted. A decided item lands for the owner's digest, or, for
// the first ten accepted since the kind's start or last resume and one of each five after, a look that shows him the draft in full,
// at once while rules.pings allows that day. It says why it took nothing, "" when it took it. The caller holds the state lock.
func takeCriteria(s *shift.Shift, ask asks.Ask, ch *criteria.Check, stop func(string) error) (string, error) {
	if ch == nil {
		return "no check ran", nil
	}

	store := criteriaStoreOf(s.Crew)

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

	j := readRulesJournal(s.Crew)
	if j.unread {
		return "rules.json does not read", nil
	}

	items, _, err := s.Asks.Scan()
	if err != nil {
		return "", err
	}

	n, _ := acceptedSince(items, ask.Rule.Kind, resumedAt(j, ask.Rule.Kind))
	n++

	if err := ruleIntent(s, ask, rulesEntry{N: n}); err != nil {
		return "", err
	}

	closed, err := askStore(s.Crew).CloseBy(ask.ID, asks.Yes, "", ruleVersion(ask.Rule), s.Now())
	if err != nil {
		return "", err
	}

	if err := stop("effect"); err != nil {
		return "", err
	}

	if err := criteriaRecorded(s, closed, ch, n); err != nil {
		return "", err
	}

	return "", ruleEnd(s, ask.Rule.Kind, ask.ID, ruleTaken, "")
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

	by := ruleVersion(closed.Rule)
	draft := ch.Draft
	met := fmt.Sprintf("%d of %d criteria of %s v%d met (check %d, checker %s for %s, %s)", len(ch.Results), len(ch.Results), ch.Kind,
		ch.Version, ch.N, ch.Family, ch.Author, ch.AuthorFamily)

	tk := ruleTake{
		Title: "Accepted the " + ch.Kind + " draft " + filepath.Base(draft) + " by rule",
		Did:   "Accepted the " + ch.Kind + " draft " + draft + ": " + met,
		Why:   "accepted no. " + strconv.Itoa(n) + " of the kind since its start or last resume",
		Short: fmt.Sprintf("%s draft %s accepted (no. %d)", ch.Kind, draft, n),
		Told:  "your draft " + draft + " is accepted: " + met + ".",
	}

	_, samples := acceptedSince(items, closed.Rule.Kind, resumedAt(readRulesJournal(s.Crew), closed.Rule.Kind))

	if sampled(n, sampleTaken(n, samples), rand.IntN) {
		tk.Sample = true
		tk.Class = asks.Look

		// rules.pings as the owner's hand last wrote it: a cap raised by anyone else reads as none.
		if pings, _ := rulePings(s.Crew); samplesAtOnce(items, s.Now()) < pings {
			tk.Class = asks.Decide
		}

		tk.Title = "Look: " + ch.Kind + " draft " + filepath.Base(draft) + " accepted by rule (no. " + strconv.Itoa(n) + ")"
		tk.Full = sampleText(*ch, closed, n, by)
	}

	return ruleRecordedOnce(s, closed, tk)
}

// sampled reports whether the n-th draft a rule accepted goes to the owner as a sample: each of the first ten, then one of each
// five after (11-15, 16-20, ...), drawn as they come so that the count tells no role which draft he reads: none when taken (one
// of n's five was a sample already), else one chance in the drafts left in the five, the last of them sure. draw(k) is a random
// number in [0, k).
func sampled(n int, taken bool, draw func(int) int) bool {
	switch {
	case n <= sampleFirst:
		return true
	case taken:
		return false
	}

	return draw(sampleEvery-(n-sampleFirst-1)%sampleEvery) == 0
}

// sampleTaken reports whether one of the five the n-th accepted draft is in was a sample already, out of the samples the rule
// added since the kind's start or last resume: one a five after the first ten.
func sampleTaken(n, samples int) bool {
	return n > sampleFirst && samples > sampleFirst+(n-sampleFirst-1)/sampleEvery
}

// acceptedSince is how many drafts the rule of kind accepted at or after since (the decided items and the samples it added), and
// how many of them were samples.
func acceptedSince(items []asks.Ask, kind string, since time.Time) (int, int) {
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

// resumedAt is when kind was last resumed (zero: never): the count of accepted drafts starts again there, the first ten sampled
// again.
func resumedAt(j rulesJournal, kind string) time.Time {
	for _, e := range slices.Backward(j.Entries) {
		if e.Kind == kind && e.What == ruleResumed {
			return e.At
		}
	}

	return time.Time{}
}

// samplesAtOnce is how many samples of accepted drafts went to the owner at once (decides) in the 24 hours before now, every kind
// read by meaning together: rules.pings caps them.
func samplesAtOnce(items []asks.Ask, now time.Time) int {
	n := 0

	for _, it := range items {
		if it.Rule.Sampled() && it.Class == asks.Decide && it.Created.After(now.Add(-24*time.Hour)) {
			n++
		}
	}

	return n
}

// sampleText is a sample as the owner reads it: what was accepted and by which check, each criterion the checker answered with
// its quote, how to answer, and the draft whole as the checker read it.
func sampleText(ch criteria.Check, closed asks.Ask, n int, by string) string {
	var b strings.Builder

	fmt.Fprintf(&b, "%s accepted the %s draft %s answering %s (accepted no. %d; the first %d come to you, then one of each %d, "+
		"drawn at random). Criteria v%d %s, check %d by a %s checker for %s (%s):\n", by, ch.Kind, ch.Draft, closed.ID, n, sampleFirst, sampleEvery,
		ch.Version, short12(ch.Sum), ch.N, ch.Family, ch.Author, ch.AuthorFamily)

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
		fmt.Fprintf(&b, "\nThe draft does not read now (%v); the checker read the text of sum %s.\n", err, short12(ch.DraftSum))
	case criteria.Sum(text) != ch.DraftSum:
		fmt.Fprintf(&b, "\nThe draft changed since the check: the checker read the text of sum %s, the file is %s now.\n",
			short12(ch.DraftSum), short12(criteria.Sum(text)))
	default:
		fmt.Fprintf(&b, "\nThe draft, whole, as the checker read it (%d bytes, sum %s):\n%s\n", len(text), short12(ch.DraftSum), text)
	}

	return b.String()
}

// criteriaDraftsCommand lists the drafts typed asks named, each with its mark: a draft while its ask is open, accepted once a rule or
// whoever decides took it, not accepted when it was answered otherwise; changed since when the file is no longer the text asked about.
func (a *app) criteriaDraftsCommand() *cobra.Command {
	var (
		kind string
		all  bool
	)

	c := &cobra.Command{
		Use:   "drafts [<path>] [--kind <kind>] [--all]",
		Short: "The drafts typed asks are about, each marked draft, accepted or not accepted (open ones; --all every one; a path: its asks)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			var path string

			if len(args) == 1 {
				p, err := filepath.Abs(args[0])
				if err != nil {
					return err
				}

				path, all = p, true
			}

			return a.readState(func(s *shift.Shift) error {
				items, _, err := askStore(s.Crew).Scan()
				if err != nil {
					return err
				}

				slices.SortStableFunc(items, func(x, y asks.Ask) int { return y.Created.Compare(x.Created) })

				// The owner's answer in words to a sample, or his redo of the decided item, says a draft the rule accepted is not.
				redone := map[string]string{}

				for _, it := range items {
					if r := it.Rule; r != nil && r.Of != "" && r.Mode == asks.RuleOn && it.State == asks.Answered &&
						(it.Kind == asks.Decided || r.Sampled()) {
						redone[r.Of] = it.ID
					}
				}

				shown := 0

				for _, it := range items {
					r := it.Rule
					if r == nil || r.Draft == "" || r.Of != "" || (kind != "" && r.Kind != rule.Meaning(kind)) ||
						(path != "" && r.Draft != path) || (!all && !it.Open()) {
						continue
					}

					fmt.Fprintln(a.out, draftLine(it, redone[it.ID], s.Now()))

					shown++
				}

				if shown == 0 {
					fmt.Fprintln(a.out, "no drafts (a role marks one with zmina todo add --rule criteria:<kind> --draft <path>)")
				}

				return nil
			})
		},
	}

	c.Flags().StringVar(&kind, "kind", "", "one criteria kind (card for criteria:card)")
	c.Flags().BoolVar(&all, "all", false, "every draft, accepted and not accepted too")

	return c
}

// draftLine is one draft as criteria drafts prints it: the ask, the kind, the mark, the path, changed since or gone, and its age.
// redone is the owner's answer that said the rule's acceptance was wrong, when there is one.
func draftLine(it asks.Ask, redone string, now time.Time) string {
	r := it.Rule

	mark := draftMark(it)
	if redone != "" {
		mark = "not accepted (the owner on " + redone + ")"
	}

	switch text, err := os.ReadFile(r.Draft); {
	case err != nil:
		mark += " · gone"
	case criteria.Sum(text) != r.DraftSum:
		mark += " · changed since"
	}

	return fmt.Sprintf("%s  %s  %s  %s  %s", it.ID, r.Kind, mark, r.Draft, age(max(now.Sub(it.Created), 0)))
}

// draftMark is a draft's mark as its ask stands: open, a draft; taken (a yes, by a rule, an answer or a lapse that took the
// recommendation; a role's decided item the owner did not redo), accepted, and by whom; otherwise not accepted.
func draftMark(it asks.Ask) string {
	switch {
	case it.Kind == asks.Decided && it.State == asks.Answered:
		return "not accepted (the owner redid it)"
	case it.Kind == asks.Decided:
		return "accepted by " + todoflow.BaseRole(it.Role)
	case it.Open():
		return "draft"
	case it.State != asks.Yes:
		return "not accepted"
	case it.ClosedBy == "":
		return "accepted (its recommendation, unanswered)"
	}

	return "accepted by " + it.ClosedBy
}

// criteriaChecksCommand lists a kind's checks. A check zmina ran for a typed ask still open in shadow shows no outcome: the verdict
// it leads to is kept from whoever answers that ask until it is answered.
func (a *app) criteriaChecksCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "checks <kind>",
		Short: "List a kind's checks: number, age, criteria version, outcome, criteria met, author and checker, the ask it ran for",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := criteria.CheckKind(args[0]); err != nil {
				return err
			}

			return a.readState(func(s *shift.Shift) error {
				checks, err := criteriaStoreOf(s.Crew).Checks(args[0])
				if err != nil {
					return err
				}

				if len(checks) == 0 {
					fmt.Fprintln(a.out, "no checks of "+args[0])

					return nil
				}

				for _, ch := range slices.Backward(checks) {
					fmt.Fprintln(a.out, criteriaCheckRow(s, ch))
				}

				return nil
			})
		},
	}
}

// criteriaCheckRow is one check as criteria checks prints it.
func criteriaCheckRow(s *shift.Shift, ch criteria.Check) string {
	outcome := fmt.Sprintf("%s, %d of %d met", ch.Outcome, len(ch.Results)-len(ch.Failed()), len(ch.Results))
	if ch.Outcome == criteria.Error {
		outcome = "error: " + clip(oneLine(ch.Problem), 80)
	}

	of := ""

	if ch.Ask != "" {
		of = " · " + ch.Ask

		if it, err := askStore(s.Crew).Get(ch.Ask); err == nil && it.RuleHidden() {
			outcome = "outcome kept until " + ch.Ask + " is answered"
		}
	}

	if ch.Task != "" {
		of += " · " + ch.Task
	}

	return fmt.Sprintf("%d  %s  v%d  %s  %s (%s) by %s%s  %s", ch.N, age(max(s.Now().Sub(ch.At), 0)), ch.Version, outcome, ch.Author,
		ch.AuthorFamily, ch.Family, of, ch.Draft)
}
