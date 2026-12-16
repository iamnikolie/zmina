package working

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/worklist"
	"github.com/iamnikolie/zmina/internal/planning"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/spf13/cobra"
)

func init() { commands.Add(cli.GroupDispatcher, build((*area).planCommand)) }

func (a *area) planCommand() *cobra.Command {
	c := &cobra.Command{Use: "plan", Short: "Compare backward schedules or flag work to reconsider before dispatch"}
	var deadline, from string
	var reserve time.Duration
	var asJSON bool
	compare := &cobra.Command{Use: "compare <brief.json>", Short: "Generate alternate plans and schedule each backwards from the delivery deadline", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := cli.ReadSmallFile(args[0], cmd)
		if err != nil {
			return err
		}
		d, err := time.Parse(time.RFC3339, deadline)
		if err != nil {
			return fmt.Errorf("provide --deadline as RFC3339 with zone: %w", err)
		}
		start := time.Now()
		if from != "" {
			if start, err = time.Parse(time.RFC3339, from); err != nil {
				return fmt.Errorf("--from: %w", err)
			}
		}
		r, err := planning.Compare(raw, start, d, reserve)
		if err != nil {
			return err
		}
		if asJSON {
			return a.PrintJSON(r)
		}
		fmt.Fprintf(a.Out, "%s · deadline %s · finish by %s\n", r.Goal, d.Format(time.RFC3339), r.FinishBy.Format(time.RFC3339))
		for _, p := range r.Plans {
			label := "infeasible"
			if p.Frontier {
				label = "candidate"
			} else if p.Feasible {
				label = "dominated"
			}
			fmt.Fprintf(a.Out, "%s · %s · start %s · slack %s · %d cents · peak risk %d/5 · %d irreversible\n", p.ID, label, p.Start.Format(time.RFC3339), p.Slack.Truncate(time.Second), p.Cost, p.PeakRisk, p.Irreversible)
			if len(p.Missing) > 0 {
				fmt.Fprintln(a.Out, "  missing evidence for", strings.Join(p.Missing, ", "))
			}
			for _, s := range p.Slots {
				fmt.Fprintf(a.Out, "  %s – %s  %s#%d  %s  %s\n", s.Start.Format(time.RFC3339), s.End.Format(time.RFC3339), s.Role, s.Seat, s.Step, s.Method)
			}
		}
		return nil
	}}
	compare.Flags().StringVar(&deadline, "deadline", "", "delivery deadline with zone (RFC3339)")
	compare.Flags().StringVar(&from, "from", "", "earliest start with zone (RFC3339), default now")
	compare.Flags().DurationVar(&reserve, "reserve", 30*time.Minute, "time held back before delivery")
	compare.Flags().BoolVar(&asJSON, "json", false, "include dependencies and evidence for each route")
	var project, url, older string
	var skipJSON bool
	skip := &cobra.Command{Use: "skip [request]", Short: "Suggest possible duplicates, already delivered requests or old parked items for human review", Args: cobra.MaximumNArgs(1), RunE: func(_ *cobra.Command, args []string) error {
		age, err := txt.ParseAge(older)
		if err != nil || age <= 0 {
			return errors.New("--older needs a positive duration such as 14d")
		}
		if len(args) == 1 && strings.TrimSpace(args[0]) == "" {
			return errors.New("empty request")
		}
		crew, err := a.LoadCrew()
		if err != nil {
			return err
		}
		tasks, bad, err := cli.TaskStore(crew).ScanFiles()
		if err != nil {
			return err
		}
		works, wp, err := worklist.WorkStore(crew).Scan()
		if err != nil {
			return err
		}
		items, lp, err := cli.LaterStore(crew).Scan()
		if err != nil {
			return err
		}
		r := planning.Screen(tasks, works, items, strings.Join(args, " "), project, url, time.Now().Add(-age), func(id, rev string) bool {
			_, err := record.Load(crew.StateDir(), "result", id, rev)
			return err == nil
		})
		if n := len(bad) + len(wp) + len(lp); n != 0 {
			r.Problems = []string{fmt.Sprintf("%d unreadable records, results are partial", n)}
		}
		if skipJSON {
			return a.PrintJSON(r)
		}
		fmt.Fprintf(a.Out, "%d records · %d candidates for review · no writes\n", r.Records, len(r.Candidates))
		for _, s := range r.Problems {
			fmt.Fprintln(a.Out, s)
		}
		for _, x := range r.Candidates {
			fmt.Fprintf(a.Out, "%s  %s  %s  %s\n", x.ID, x.Reason, x.Evidence, x.Updated.Format(time.DateOnly))
		}
		return nil
	}}
	skip.Flags().StringVar(&project, "project", "", "match project exactly")
	skip.Flags().StringVar(&url, "url", "", "check an existing reference URL")
	skip.Flags().StringVar(&older, "older", "30d", "parked item review threshold")
	skip.Flags().BoolVar(&skipJSON, "json", false, "report candidate IDs and reasons as JSON")
	c.AddCommand(compare, skip)
	return c
}
