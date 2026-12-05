package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// landGit bounds the git calls of a landing, run under the state lock.
var landGit = 30 * time.Second

// taskLandCommand is zmina task land T-n --into <branch>: the task's work, checked out in this worktree with the branch merged
// in, becomes the branch's head. The branch moves only from the commit it had when read, and only to a HEAD that holds it; the
// task records the landing, which is what tells zmina which tasks a batch on that branch is made of.
func (a *app) taskLandCommand() *cobra.Command {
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

			if os.Getenv(donecheck.InCheckEnv) != "" {
				return ledger.ErrInCheck
			}

			dir, err := os.Getwd()
			if err != nil {
				return err
			}

			return a.withState(func(s *shift.Shift) error {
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

				t, st, err := a.hold(s, t, handoff, true)
				if err != nil {
					return err
				}

				if st.Late {
					return fmt.Errorf("%w; %s is not moved", st.Err(t.ID), into)
				}

				ctx, cancel := context.WithTimeout(cmd.Context(), landGit)
				defer cancel()

				l, err := worktree.PlanLand(ctx, dir, into, t.Repo)
				if errors.Is(err, worktree.ErrAtHead) {
					return a.landedAtHead(s, t, l, err)
				}

				if errors.Is(err, worktree.ErrNotIn) {
					return a.landedBelow(ctx, s, t, l, err)
				}

				if err != nil {
					return fmt.Errorf("%s not landed: %w", t.ID, err)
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
						_ = s.Tasks.Put(t) // one left behind holds only a batch that holds its commit, until a land replaces it
					}

					return fmt.Errorf("%s not landed: %w", t.ID, err)
				}

				landMoved()

				return a.recordLanding(s, t, *t.Landing, "")
			})
		},
	}

	c.Flags().StringVar(&into, "into", "", "the integration branch to move to this worktree's HEAD (next)")
	handoffFlag(c, &handoff)

	return c
}

// landMoved runs after the branch moved and before the landing is recorded; a test makes the record fail there.
var landMoved = func() {}

// recordLanding records the landing l on the task in place of the landing under way, and logs and prints it with how it came.
func (a *app) recordLanding(s *shift.Shift, t task.Task, l task.Landed, how string) error {
	l.At = s.Now()
	t.Landed, t.Landing = &l, nil

	if err := s.Tasks.Put(t); err != nil {
		return fmt.Errorf("%s moved to %s, but %s's landing is not recorded: %w; zmina task land %s --into %s again from this HEAD "+
			"records it", l.Into, l.Commit, t.ID, err, t.ID, l.Into)
	}

	s.Log(t.Role, "landed", t.ID, landedWords(l)+how)
	fmt.Fprintf(a.out, "%s landed: %s%s\n", t.ID, landedWords(l), how)

	return nil
}

// landedAtHead answers a landing refused because the branch is already at HEAD (refused, with l read): this task's landing
// under way to this very commit moved the branch and was not recorded, so it is recorded now; one recorded already is said and
// nothing changes; anything else keeps the refusal.
func (a *app) landedAtHead(s *shift.Shift, t task.Task, l worktree.Landing, refused error) error {
	if w := t.Landing; w != nil && w.Into == l.Into && w.Commit == l.Commit && l.Prev == l.Commit {
		return a.recordLanding(s, t, *w, ", recorded on a retry")
	}

	if w := t.Landed; w != nil && w.Into == l.Into && w.Commit == l.Commit {
		fmt.Fprintf(a.out, "%s already landed: %s; nothing to do\n", t.ID, landedWords(*w))

		return nil
	}

	return fmt.Errorf("%s not landed: %w", t.ID, refused)
}

// landedBelow answers a landing refused because the branch is not in HEAD (refused, with l read): this task's landing under way to
// this very commit moved the branch, was not recorded, and the branch went on since; it is recorded now when the branch holds the
// commit and its reflog shows it set there from the landing's prev. Anything else keeps the refusal.
func (a *app) landedBelow(ctx context.Context, s *shift.Shift, t task.Task, l worktree.Landing, refused error) error {
	w := t.Landing
	if w == nil || w.Into != l.Into || w.Commit != l.Commit {
		return fmt.Errorf("%s not landed: %w", t.ID, refused)
	}

	if moved, err := worktree.MovedFrom(ctx, l.Dir, w.Into, w.Prev, w.Commit); err != nil || !moved {
		return fmt.Errorf("%s not landed: %w; its landing under way (%s) is not shown moved in %s's reflog: a land of %s from a "+
			"new commit on top of %s replaces it", t.ID, refused, landedWords(*w), l.Into, t.ID, l.Into)
	}

	return a.recordLanding(s, t, *w, ", recorded on a retry")
}

// landedWords is a landing in words: `next 1234567 (was 89abcde)`.
func landedWords(l task.Landed) string {
	w := l.Into + " " + shortSHA(l.Commit)
	if l.Prev != "" {
		w += " (was " + shortSHA(l.Prev) + ")"
	}

	return w
}
