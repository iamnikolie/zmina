package ruling

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/txt"
)

// The shadow report (see Typed asks in shadow, The shadow report, in the skill reference): per kind, how the rule's verdicts compared with the
// answers of whoever decides today, and whether the kind is ready to be turned on. It only reads the asks: it never turns a kind
// on (the crew file is the owner's), never writes an ask and keeps nothing.

func init() { commands.Add(cli.GroupSetup, build((*area).rulesGroup)) }

// rulesGroup is zmina rules: what the crew's rules did. Its pass, _rules, is the ticker's and stays a command of its own.
func (a *area) rulesGroup() *cobra.Command {
	c := &cobra.Command{
		Use:   "rules",
		Short: "Decisions by rules: how each kind did in shadow (report), and the owner's set and resume",
		Args:  cobra.NoArgs,
	}

	c.AddCommand(a.rulesReportCommand(), a.rulesWaitCommand(), a.rulesSetCommand(), a.rulesResumeCommand())

	return c
}

func (a *area) rulesReportCommand() *cobra.Command {
	var (
		kind, since string
		asJSON      bool
	)

	c := &cobra.Command{
		Use:   "report",
		Short: "Per kind, how the rule's verdicts compared with today's answers in shadow, and ready or not (it turns nothing on)",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if kind != "" && !crew.ValidKind(kind) {
				return fmt.Errorf("--kind %s: no such kind (%s)", kind, crew.KindsWord())
			}

			now := time.Now()

			var from time.Time

			if since != "" {
				d, err := txt.ParseAge(since)
				if err != nil {
					return fmt.Errorf("--since %w", err)
				}

				from = now.Add(-d)
			}

			c, err := a.LoadCrew()
			if err != nil {
				return err
			}

			items, _, err := cli.AskStore(c).Scan()
			if err != nil {
				return err
			}

			return a.printRuleReport(rulework.RuleReports(items, c.Rules, rulework.ReadRulesJournal(c), kind, from, now), asJSON)
		},
	}

	c.Flags().StringVar(&kind, "kind", "", "one kind ("+crew.KindsWord()+")")
	c.Flags().StringVar(&since, "since", "", "only typed asks this recent: 12h, 7d (default: all)")
	c.Flags().BoolVar(&asJSON, "json", false, "JSON output")

	return c
}

func (a *area) printRuleReport(tallies []rulework.RuleTally, asJSON bool) error {
	if asJSON {
		if tallies == nil {
			tallies = []rulework.RuleTally{}
		}

		return a.PrintJSON(struct {
			Kinds []rulework.RuleTally `json:"kinds"`
		}{tallies})
	}

	if len(tallies) == 0 {
		fmt.Fprintln(a.Out, "rules: no shadow data (the crew file sets no kind and no typed ask ran in shadow)")

		return nil
	}

	for _, t := range tallies {
		fmt.Fprint(a.Out, t.Line())
	}

	return nil
}
