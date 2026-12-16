package working

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/worklist"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/iamnikolie/zmina/internal/workops"
	"github.com/spf13/cobra"
)

func (a *area) workOwnerlessCommand() *cobra.Command {
	var (
		adopt, asJSON bool
	)

	c := &cobra.Command{
		Use: "ownerless [--adopt] [--json]",
		Short: "List the branches and worktrees of the crew's repositories that no task and no work owns, each with where its " +
			"work stands and the work it would go to; --adopt gives each its work and asks the owner once about the unsure",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			var items []workops.LooseItem

			err := a.ReadState(func(s *shift.Shift) error {
				ctx, cancel := context.WithTimeout(cmd.Context(), workops.OwnerlessTimeout)
				defer cancel()

				got, problems, err := workops.ReadOwnerless(ctx, s)
				for _, p := range problems {
					fmt.Fprintln(a.Err, "zmina: "+p)
				}

				items = got

				return err
			})
			if err != nil {
				return err
			}

			if asJSON && !adopt {
				if items == nil {
					items = []workops.LooseItem{}
				}

				return json.NewEncoder(a.Out).Encode(items)
			}

			if len(items) == 0 {
				fmt.Fprintln(a.Out, "every branch and worktree has its task or its work")

				return nil
			}

			if !adopt {
				a.printLoose(items)

				return nil
			}

			return a.WithState(func(s *shift.Shift) error { return a.adoptPile(s, items) })
		},
	}

	c.Flags().BoolVar(&adopt, "adopt", false, "give each its work: the sure ones the works named, the rest one work that keeps them, "+
		"and the owner one check about those")
	c.Flags().BoolVar(&asJSON, "json", false, "the list as JSON")

	return c
}

// printLoose prints the items by repository.
func (a *area) printLoose(items []workops.LooseItem) {
	repo, sure := "", 0

	for _, l := range items {
		if l.Repo != repo {
			repo = l.Repo
			fmt.Fprintln(a.Out, repo)
		}

		fmt.Fprintf(a.Out, "  %s\n", workops.LooseLine(l))

		if len(l.Works) > 0 {
			sure++
		}
	}

	fmt.Fprintf(a.Out, "%d ownerless, %d of them sure of their work; zmina work ownerless --adopt gives each its work, or zmina "+
		"work adopt W-n --branch <name> | --worktree <dir> one\n", len(items), sure)
}

// adoptPile gives each item its work: a sure one the works it names, the unsure ones one work filed to keep them, with one
// check for the owner listing them. Nothing is removed. It runs under the state lock, on the works as they are now.
func (a *area) adoptPile(s *shift.Shift, items []workops.LooseItem) error {
	store := worklist.WorkStore(s.Crew)

	adopt := func(id string, o work.Owned, what string) error {
		w, err := store.Get(id)
		if err != nil {
			return err
		}

		if !w.Adopt(o, workops.SameDir) {
			return nil
		}

		w.Updated = s.Now()
		if err := store.Put(w); err != nil {
			return err
		}

		s.Log("", "work", w.ID, "adopted "+what)

		return nil
	}

	var unsure []workops.LooseItem

	for _, l := range items {
		if len(l.Works) == 0 {
			unsure = append(unsure, l)

			continue
		}

		for _, id := range l.Works {
			if err := adopt(id, l.Owned(work.OwnedPile, l.Why, s.By, s.Now()), l.Name()); err != nil {
				fmt.Fprintf(a.Err, "zmina: %s: %s: %v\n", id, l.Name(), err)

				continue
			}

			fmt.Fprintf(a.Out, "%s adopted %s (%s)\n", id, l.Name(), l.Why)
		}
	}

	if len(unsure) == 0 {
		return nil
	}

	keep, err := workops.KeepingWork(s)
	if err != nil {
		return err
	}

	lines := make([]string, 0, len(unsure))

	for _, l := range unsure {
		if err := adopt(keep.ID, l.Owned(work.OwnedPile, l.Why, s.By, s.Now()), l.Name()); err != nil {
			return err
		}

		fmt.Fprintf(a.Out, "%s keeps %s (%s)\n", keep.ID, l.Name(), l.Why)
		lines = append(lines, l.Repo+": "+workops.LooseLine(l))
	}

	ask, err := s.Asks.Add(asks.Ask{Kind: asks.Check, Class: asks.Look, Role: "zmina", By: "zmina work ownerless", Work: keep.ID,
		Title: fmt.Sprintf("%d branches and worktrees have no work", len(unsure)),
		Text: keep.ID + " keeps them for now; nothing was removed. Give each the work it belongs to (zmina work adopt W-n --branch " +
			"<name> or --worktree <dir> takes it off " + keep.ID + "), or say which may go:\n" + strings.Join(lines, "\n")}, s.Now())
	if err != nil {
		return err
	}

	fmt.Fprintf(a.Out, "%s: %d unsure, kept by %s; the owner is asked once, %s\n", keep.ID, len(unsure), keep.ID, ask.ID)

	return nil
}

