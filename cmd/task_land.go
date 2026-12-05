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
				if err != nil {
					return fmt.Errorf("%s not landed: %w", t.ID, err)
				}

				if err := l.Move(ctx); err != nil {
					return fmt.Errorf("%s not landed: %w", t.ID, err)
				}

				t.Landed = &task.Landed{Into: l.Into, Commit: l.Commit, Prev: l.Prev, At: s.Now()}
				if err := s.Tasks.Put(t); err != nil {
					return fmt.Errorf("%s moved to %s, but %s's landing is not recorded: %w", l.Into, l.Commit, t.ID, err)
				}

				s.Log(t.Role, "landed", t.ID, landedWords(*t.Landed))
				fmt.Fprintf(a.out, "%s landed: %s\n", t.ID, landedWords(*t.Landed))

				return nil
			})
		},
	}

	c.Flags().StringVar(&into, "into", "", "the integration branch to move to this worktree's HEAD (next)")
	handoffFlag(c, &handoff)

	return c
}

// landedWords is a landing in words: `next 1234567 (was 89abcde)`.
func landedWords(l task.Landed) string {
	w := l.Into + " " + shortSHA(l.Commit)
	if l.Prev != "" {
		w += " (was " + shortSHA(l.Prev) + ")"
	}

	return w
}
