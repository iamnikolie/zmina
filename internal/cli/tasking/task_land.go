package tasking

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli/ops/delivery"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/workops"
	"github.com/iamnikolie/zmina/internal/worktree"
	"github.com/spf13/cobra"
)

// landGit bounds the git calls of a landing, run under the state lock.
var landGit = 30 * time.Second

// taskLandCommand is zmina task land T-n --into <branch>: the task's work, checked out in this worktree (the task's own, when it
// has one) with the branch merged in, becomes the branch's head. The branch moves only from the commit it had when read, and only to a HEAD that holds it; the
// task records the landing, which is what tells zmina which tasks a batch on that branch is made of.
func (a *area) taskLandCommand() *cobra.Command {
	var into, handoff string

	c := &cobra.Command{
		Use: "land <id> --into <branch>",
		Short: "Put the task's work into an integration branch: the branch moves to this worktree's HEAD only when HEAD holds it and " +
			"it has not moved since; the task records the landing",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if into == "" {
				return errors.New("--into names the branch to land on: zmina task land T-n --into next")
			}

			// main moves only by the lander's hand, after the batch rule measured the branch (zmina todo decided --rule accept).
			if strings.EqualFold(into, loop.Main) {
				return fmt.Errorf("%s is not landed on: a task lands on the integration branch (--into next), and its lander merges "+
					"%s by hand after the batch rule", loop.Main, loop.Main)
			}

			if os.Getenv(donecheck.InCheckEnv) != "" {
				return ledger.ErrInCheck
			}

			dir, err := os.Getwd()
			if err != nil {
				return err
			}

			return a.WithState(func(s *shift.Shift) error {
				t, err := s.Tasks.Get(args[0])
				if err != nil {
					return err
				}

				if who := s.By; who != ledger.Hand && who != s.Crew.Dispatcher && who != t.Role {
					return fmt.Errorf("only the task's role (%s), the dispatcher or the owner lands it", t.Role)
				}

				if t.State == task.Dropped || t.State == task.Parked {
					return fmt.Errorf("%s is %s: its work does not land", t.ID, t.State)
				}

				// A task holds one landing, and a batch filed on its branch reads it: a land again would move it off.
				if w := t.Landed; w != nil {
					return fmt.Errorf("%s not landed: it landed already (%s) and holds one landing; a batch that holds it is "+
						"answered by its lander by hand, and more work lands as a new task", t.ID, landedWords(*w))
				}

				t, st, err := delivery.HoldDelivery(a.App, s, t, handoff, true)
				if err != nil {
					return err
				}

				if st.Late {
					return fmt.Errorf("%w; %s is not moved", st.Err(t.ID), into)
				}

				ctx, cancel := context.WithTimeout(cmd.Context(), landGit)
				defer cancel()

				// The landing is the HEAD of the checkout it runs in: only the task's own worktree holds the task's work.
				if err := ownCheckout(ctx, dir, t); err != nil {
					return err
				}

				l, err := worktree.PlanLand(ctx, dir, into, t.Repo)
				if errors.Is(err, worktree.ErrAtHead) {
					return a.landedAtHead(s, t, l, err)
				}

				if err == nil || errors.Is(err, worktree.ErrNotIn) {
					if herr := heldLanding(ctx, dir, t); herr != nil {
						return herr
					}
				}

				if err != nil {
					return fmt.Errorf("%s not landed: %w", t.ID, err)
				}

				if err := landState(t, l.Commit); err != nil {
					return err
				}

				// The landing is written down before the branch moves: a record that fails after the move is finished by a retry.
				prior := t.Landing
				t.Landing = &task.Landed{Into: l.Into, Commit: l.Commit, Prev: l.Prev}
				if err := s.Tasks.Put(t); err != nil {
					return fmt.Errorf("%s not landed: its landing is not written, %s is not moved: %w", t.ID, l.Into, err)
				}

				if err := l.Move(ctx); err != nil {
					// Only a branch still where it was read proves this move did not happen; one under way before it stands.
					if now, herr := worktree.BranchHead(ctx, dir, l.Into); herr == nil && now == l.Prev {
						t.Landing = prior
						_ = s.Tasks.Put(t) // heldLanding let it be written over: its branch did not hold its commit
					}

					return fmt.Errorf("%s not landed: %w", t.ID, err)
				}

				LandMoved()

				return a.recordLanding(s, t, *t.Landing, "")
			})
		},
	}

	c.Flags().StringVar(&into, "into", "", "the integration branch to move to this worktree's HEAD (next)")
	delivery.HandoffFlag(c, &handoff)

	return c
}

