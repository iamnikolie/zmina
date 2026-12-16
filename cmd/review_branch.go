package cmd

import (
	"fmt"
	"os"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/review"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// branchReview makes n a review of a whole branch (task new --kind review --branch): zmina reads the branch's head itself, now,
// and the review is of that head only. The repo is --repo, else the repository of the current directory (its main checkout, so
// that a review filed from a worktree names the repository, not the worktree). Its round is one more than the earlier reviews of
// the branch in this batch (review.BranchRound).
func branchReview(s *shift.Shift, n *ledger.NewTask, branch string) error {
	if n.Repo == "" {
		wd, err := os.Getwd()
		if err != nil {
			return err
		}

		main, err := worktree.MainCheckout(wd)
		if err != nil {
			return fmt.Errorf("--branch %s: the current directory is in no repository: give --repo", branch)
		}

		n.Repo = main
	}

	repo := crew.RouteRepo(s.Crew, n.Repo)

	head, err := worktree.Branch(repo, branch)
	if err != nil {
		return fmt.Errorf("--branch %s: %w", branch, err)
	}

	if head == "" {
		return fmt.Errorf("--branch %s: %s has no such branch", branch, repo)
	}

	round, err := review.BranchRound(s, repo, branch, head)
	if err != nil {
		return fmt.Errorf("--branch %s: %w", branch, err)
	}

	n.Review = &task.Review{Branch: branch, Head: head, Round: round}

	if n.Title == "" {
		n.Title = "Review of " + branch + " at " + txt.Short12(head)
	}

	return nil
}

// branchReviewClosed says, when a review of a branch is closed with its verdict, whether the branch still stands at the head the
// review is of. One that moved since the review was filed has a head the review never read: the review does not count for it,
// and the closer is told so. The verdict is logged (review-verdict) with the head it is of and, moved, the head the branch has now.
func (a *app) branchReviewClosed(s *shift.Shift, t task.Task) {
	r := t.Review
	if r == nil || r.Branch == "" || t.State != task.Done || r.Verdict == "" {
		return
	}

	detail := fmt.Sprintf("%s, round %d: %s at %s", r.Verdict, r.Round, r.Branch, txt.Short12(r.Head))

	now, err := worktree.Branch(t.Repo, r.Branch)

	switch {
	case err != nil || now == "":
		why := "it is gone"
		if err != nil {
			why = cli.RefusalReason(err)
		}

		detail += "; " + r.Branch + " not read now: " + why
		fmt.Fprintf(a.Err, "zmina: warning: %s: %s could not be read now (%s): a review counts only for the head it is of, %s\n",
			t.ID, r.Branch, why, txt.Short12(r.Head))
	case now != r.Head:
		detail += "; " + r.Branch + " is at " + txt.Short12(now) + " now: the review does not count for it"
		fmt.Fprintf(a.Out, "review: %s moved from %s to %s since %s was filed: the review is of %s only and does not count for %s "+
			"(a review of the head it has now: zmina task new --route --kind review --branch %s)\n",
			r.Branch, txt.Short12(r.Head), txt.Short12(now), t.ID, txt.Short12(r.Head), txt.Short12(now), r.Branch)
	}

	s.Log(t.Role, "review-verdict", t.ID, detail)
}

// branchReviewOf says whether t is a review of a whole branch rather than of a task.
func branchReviewOf(t task.Task) bool { return t.Review != nil && t.Review.Branch != "" }
