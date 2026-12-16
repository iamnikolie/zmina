package ruling

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/criteria"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/todoflow"
	"github.com/iamnikolie/zmina/internal/txt"
)

// Drafts accepted by criteria (see Rules, A kind read by meaning, in the skill reference). A role asks a typed question about a draft it wrote:
// zmina todo add --rule criteria:<kind> --draft <path>. The ask open is the draft's mark: its readers see it is not accepted yet
// (zmina criteria drafts). The rules' pass runs zmina's checker on it (the other model family than the author's, the owner's
// latest criteria and the draft alone) and reads the check as the rule's facts. In shadow it is measured as any typed ask. On, by
// the owner's hand, a yes accepts the draft: the ask closes by the rule (the mark goes), and a decided item lands for his digest;
// the first ten accepted since the kind was last resumed, and one of each five after (drawn at random), go to him in full as a look
// instead, at once (a decide) while rules.pings allows that day. His answer in words to a sample, or his redo of the decided item,
// demotes the kind.

// criteriaGather runs zmina's checker on the draft a typed ask of a kind read by meaning names, and reads what the rule needs: the
// check (nil when none ran), the kind's latest version, the version file's sum now, the draft's sum now, and the earlier checks of
// the same text under the same version that failed. It runs with no lock but the rules' own: the checker may take minutes.
func (a *area) criteriaGather(ctx context.Context, c *crew.Crew, held asks.Ask, now time.Time) (rule.CriteriaFacts, *criteria.Check) {
	f := rule.CriteriaFacts{Decide: held.Class == asks.Decide, Security: held.Security, Asked: held.Rule.DraftSum}
	k, _ := rule.MeaningOf(held.Rule.Kind)
	store := rulework.CriteriaStoreOf(c)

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

	ask, why := rulework.CriteriaAuthor(c, held)
	if why != "" {
		f.NoCheck = why

		return f, nil
	}

	ask.Kind, ask.Draft, ask.By, ask.Task, ask.AskID, ask.At = k, held.Rule.Draft, "zmina rules", held.Task, held.ID, now
	ask.Budget, ask.Namespace = criteria.DefaultBudget, crew.ExpandHome(c.Namespace)

	run := a.Checker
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

// criteriaDraftsCommand lists the drafts typed asks named, each with its mark: a draft while its ask is open, accepted once a rule or
// whoever decides took it, not accepted when it was answered otherwise; changed since when the file is no longer the text asked about.
func (a *area) criteriaDraftsCommand() *cobra.Command {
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

			return a.ReadState(func(s *shift.Shift) error {
				items, _, err := cli.AskStore(s.Crew).Scan()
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

					fmt.Fprintln(a.Out, draftLine(it, redone[it.ID], s.Now()))

					shown++
				}

				if shown == 0 {
					fmt.Fprintln(a.Out, "no drafts (a role marks one with zmina todo add --rule criteria:<kind> --draft <path>)")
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

	return fmt.Sprintf("%s  %s  %s  %s  %s", it.ID, r.Kind, mark, r.Draft, txt.Age(max(now.Sub(it.Created), 0)))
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
func (a *area) criteriaChecksCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "checks <kind>",
		Short: "List a kind's checks: number, age, criteria version, outcome, criteria met, author and checker, the ask it ran for",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := criteria.CheckKind(args[0]); err != nil {
				return err
			}

			return a.ReadState(func(s *shift.Shift) error {
				checks, err := rulework.CriteriaStoreOf(s.Crew).Checks(args[0])
				if err != nil {
					return err
				}

				if len(checks) == 0 {
					fmt.Fprintln(a.Out, "no checks of "+args[0])

					return nil
				}

				for _, ch := range slices.Backward(checks) {
					fmt.Fprintln(a.Out, criteriaCheckRow(s, ch))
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
		outcome = "error: " + txt.Clip(cli.OneLine(ch.Problem), 80)
	}

	of := ""

	if ch.Ask != "" {
		of = " · " + ch.Ask

		if it, err := cli.AskStore(s.Crew).Get(ch.Ask); err == nil && it.RuleHidden() {
			outcome = "outcome kept until " + ch.Ask + " is answered"
		}
	}

	if ch.Task != "" {
		of += " · " + ch.Task
	}

	return fmt.Sprintf("%d  %s  v%d  %s  %s (%s) by %s%s  %s", ch.N, txt.Age(max(s.Now().Sub(ch.At), 0)), ch.Version, outcome, ch.Author,
		ch.AuthorFamily, ch.Family, of, ch.Draft)
}
