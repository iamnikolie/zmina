package shifting

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/watch"
)

func init() { commands.Add(cli.GroupPlumbing, build((*area).watchCommand)) }

func (a *area) watchCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "watch",
		Short: "Watches: periodic detectors the ticker runs; each queues notes for the dispatcher, a scout makes tasks (ls, run, ack, baseline, forget, resume)",
	}

	c.AddCommand(a.watchLsCommand(), a.watchRunCommand(), a.watchAckCommand(), a.watchBaselineCommand(),
		a.watchForgetCommand())

	return c
}

func (a *area) watchLsCommand() *cobra.Command {
	var asJSON bool

	c := &cobra.Command{
		Use:   "ls",
		Short: "Each watch: kind, every, last run, next run, keys, held, pending acks, the last notes and drops",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.ReadState(func(s *shift.Shift) error {
				views := s.WatchViews()
				if asJSON {
					return a.PrintJSON(views)
				}

				if len(views) == 0 {
					fmt.Fprintln(a.Out, "no watches; add them under watch: in", s.Crew.Path)

					return nil
				}

				w := tabwriter.NewWriter(a.Out, 0, 0, 2, ' ', 0)
				fmt.Fprintln(w, "WATCH\tKIND\tEVERY\tLAST RUN\tNEXT\tKEYS\tHELD\tPENDING")

				for _, v := range views {
					fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%d\t%d\t%d\n", v.Name, v.Kind, v.Every, lastRun(v), nextRun(v),
						v.Keys, v.Pending, v.Unacked)
				}

				if err := w.Flush(); err != nil {
					return err
				}

				for _, v := range views {
					if v.Scout != nil {
						fmt.Fprintf(a.Out, "\n%s\n", cli.ScoutLine(v.Name, v.Scout))
					}

					if v.LastError != "" {
						fmt.Fprintf(a.Out, "\n%s failed (%d in a row): %s\n", v.Name, v.Failures, v.LastError)
					}

					if len(v.Waiting) > 0 {
						fmt.Fprintf(a.Out, "\n%s, waiting on an ack:\n", v.Name)

						for _, k := range v.Waiting {
							fmt.Fprintf(a.Out, "  %s  since %s  %s\n", k.Key, k.Since.In(s.Crew.Location()).Format("Mon 15:04"), k.Line())
						}
					}

					if len(v.Recent) > 0 {
						fmt.Fprintf(a.Out, "\n%s, last notes and drops:\n  %s\n", v.Name, strings.Join(v.Recent, "\n  "))
					}
				}

				return nil
			})
		},
	}

	c.Flags().BoolVar(&asJSON, "json", false, "JSON output")

	return c
}

func (a *area) watchRunCommand() *cobra.Command {
	var dryRun bool

	c := &cobra.Command{
		Use:   "run <watch>",
		Short: "One run now; --dry-run prints every event with its fate and writes nothing",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if dryRun {
				return a.dryRun(args[0])
			}

			return a.runOne(args[0], false)
		},
	}

	c.Flags().BoolVar(&dryRun, "dry-run", false, "print every event with its fate; write nothing")

	return c
}

func (a *area) watchAckCommand() *cobra.Command {
	var all bool

	c := &cobra.Command{
		Use:   "ack <watch> [key|url...]",
		Short: "The dispatcher has the note: stop saying these keys again (a key, or a note's url for all its keys; --all)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if all == (len(args) > 1) {
				return fmt.Errorf("name keys or urls to ack, or --all")
			}

			return a.WithState(func(s *shift.Shift) error {
				acked, err := s.AckWatch(args[0], args[1:], all, s.By)
				if err != nil {
					return err
				}

				if len(acked) == 0 {
					fmt.Fprintf(a.Out, "%s: nothing waits on an ack\n", args[0])

					return nil
				}

				fmt.Fprintf(a.Out, "%s: acked %s\n", args[0], strings.Join(acked, ", "))

				return nil
			})
		},
	}

	c.Flags().BoolVar(&all, "all", false, "ack every key of the watch that waits")

	return c
}

func (a *area) watchBaselineCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "baseline <watch>",
		Short: "Record what the source reports now without noting it",
		Args:  cobra.ExactArgs(1),
		RunE:  func(cmd *cobra.Command, args []string) error { return a.runOne(args[0], true) },
	}
}

func (a *area) watchForgetCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "forget <watch> [key]",
		Short: "Drop stored fingerprints (one key or all), so the next run notes them again",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			key := ""
			if len(args) == 2 {
				key = args[1]
			}

			return a.WithState(func(s *shift.Shift) error {
				n, err := s.ForgetWatch(args[0], key)
				if err != nil {
					return err
				}

				fmt.Fprintf(a.Out, "%s: forgot %d keys\n", args[0], n)

				return nil
			})
		},
	}
}

// runOne runs one watch by hand: begun and finished under the lock, its source outside it.
func (a *area) runOne(name string, baseline bool) error {
	var run shift.WatchRun

	err := a.WithState(func(s *shift.Shift) error {
		var err error
		run, err = s.BeginWatch(name)

		return err
	})
	if err != nil {
		return err
	}

	res := RunWatches([]shift.WatchRun{run})[0]

	return a.WithState(func(s *shift.Shift) error {
		for _, line := range s.FinishWatch(run, res, baseline) {
			fmt.Fprintln(a.Out, line)
		}

		return shift.Partial(res.Err) // the failure itself is recorded: failures, last error, the reservation let go
	})
}

// dryRun runs the source and diffs against a copy of the state: every event with its fate, nothing written.
func (a *area) dryRun(name string) error {
	return a.ReadState(func(s *shift.Shift) error {
		run, err := s.PeekWatch(name)
		if err != nil {
			return err
		}

		res := RunWatches([]shift.WatchRun{run})[0]
		for _, l := range res.Stderr {
			fmt.Fprintln(a.Err, name+":", l)
		}

		if res.Err != nil {
			return res.Err
		}

		outs := s.DryApply(name, res.Events)

		if len(outs) == 0 {
			fmt.Fprintln(a.Out, "no events")
		}

		for _, o := range outs {
			fmt.Fprintf(a.Out, "%-12s %s  %s: %s\n", o.String(), o.Event.Key, name, o.Event.Line())
		}

		return nil
	})
}

// RunWatches runs the sources side by side, each bounded by its own timeout.
func RunWatches(runs []shift.WatchRun) []watch.Result {
	results := make([]watch.Result, len(runs))

	var wg sync.WaitGroup

	for i, run := range runs {
		wg.Add(1)

		go func() {
			defer wg.Done()

			results[i] = watch.Run(context.Background(), run.Watch, run.Env)
		}()
	}

	wg.Wait()

	return results
}

func lastRun(v shift.WatchView) string {
	switch {
	case v.Running:
		return "running"
	case v.LastRun.IsZero():
		return "never"
	case v.LastOK:
		return "ok " + time.Since(v.LastRun).Round(time.Minute).String() + " ago"
	default:
		return "failed " + time.Since(v.LastRun).Round(time.Minute).String() + " ago"
	}
}

func nextRun(v shift.WatchView) string {
	if !v.Enabled {
		return "off"
	}

	if v.Away {
		return "placed: " + v.Place
	}

	if !v.NextRun.After(time.Now()) {
		return "next beat"
	}

	return v.NextRun.Format("15:04")
}