// ownCheckout refuses a land of t run outside its own worktree, when it has one: another checkout's HEAD is another seat's work,
// and a batch would read it as t's.
func ownCheckout(ctx context.Context, dir string, t task.Task) error {
	if t.Worktree == "" {
		return nil
	}

	own, err := worktree.InCheckout(ctx, dir, t.Worktree)
	if err != nil {
		return fmt.Errorf("%s not landed: %w", t.ID, err)
	}

	if !own {
		return fmt.Errorf("%s not landed: %s is not its worktree (%s); a task lands from its own worktree, whose HEAD is its work",
			t.ID, dir, t.Worktree)
	}

	return nil
}

// landState refuses a land of t at head unless t is still in work, or done with its closing check run at head: a task closed
// long ago does not join a batch with a commit its check never saw.
func landState(t task.Task, head string) error {
	switch {
	case t.State == task.Open || t.State == task.Waiting:
		return nil
	case t.State == task.Done && t.Closed != nil && t.Closed.Check != nil && t.Closed.Check.Commit == head:
		return nil
	case t.State == task.Done:
		return fmt.Errorf("%s not landed: it is done and its closing check did not run at %s; more work lands as a new task", t.ID,
			txt.ShortSHA(head))
	}

	return fmt.Errorf("%s is %s: its work does not land", t.ID, t.State)
}

// LandMoved runs after the branch moved and before the landing is recorded; a test makes the record fail there.
var LandMoved = func() {}

// recordLanding records the landing l on the task in place of the landing under way, and logs and prints it with how it came.
func (a *area) recordLanding(s *shift.Shift, t task.Task, l task.Landed, how string) error {
	l.At = s.Now()
	t.Landed, t.Landing = &l, nil

	if err := s.Tasks.Put(t); err != nil {
		return fmt.Errorf("%s moved to %s, but %s's landing is not recorded: %w; zmina task land %s --into %s again from this HEAD "+
			"records it", l.Into, l.Commit, t.ID, err, t.ID, l.Into)
	}

	s.Log(t.Role, "landed", t.ID, landedWords(l)+how)
	fmt.Fprintf(a.Out, "%s landed: %s%s\n", t.ID, landedWords(l), how)

	// The integration branch was made outside any task: the works this one is a step of own it from now on.
	workops.AdoptLanded(a.Err, s, t, l)

	return nil
}

// landedAtHead answers a landing refused because the branch is already at HEAD (refused, with l read): this task's landing
// under way to this very commit moved the branch and was not recorded, so it is recorded now; anything else keeps the refusal.
func (a *area) landedAtHead(s *shift.Shift, t task.Task, l worktree.Landing, refused error) error {
	if w := t.Landing; w != nil && w.Into == l.Into && w.Commit == l.Commit && l.Prev == l.Commit {
		return a.recordLanding(s, t, *w, ", recorded on a retry")
	}

	return fmt.Errorf("%s not landed: %w", t.ID, refused)
}

// heldLanding refuses a land of t while its landing under way is not recorded and its branch holds its commit: that move may
// have happened, and the branch went on since, so nothing writes over it; it holds every batch of the branch whose base..head holds
// its commit. One whose branch does not hold its commit never moved it, and a land writes over it.
func heldLanding(ctx context.Context, dir string, t task.Task) error {
	w := t.Landing
	if w == nil {
		return nil
	}

	head, err := worktree.BranchHead(ctx, dir, w.Into)
	in := err == nil && head != ""
	if in {
		in, err = worktree.IsAncestor(dir, w.Commit, head)
	}

	if err != nil {
		return fmt.Errorf("%s not landed: %w", t.ID, err)
	}

	if !in {
		return nil
	}

	return fmt.Errorf("%s not landed: its landing under way (%s) is not recorded and %s holds %s, so it may have moved %s; it "+
		"stays as it is, and a batch of %s that holds it stays with the owner: its lander answers it by hand", t.ID,
		landedWords(*w), w.Into, txt.ShortSHA(w.Commit), w.Into, w.Into)
}

// landedRole refuses to hand a done task with a recorded landing to another role: a batch filed on its branch reads its role as
// the seat that did its work. A task file that does not read is refused with its error: it may hold a landing.
func landedRole(s *shift.Shift, id, role string) error {
	t, err := s.Tasks.Get(id)
	if err != nil {
		return err
	}

	if t.State != task.Done || t.Landed == nil || s.Crew.Canonical(t.Role) == role {
		return nil
	}

	return fmt.Errorf("%s stays with %s: it is done and landed (%s), and a batch of %s reads its role as the seat that did its "+
		"work", t.ID, t.Role, landedWords(*t.Landed), t.Landed.Into)
}

// landedWords is a landing in words: `next 1234567 (was 89abcde)`.
func landedWords(l task.Landed) string {
	w := l.Into + " " + txt.ShortSHA(l.Commit)
	if l.Prev != "" {
		w += " (was " + txt.ShortSHA(l.Prev) + ")"
	}

	return w
}
