package tasking

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
)

// ExitNoHolder is task for's exit code when no task holds the ref (1 is any other failure).
const ExitNoHolder = 2

// taskForCommand is zmina task for: the task that holds a ref (an MR, an issue, a question, a thread), so that what comes later
// of it goes to the task, and the seat, that knows it.
func (a *area) taskForCommand() *cobra.Command {
	var activeOnly, asJSON bool

	c := &cobra.Command{
		Use:   "for <ref>",
		Short: "The task that holds a ref (task new --ref, task set --ref) or has it as its --url: the active one changed last, else the closed one",
		Example: `  zmina task for acme/shop!12
  zmina task for ISS-7 --active
  zmina task for Q-3 --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := strings.TrimSpace(args[0])
			if _, err := task.CleanRefs([]string{ref}); err != nil {
				return err
			}

			return a.ReadState(func(s *shift.Shift) error {
				tasks, problems, err := cli.TaskStore(s.Crew).Scan()
				if err != nil {
					return err
				}

				for _, p := range problems {
					fmt.Fprintln(a.Err, "zmina: warning:", p)
				}

				if activeOnly {
					tasks = activeTasks(tasks)
				}

				t, ok := task.Holder(tasks, ref)
				if !ok {
					cmd.SilenceUsage = true

					what := "no task holds " + ref
					if activeOnly {
						what = "no active task holds " + ref
					}

					return &cli.ExitError{Code: ExitNoHolder, Msg: what}
				}

				if asJSON {
					return a.PrintJSON(t)
				}

				fmt.Fprintf(a.Out, "%s · %s · %s · %s\n", t.ID, t.Role, t.Status(), txt.Clip(t.Headline(), 70))

				return nil
			})
		},
	}

	c.Flags().BoolVar(&activeOnly, "active", false, "only an open or waiting task")
	c.Flags().BoolVar(&asJSON, "json", false, "JSON output: the task as task show --json prints it")

	return c
}

func activeTasks(tasks []task.Task) []task.Task {
	var out []task.Task

	for _, t := range tasks {
		if t.State.Active() {
			out = append(out, t)
		}
	}

	return out
}
