package cmd

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

// Backfill puts the tasks of no work into works: a task with its reviews, their verifies and the tasks a failed check
// after merge made is one work, sure; tasks that only name one another in what was asked may or may not be one, so each
// is a work of its own and the owner is told which, to join them if they are one.

// backfillGroup is one work backfill files: its tasks, the first of them the one it is named after.
type backfillGroup struct {
	Tasks []task.Task
	// Named are the other groups' first tasks this one's asked text names: maybe one work with them.
	Named []string
}

var backfillIDRe = regexp.MustCompile(`\bT-\d+\b`)

// backfillGroups groups the tasks of no work among all: open ones (and the closed ones bound to them) unless every is
// set, then every one.
func backfillGroups(all []task.Task, every bool) []backfillGroup {
	byID := map[string]task.Task{}
	for _, t := range all {
		byID[t.ID] = t
	}

	// root is the task a review, a verify or an after-merge task is of, followed to the first.
	var root func(t task.Task, depth int) string
	root = func(t task.Task, depth int) string {
		of := ""

		switch {
		case t.Review != nil:
			of = t.Review.Of
		case t.Verify != nil:
			of = t.Verify.Task
		case t.AfterMergeOf != "":
			of = t.AfterMergeOf
		}

		if p, ok := byID[of]; ok && depth < 20 {
			return root(p, depth+1)
		}

		return t.ID
	}

	groups := map[string]*backfillGroup{}

	var order []string

	for _, t := range all {
		r := root(t, 0)
		g, ok := groups[r]

		if !ok {
			g = &backfillGroup{}
			groups[r] = g
			order = append(order, r)
		}

		g.Tasks = append(g.Tasks, t)
	}

	var out []backfillGroup

	for _, r := range order {
		g := groups[r]

		// The task it is named after first, the rest as they were made.
		sort.SliceStable(g.Tasks, func(i, j int) bool {
			if ri, rj := g.Tasks[i].ID == r, g.Tasks[j].ID == r; ri != rj {
				return ri
			}

			return g.Tasks[i].Created.Before(g.Tasks[j].Created)
		})

		open, free := false, true
		for _, t := range g.Tasks {
			open = open || t.State.Active() || t.State == task.Parked
			free = free && len(t.Works) == 0
		}

		if !free || !open && !every {
			continue
		}

		for _, id := range backfillIDRe.FindAllString(g.Tasks[0].Asked, -1) {
			if o, ok := groups[id]; ok && id != r && len(o.Tasks) > 0 {
				g.Named = append(g.Named, id)
			}
		}

		out = append(out, *g)
	}

	return out
}

func (a *app) workBackfillCommand() *cobra.Command {
	var apply, every bool

	c := &cobra.Command{
		Use:   "backfill [--apply] [--all]",
		Short: "Put the tasks of no work into works: a task with its reviews is one; prints the plan, --apply files it",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			run := a.readState
			if apply {
				run = a.withState
			}

			return run(func(s *shift.Shift) error {
				all, _, err := taskStore(s.Crew).Scan()
				if err != nil {
					return err
				}

				groups := backfillGroups(all, every)
				if len(groups) == 0 {
					fmt.Fprintln(a.out, "no task of no work")

					return nil
				}

				var unsure []string

				for _, g := range groups {
					head := g.Tasks[0]
					ids := make([]string, 0, len(g.Tasks))

					for _, t := range g.Tasks {
						ids = append(ids, t.ID)
					}

					line := fmt.Sprintf("%s: %s", strings.Join(ids, " "), clip(head.Headline(), 80))
					if len(g.Named) > 0 {
						line += "  (names " + strings.Join(g.Named, ", ") + ": maybe one work)"
						unsure = append(unsure, head.ID+" with "+strings.Join(g.Named, ", "))
					}

					if !apply {
						fmt.Fprintln(a.out, line)

						continue
					}

					w, err := a.wrapWork(s, head)
					if err != nil {
						fmt.Fprintf(a.err, "zmina: %s: %v\n", head.ID, err)

						continue
					}

					for _, t := range g.Tasks {
						t.Works = append(t.Works, w.ID)
						if err := taskStore(s.Crew).Put(t); err != nil {
							return err
						}
					}

					fmt.Fprintf(a.out, "%s · %s\n", w.ID, line)
				}

				if !apply {
					fmt.Fprintf(a.out, "%d works; --apply files them\n", len(groups))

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
