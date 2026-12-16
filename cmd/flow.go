package cmd

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/flow"
	"github.com/iamnikolie/zmina/internal/txt"
)

// flowLookback includes earlier task creation, handoff and send-back events in the measurements.
const flowLookback = 7 * 24 * time.Hour

// flowDays is the flow of the days from the start of `from` (a day of the crew's zone) to the end of today.
func flowDays(c *crew.Crew, now, from time.Time) ([]flow.Day, error) {
	loc := c.Location()
	from = dayStart(from, loc)
	end := dayStart(now, loc).AddDate(0, 0, 1)

	evs, err := cli.EventLog(c).Read(events.Filter{Since: from.Add(-flowLookback)})
	if err != nil {
		return nil, err
	}

	return flow.Compute(evs, from, end, loc), nil
}

// dayStart is midnight at the start of t's day in loc.
func dayStart(t time.Time, loc *time.Location) time.Time {
	t = t.In(loc)

	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
}

// flowLine carries today's measures in ls. It stays empty when nothing landed today or the log is unavailable.
func flowLine(c *crew.Crew, now time.Time) string {
	days, err := flowDays(c, now, now)
	if err != nil {
		return ""
	}

	for _, d := range days {
		if d.Date == now.In(c.Location()).Format(time.DateOnly) && d.Landed > 0 {
			return "flow today: " + d.Words()
		}
	}

	return ""
}

// flowRow is a day of the flow in JSON: durations in seconds, with how many tasks each was measured on.
type flowRow struct {
	Date                 string              `json:"date"`
	Landed               int                 `json:"landed"`
	WorkN                int                 `json:"work_n"`
	WorkMedianS          int64               `json:"work_median_s"`
	WaitN                int                 `json:"wait_n"`
	WaitMedianS          int64               `json:"wait_median_s"`
	WaitP90S             int64               `json:"wait_p90_s"`
	RedGates             int                 `json:"red_gates"`
	ResultToCloseN       int                 `json:"result_to_close_n"`
	ResultToCloseMedianS int64               `json:"result_to_close_median_s"`
	LeadN                int                 `json:"lead_n"`
	LeadMedianS          int64               `json:"lead_median_s"`
	LeadP90S             int64               `json:"lead_p90_s"`
	RepeatReviews        []flow.RepeatReview `json:"repeat_reviews,omitempty"`
}

func init() { register(groupOwner, (*app).flowCommand) }

func (a *app) flowCommand() *cobra.Command {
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

			days, err := flowDays(c, now, now.Add(-d))
			if err != nil {
				return err
			}

			if asJSON {
				rows := make([]flowRow, 0, len(days))

				for _, d := range days {
					rows = append(rows, flowRow{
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
				fmt.Fprintf(a.Out, "no task landed since %s\n", dayStart(now.Add(-d), c.Location()).Format(time.DateOnly))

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
