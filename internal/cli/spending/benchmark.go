package spending

import (
	"errors"
	"fmt"
	"time"

	"github.com/iamnikolie/zmina/internal/benchmark"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/budget"
	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/usage"
	"github.com/spf13/cobra"
)

func init() { commands.Add(cli.GroupOwner, build((*area).benchmarkCommand)) }

func (a *area) benchmarkCommand() *cobra.Command {
	c := &cobra.Command{Use: "benchmark", Short: "Compare roles, models and team strategies on matched work"}
	var since string
	history := &cobra.Command{Use: "history", Short: "Summarize comparable closed tasks and show excluded work as JSON", Args: cobra.NoArgs, RunE: func(_ *cobra.Command, _ []string) error {
		d, err := txt.ParseAge(since)
		if err != nil {
			return err
		}
		crew, err := a.LoadCrew()
		if err != nil {
			return err
		}
		prices, err := cost.Load(budget.PricesPath())
		if err != nil {
			return err
		}
		from := time.Now().Add(-d)
		tasks, bad, err := cli.TaskStore(crew).ScanFiles()
		if err != nil {
			return err
		}
		cells, problems := usage.Cells([]usage.Crew{{Key: crew.Name, Path: crew.Path}}, "", from, prices)
		report := benchmark.Match(tasks, cells, from)
		if len(bad) != 0 {
			problems = append(problems, fmt.Sprintf("%d unreadable tasks", len(bad)))
		}
		report.Problems = problems
		return a.PrintJSON(report)
	}}
	history.Flags().StringVar(&since, "since", "30d", "look back for complete task windows")
	var repeat int
	var timeout time.Duration
	run := &cobra.Command{Use: "run <suite.json> -- <adapter> [args...]", Short: "Run each candidate on the same fixtures, compare against held-out answers", Args: cobra.MinimumNArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		if cmd.ArgsLenAtDash() != 1 {
			return errors.New("pass the adapter command after --")
		}
		if err := a.OwnerHand("benchmark run"); err != nil {
			return err
		}
		raw, err := cli.ReadSmallFile(args[0], cmd)
		if err != nil {
			return err
		}
		s, err := benchmark.Parse(raw)
		if err != nil {
			return err
		}
		runner, err := benchmark.Program(args[1:])
		if err != nil {
			return err
		}
		out, err := benchmark.Run(cmd.Context(), s, repeat, timeout, runner)
		if err != nil {
			return err
		}
		if err = a.PrintJSON(out); err != nil {
			return err
		}
		for _, tr := range out.Trials {
			if tr.Error != "" {
				return errors.New("incomplete trial results, see errors in report")
			}
		}
		return nil
	}}
	run.Flags().IntVar(&repeat, "repeat", 1, "repetitions per case and variant")
	run.Flags().DurationVar(&timeout, "timeout", time.Minute, "deadline per trial")
	c.AddCommand(history, run)
	return c
}
