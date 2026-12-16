package cmd

import (
	"cmp"
	"fmt"
	"time"

	"github.com/iamnikolie/zmina/internal/autonomy"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/spf13/cobra"
)

func init() { register(groupOwner, (*app).autonomyCommand) }

func (a *app) autonomyCommand() *cobra.Command {
	var asJSON bool
	c := &cobra.Command{Use: "autonomy", Short: "Show today's shared allowance for autonomous tasks and external operations", Args: cobra.NoArgs, RunE: func(_ *cobra.Command, _ []string) error {
		return a.readState(func(s *shift.Shift) error {
			c := s.Crew
			day, err := autonomy.Read(c.StateDir(), s.Now().In(c.Location()))
			if err != nil {
				return err
			}
			if asJSON {
				return a.printJSON(struct {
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

func reserveUnit(c *crew.Crew, now time.Time, by, unit string) error {
	return autonomy.Reserve(c.StateDir(), c.AutonomyBudget, autonomy.Charge{At: now.In(c.Location()), By: cmp.Or(by, "system"), Unit: unit})
}

// The low-level store charges schedules and inbound remote work too. A
// verified owner may assign a local task by hand past the automatic cap.
func (a *app) filingStore(s *shift.Shift) *task.Store {
	store := taskStore(s.Crew)
	if check := store.BeforeAdd; check != nil {
		store.BeforeAdd = func(t task.Task) error {
			if s.By == "hand" && t.By == "hand" && a.ownerHandIn(s, "manual assignment") == nil {
				return nil
			}
			return check(t)
		}
	}
	return store
}
