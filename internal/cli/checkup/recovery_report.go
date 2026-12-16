package checkup

import (
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/pass"
	"github.com/iamnikolie/zmina/internal/recovery"
	"github.com/iamnikolie/zmina/internal/txt"
)

func init() { commands.Add(cli.GroupOwner, build((*area).recoveryReportCommand)) }

func (a *area) recoveryReportCommand() *cobra.Command {
	var since, within, candidate, until string
	var jsonOutput bool
	run := func(replay bool) error {
		age, err := txt.ParseAge(since)
		if err != nil || age <= 0 {
			return fmt.Errorf("--since needs a positive duration such as 7d")
		}
		window, err := txt.ParseAge(within)
		if err != nil || window < time.Second {
			return fmt.Errorf("--within needs at least one second")
		}
		// loadCrew also records crew-file edits. Offline reports must not
		// change history, register a claim or discover an external service.
		c, err := crew.Load(a.CrewPath())
		if err != nil {
			return err
		}
		now := time.Now()
		if until != "" {
			now, err = time.Parse(time.RFC3339, until)
			if err != nil {
				return fmt.Errorf("--until needs an RFC3339 timestamp: %w", err)
			}
		}
		from := now.Add(-age)
		evs, err := cli.EventLog(c).Read(events.Filter{Since: from.Add(-30 * 24 * time.Hour)})
		if err != nil {
			return err
		}
		if replay {
			current := pass.RulesOf(c)
			var proposal *pass.Rules
			if candidate != "" {
				raw, err := os.ReadFile(candidate)
				if err != nil {
					return err
				}
				copyRules := current
				copyRules.Dispatch, err = c.ProposedDispatch(raw)
				if err != nil {
					return fmt.Errorf("dispatch candidate: %w", err)
				}
				proposal = &copyRules
			}
			report := pass.Replay(evs, c.Dispatcher, current, proposal, from, now)
			if jsonOutput {
				return a.PrintJSON(report)
			}
			printReplay(a.Out, report)
			return nil
		}
		report := recovery.Analyze(evs, from, now, window)
		if jsonOutput {
			return a.PrintJSON(report)
		}
		fmt.Fprintf(a.Out, "Local task progress within %s of each action (%s to %s)\n", window, from.Format(time.RFC3339), now.Format(time.RFC3339))
		if len(report.Totals) == 0 {
			fmt.Fprintln(a.Out, "No recorded interventions.")
		}
		for _, n := range report.Totals {
			fmt.Fprintf(a.Out, "%-9s %d progressed, %d without recorded progress, %d pending, %d superseded, %d unbound\n",
				n.Kind, n.Progress, n.NoProgress, n.Pending, n.Superseded, n.Unbound)
		}
		fmt.Fprintln(a.Out, "Progress requires a new checkpoint, result or close for the same task and role. Timing alone cannot establish cause.")
		for _, c := range report.Causes {
			fmt.Fprintf(a.Out, "%-28s %d cases, %d events, %d linked symptoms, %d without a case key\n", c.Cause, c.Cases, c.Events, c.Linked, c.Unbound)
		}
		return nil
	}
	root := &cobra.Command{
		Use: "recovery", Short: "Check task progress after interventions and group recurring incidents",
		Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error { return run(false) },
	}
	root.PersistentFlags().StringVar(&since, "since", "7d", "look back this long in the local event log")
	root.PersistentFlags().StringVar(&until, "until", "", "end of the measured interval, exclusive (RFC3339, default now)")
	root.PersistentFlags().BoolVar(&jsonOutput, "json", false, "JSON report with per-task evidence")
	root.Flags().StringVar(&within, "within", "1h", "allow this long for task progress")
	replay := &cobra.Command{
		Use: "replay", Short: "Replay standing orders on recorded dispatcher batches without running commands or a model",
		Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error { return run(true) },
	}
	replay.Flags().StringVar(&candidate, "candidate", "", "YAML file containing a proposed dispatch block")
	root.AddCommand(replay)
	return root
}

func replayCounts(counts map[string]int) string {
	if len(counts) == 0 {
		return "none"
	}
	var out []string
	for _, k := range slices.Sorted(maps.Keys(counts)) {
		out = append(out, fmt.Sprintf("%s %d", k, counts[k]))
	}
	return strings.Join(out, ", ")
}

func printReplay(out io.Writer, r pass.ReplayReport) {
	fmt.Fprintf(out, "%d dispatcher batches, %d with structured parts. Recorded steps across the same window: %s (%d unparsed).\n",
		r.Batches, r.WithParts, replayCounts(r.Recorded), r.Unparsed)
	printRules := func(label string, d pass.Decisions) {
		fmt.Fprintf(out, "%s steps: %s. Matched orders: %s. %d refused, %d suppressed, %d seen only, %d batches left for a model.\n",
			label, replayCounts(d.Steps), replayCounts(d.Orders), d.Refused, d.Suppressed, d.SeenOnly, d.NeedsModel)
	}
	printRules("Current", r.Current)
	if r.Candidate != nil {
		printRules("Proposed", *r.Candidate)
		fmt.Fprintf(out, "%d batches would change under the proposed orders.\n", r.Changed)
	}
	fmt.Fprintln(out, "Local simulation assumes successful commands and no model steps. Recorded actions have no reliable batch link.")
}