func (a *area) workAdoptCommand() *cobra.Command {
	var branch, tree, repo string

	c := &cobra.Command{
		Use:   "adopt <W-n> --branch <name> | --worktree <dir> [--repo <dir>]",
		Short: "Make a work own a branch or worktree made outside its steps (an integration branch, one made by hand or by an agent)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if (branch == "") == (tree == "") {
				return errors.New("name one: --branch <name> or --worktree <dir>")
			}

			o, err := workops.HandOwned(cmd.Context(), branch, tree, repo)
			if err != nil {
				return err
			}

			return a.WithState(func(s *shift.Shift) error {
				store := worklist.WorkStore(s.Crew)

				w, err := store.Get(args[0])
				if err != nil {
					return err
				}

				o.By, o.At = s.By, s.Now()
				what := workops.LooseItem{Branch: o.Branch, Worktree: o.Worktree}.Name()

				if w.Adopt(o, workops.SameDir) {
					w.Updated = s.Now()
					if err := store.Put(w); err != nil {
						return err
					}

					s.Log("", "work", w.ID, "adopted "+what+" by hand")
					fmt.Fprintf(a.Out, "%s adopted %s in %s\n", w.ID, what, o.Repo)
				} else {
					fmt.Fprintf(a.Out, "%s owns %s already\n", w.ID, what)
				}

				// Retry the releases even if an earlier run stopped after writing the new owner.
				all, _, err := store.Scan()
				if err != nil {
					return err
				}

				for _, other := range all {
					if other.ID == w.ID || !other.Release(o, workops.SameDir) {
						continue
					}

					other.Updated = s.Now()
					if err := store.Put(other); err != nil {
						return err
					}

					s.Log("", "work", other.ID, "let go of "+what+": "+w.ID+" adopted it")
					fmt.Fprintf(a.Out, "%s let go of it\n", other.ID)
				}

				return nil
			})
		},
	}

	c.Flags().StringVar(&branch, "branch", "", "a local branch of the repository")
	c.Flags().StringVar(&tree, "worktree", "", "a worktree's directory (its branch goes with it)")
	c.Flags().StringVar(&repo, "repo", "", "the repository of --branch (default: the one this directory is in)")

	return c
}

