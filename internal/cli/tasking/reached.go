package tasking

import (
	"context"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/reached"
	"github.com/iamnikolie/zmina/internal/shift"
)

// taskReachedCommand is zmina task reached T-n <commit>: the lander records a landing git cannot show (a squash, a merge that
// rewrote the work), the commit of the line that holds it. It is refused while the task has a record.
func (a *area) taskReachedCommand() *cobra.Command {
	var into string

	c := &cobra.Command{
		Use:   "reached <id> <commit> [--into <branch>]",
		Short: "Record where the task's work reached its main line when git cannot show it (a squash): the line's commit that holds it",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if os.Getenv(donecheck.InCheckEnv) != "" {
				return ledger.ErrInCheck
			}

			return a.WithState(func(s *shift.Shift) error {
				t, err := s.Tasks.Get(args[0])
				if err != nil {
					return err
				}

				if who := s.By; who != ledger.Hand && who != s.Crew.Dispatcher && who != t.Role && who != t.By {
					return fmt.Errorf("only the task's role (%s), who filed it, the dispatcher or the owner records where it landed", t.Role)
				}

				if r := t.Reached; r != nil {
					return fmt.Errorf("%s reached %s already (%s): a record is not written over by hand", t.ID, r.Into, reached.Words(*r))
				}

				if t.Repo == "" {
					return fmt.Errorf("%s has no repository: there is no line for its work to reach", t.ID)
				}

				if into == "" {
					tasks, _, err := cli.TaskStore(s.Crew).ScanFiles()
					if err != nil {
						return err
					}

					into = reached.NewView(tasks, nil).Line(t)
				}

				if into == "" {
					return fmt.Errorf("%s has no base: give the branch with --into", t.ID)
				}

				ctx, cancel := context.WithTimeout(cmd.Context(), landGit)
				defer cancel()

				r, err := reached.Hand(ctx, t, into, args[1])
				if err != nil {
					return err
				}

				r.By, r.At = s.By, s.Now()
				t.Reached = r

				if err := s.Tasks.Put(t); err != nil {
					return err
				}

				s.Log(t.Role, "reached", t.ID, reached.Words(*r))
				fmt.Fprintf(a.Out, "%s reached: %s\n", t.ID, reached.Words(*r))

				return nil
			})
		},
	}

	c.Flags().StringVar(&into, "into", "", "the line the work reached (default: the task's base, past a base that is another task's branch)")

	return c
}
