package working

import (
	"context"
	"fmt"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/orgview"
	"github.com/iamnikolie/zmina/internal/coord"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/spf13/cobra"
)

func (a *area) coordConflicts() *cobra.Command {
	var include []string
	var limit int
	var asJSON bool
	c := &cobra.Command{Use: "conflicts", Short: "Check committed tips of parallel local worktrees before either merges", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		if limit < 1 {
			return fmt.Errorf("--limit must be positive")
		}
		if len(include) > 0 {
			if err := a.OwnerHand("coord conflicts"); err != nil {
				return err
			}
		}
		places, err := orgview.CoordPlaces(a.App, include, "", true)
		if err != nil {
			return err
		}
		tasks := map[string]task.Task{}
		var problems []string
		for _, p := range places {
			if p.Err != nil || p.File == "" {
				return fmt.Errorf("conflicts requires a readable local crew, got %q", p.Node+"/"+p.Crew)
			}
			cr, err := crew.Load(p.File)
			if err != nil {
				return err
			}
			ts, bad, err := cli.TaskStore(cr).Scan()
			if err != nil {
				return err
			}
			if len(bad) > 0 {
				problems = append(problems, fmt.Sprintf("%s: %d unreadable tasks", p.Crew, len(bad)))
			}
			for _, t := range ts {
				tasks[p.Node+"/"+p.Crew+"/"+t.ID] = t
			}
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), time.Minute)
		defer cancel()
		report := coord.Parallel(ctx, tasks, limit)
		report.Problems = append(problems, report.Problems...)
		if asJSON {
			return a.PrintJSON(report)
		}
		if report.Retired > 0 {
			fmt.Fprintf(a.Out, "%d closed tasks have neither branch nor checkout and no landing receipt · excluded from live pairs\n", report.Retired)
		}
		for _, problem := range report.Problems {
			fmt.Fprintln(a.Out, "unknown ·", problem)
		}
		for _, p := range report.Pairs {
			fmt.Fprintln(a.Out, p.String())
		}
		fmt.Fprintf(a.Out, "%d branch pairs · committed tips only\n", len(report.Pairs))
		return nil
	}}
	c.Flags().StringArrayVar(&include, "include", nil, "another local crew in shared repositories (repeatable)")
	c.Flags().IntVar(&limit, "limit", 120, "maximum pairs to compare")
	c.Flags().BoolVar(&asJSON, "json", false, "structured branch pairs and incomplete reads")
	return c
}
