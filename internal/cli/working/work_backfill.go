package working

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/iamnikolie/zmina/internal/workops"
)

// Backfill puts the tasks of no work into works: a task with its reviews, their verifies and the tasks a failed check
// after merge made is one work, sure; tasks that only name one another in what was asked may or may not be one, so each
// is a work of its own and the owner is told which, to join them if they are one.

func (a *area) workBackfillCommand() *cobra.Command {
	var apply, every bool

	c := &cobra.Command{
		Use:   "backfill [--apply] [--all]",
		Short: "Put the tasks of no work into works: a task with its reviews is one; prints the plan, --apply files it",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			run := a.ReadState
			if apply {
				run = a.WithState
			}

			return run(func(s *shift.Shift) error {
				all, _, err := cli.TaskStore(s.Crew).Scan()
				if err != nil {
					return err
				}

				groups := work.BackfillGroups(all, every)
				if len(groups) == 0 {
					fmt.Fprintln(a.Out, "no task of no work")

					return nil
				}

				var unsure []string

				for _, g := range groups {
					head := g.Tasks[0]
					ids := make([]string, 0, len(g.Tasks))

					for _, t := range g.Tasks {
						ids = append(ids, t.ID)
					}

					line := fmt.Sprintf("%s: %s", strings.Join(ids, " "), txt.Clip(head.Headline(), 80))
					if len(g.Named) > 0 {
						line += "  (names " + strings.Join(g.Named, ", ") + ": maybe one work)"
						unsure = append(unsure, head.ID+" with "+strings.Join(g.Named, ", "))
					}

					if !apply {
						fmt.Fprintln(a.Out, line)

						continue
					}

					w, err := workops.WrapWork(s, head)
					if err != nil {
						fmt.Fprintf(a.Err, "zmina: %s: %v\n", head.ID, err)

						continue
					}

					for _, t := range g.Tasks {
						t.Works = append(t.Works, w.ID)
						if err := cli.TaskStore(s.Crew).Put(t); err != nil {
							return err
						}
					}

					fmt.Fprintf(a.Out, "%s · %s\n", w.ID, line)
				}

				if !apply {
					fmt.Fprintf(a.Out, "%d works; --apply files them\n", len(groups))

					return nil
				}

				if len(unsure) > 0 {
					_, err := s.Asks.Add(asks.Ask{Kind: asks.Check, Class: asks.Look, Role: "zmina", By: "zmina work backfill",
						Title: fmt.Sprintf("%d works may be one with another", len(unsure)),
						Text: "Backfill filed each as a work of its own; where they are one, make one a part of the other (zmina work part) " +
							"or move the steps (zmina work add):\n" + strings.Join(unsure, "\n")}, s.Now())
					if err != nil {
						return err
					}
				}

				return nil
			})
		},
	}

	c.Flags().BoolVar(&apply, "apply", false, "file the works (default: print the plan)")
	c.Flags().BoolVar(&every, "all", false, "closed tasks too (default: the open ones and their reviews)")

	return c
}
