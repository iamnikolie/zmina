package tasking

import (
	"fmt"
	"time"

	"github.com/iamnikolie/zmina/internal/autonomy"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/spf13/cobra"
)

func init() { commands.Add(cli.GroupOwner, build((*area).autonomyCommand)) }

func (a *area) autonomyCommand() *cobra.Command {
	var asJSON bool
	c := &cobra.Command{Use: "autonomy", Short: "Show today's shared allowance for autonomous tasks and external operations", Args: cobra.NoArgs, RunE: func(_ *cobra.Command, _ []string) error {
		return a.ReadState(func(s *shift.Shift) error {
			c := s.Crew
			day, err := autonomy.Read(c.StateDir(), s.Now().In(c.Location()))
			if err != nil {
				return err
			}
			if asJSON {
				return a.PrintJSON(struct {
					autonomy.Day
					Limit int `json:"limit"`
					Used  int `json:"used"`
				}{day, c.AutonomyBudget, len(day.Charges)})
			}
			if c.AutonomyBudget == 0 {
				fmt.Fprintln(a.Out, "autonomy_budget off")
				return nil
			}
			fmt.Fprintf(a.Out, "%s · %d/%d reserved · %d left\n", day.Date, len(day.Charges), c.AutonomyBudget, max(0, c.AutonomyBudget-len(day.Charges)))
			for _, ch := range day.Charges {
				fmt.Fprintf(a.Out, "%s  %s  %s\n", ch.At.Format(time.TimeOnly), ch.By, ch.Unit)
			}
			return nil
		})
	}}
	c.Flags().BoolVar(&asJSON, "json", false, "include every admission as JSON")
	return c
}
