package spending

import (
	"fmt"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/budget"
	"github.com/iamnikolie/zmina/internal/flow"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/spf13/cobra"
)

func init() { commands.Add(cli.GroupOwner, build((*area).flowCommand)) }

func (a *area) flowCommand() *cobra.Command {
	var (
		since  string
		asJSON bool
	)

	c := &cobra.Command{
		Use:   "flow",
		Short: "Time from task creation to integration, checks and repeat reviews by cause, a line per day (--since 7d, --json)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := txt.ParseAge(since)
			if err != nil {
				return err
			}

			c, err := a.LoadCrew()
			if err != nil {
				return err
			}

			now := time.Now()

			days, err := budget.FlowDays(c, now, now.Add(-d))
			if err != nil {
				return err
			}

			if asJSON {
				rows := make([]flow.Row, 0, len(days))

				for _, d := range days {
					rows = append(rows, flow.Row{
						Date: d.Date, Landed: d.Landed, WorkN: d.WorkN, WorkMedianS: int64(d.Work.Seconds()),
						WaitN: d.WaitN, WaitMedianS: int64(d.Wait.Seconds()), WaitP90S: int64(d.WaitP90.Seconds()), RedGates: d.Gates,
						ResultToCloseN: d.ResultToCloseN, ResultToCloseMedianS: int64(d.ResultToClose.Seconds()),
						LeadN: d.LeadN, LeadMedianS: int64(d.Lead.Seconds()), LeadP90S: int64(d.LeadP90.Seconds()),
						RepeatReviews: d.RepeatReviews,
					})
				}

				return a.PrintJSON(rows)
			}

			if len(days) == 0 {
				fmt.Fprintf(a.Out, "no task landed since %s\n", budget.DayStart(now.Add(-d), c.Location()).Format(time.DateOnly))

				return nil
			}

			for _, d := range days {
				fmt.Fprintf(a.Out, "%s  %s\n", d.Date, d.Words())
			}

			return nil
		},
	}

	c.Flags().StringVar(&since, "since", "7d", "from the start of the day this long ago: 12h, 3d (default 7d)")
	c.Flags().BoolVar(&asJSON, "json", false, "JSON output")

	return c
}