// ownerlessBeat is the daily sweep pass's look for branches and worktrees no task and no work owns: the dispatcher is told of the
// new ones once, in one note. No lock is held while git reads.
func (a *area) ownerlessBeat(parent context.Context, s *shift.Shift) []string {
	ctx, cancel := context.WithTimeout(parent, workops.OwnerlessTimeout)
	defer cancel()

	items, problems, err := workops.ReadOwnerless(ctx, s)
	if err != nil {
		return []string{"ownerless: " + err.Error()}
	}

	lines := make([]string, 0, len(problems))
	for _, p := range problems {
		lines = append(lines, "ownerless: "+p)
	}

	var fresh []workops.LooseItem

	for _, l := range items {
		if cli.FirstNoiseNotice(s.Crew.StateDir(), "ownerless", l.Key()) {
			fresh = append(fresh, l)
		}
	}

	if len(fresh) == 0 {
		return lines
	}

	names := make([]string, 0, len(fresh))
	for _, l := range fresh[:min(len(fresh), 5)] {
		names = append(names, l.Name())
	}

	if len(fresh) > 5 {
		names = append(names, fmt.Sprintf("%d more", len(fresh)-5))
	}

	text := fmt.Sprintf("%d new %s no work owns: %s; zmina work ownerless lists them with their work, zmina work adopt W-n "+
		"--branch <name> gives one its work", len(fresh), txt.Plural(len(fresh), "branch or worktree", "branches and worktrees"),
		strings.Join(names, ", "))

	err = a.WithState(func(s *shift.Shift) error {
		_, err := s.Note("worktree sweep", text, false)

		return err
	})
	if err != nil {
		return append(lines, "ownerless: "+err.Error())
	}

	return append(lines, fmt.Sprintf("worktree sweep: %d new ownerless, the dispatcher is told", len(fresh)))
}

// forgetGone reconciles one work for show, or every open work for the daily sweep.
// Git runs outside the state lock. Only the work files change, never state.json.
func (a *area) forgetGone(parent context.Context, s *shift.Shift, only string) []string {
	store := worklist.WorkStore(s.Crew)
	var works []work.Work
	if only != "" {
		w, err := store.Get(only)
		if err != nil || len(w.Adopted) == 0 {
			return nil // work show reports a missing or unreadable work
		}
		works = append(works, w)
	} else {
		all, _, err := store.Scan()
		if err != nil {
			return []string{"gone adopted: " + err.Error()}
		}
		for _, w := range all {
			if w.State.Open() && len(w.Adopted) != 0 {
				works = append(works, w)
			}
		}
	}

	ctx, cancel := context.WithTimeout(parent, workops.OwnerlessTimeout)
	defer cancel()

	gone, problems := workops.ReadGone(ctx, works)

	lines := make([]string, 0, len(problems)+1)
	for _, p := range problems {
		lines = append(lines, "gone adopted: "+p)
	}

	if len(gone) == 0 {
		return lines
	}

	byWork := map[string][]workops.GoneOwned{}
	for _, g := range gone {
		byWork[g.Work] = append(byWork[g.Work], g)
	}

	dropped := 0

	err := a.HoldState(s)(func() error {
		for _, original := range works {
			id := original.ID
			if len(byWork[id]) == 0 {
				continue
			}

			w, err := store.Get(id)
			if errors.Is(err, work.ErrNotFound) {
				continue // removed since: nothing of it to take
			}

			if err != nil {
				return err
			}

			if only == "" && !w.State.Open() {
				continue // closed since the sweep read git
			}

			var said []string

			for _, g := range byWork[id] {
				if !w.Forget(g.Owned, g.TreeOnly, workops.SameDir) {
					continue
				}

				how := g.Owned.How
				if g.Owned.From != "" {
					how += ": " + g.Owned.From
				}

				said = append(said, g.What()+" in "+g.Owned.Repo+" ("+how+"): "+g.Said())
			}

			if len(said) == 0 {
				continue
			}

			w.Updated = s.Now()
			if err := store.Put(w); err != nil {
				return err
			}

			for _, l := range said {
				s.Log("", "work", w.ID, "dropped "+l)
			}

			dropped += len(said)
		}

		return nil
	})
	if err != nil {
		lines = append(lines, "gone adopted: "+err.Error())
	}

	if dropped > 0 {
		lines = append(lines, fmt.Sprintf("works dropped %d adopted %s gone from their repositories or holding no work", dropped,
			txt.Plural(dropped, "branch or worktree", "branches and worktrees")))
	}

	return lines
}
