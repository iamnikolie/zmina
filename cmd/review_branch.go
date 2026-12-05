package cmd

import (
	"fmt"
	"os"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// branchReview makes n a review of a whole branch (task new --kind review --branch): zmina reads the branch's head itself, now,
// and the review is of that head only. The repo is --repo, else the repository of the current directory (its main checkout, so
// that a review filed from a worktree names the repository, not the worktree). Its round is one more than the earlier reviews of
// the branch in this batch (branchRound).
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

	repo := routeRepo(s.Crew, n.Repo)

	head, err := worktree.Branch(repo, branch)
	if err != nil {
		return fmt.Errorf("--branch %s: %w", branch, err)
	}

	if head == "" {
		return fmt.Errorf("--branch %s: %s has no such branch", branch, repo)
	}

	round, err := branchRound(s, repo, branch, head)
	if err != nil {
		return fmt.Errorf("--branch %s: %w", branch, err)
	}

	n.Review = &task.Review{Branch: branch, Head: head, Round: round}

	if n.Title == "" {
		n.Title = "Review of " + branch + " at " + short12(head)
	}

	return nil
}

// branchRound is the round of a new review of branch at head in repo: one more than the reviews of it filed before (dropped ones
// aside) whose head the branch still has and the repository's current branch does not, that is the reviews of this batch: once a
// batch is merged, its reviews' heads are on the current branch and the next batch starts at round 1 again.
func branchRound(s *shift.Shift, repo, branch, head string) (int, error) {
	base, err := worktree.RevParse(repo, "HEAD")
	if err != nil {
		return 0, err
	}

	all, err := s.Tasks.All()
	if err != nil {
		return 0, err
	}

	round := 1

	for _, t := range all {
		r := t.Review
		if r == nil || r.Branch != branch || t.State == task.Dropped || !worktree.IsSHA(r.Head) || t.Repo == "" ||
			crew.ResolvePath("", t.Repo) != repo {
			continue
		}

		if in, err := worktree.IsAncestor(repo, r.Head, head); err != nil || !in {
			continue
		}

		if base != "" {
			if merged, err := worktree.IsAncestor(repo, r.Head, base); err == nil && merged {
				continue
			}
		}

		round++
	}

	return round, nil
}

// branchReviewClosed says, when a review of a branch is closed with its verdict, whether the branch still stands at the head the
// review is of. One that moved since the review was filed has a head the review never read: the review does not count for it,
// and the closer is told so. The verdict is logged (review-verdict) with the head it is of and, moved, the head the branch has now.
func (a *app) branchReviewClosed(s *shift.Shift, t task.Task) {
	r := t.Review
	if r == nil || r.Branch == "" || t.State != task.Done || r.Verdict == "" {
		return
	}

	detail := fmt.Sprintf("%s, round %d: %s at %s", r.Verdict, r.Round, r.Branch, short12(r.Head))

	now, err := worktree.Branch(t.Repo, r.Branch)

	switch {
	case err != nil || now == "":
		why := "it is gone"
		if err != nil {
			why = refusalReason(err)
		}

		detail += "; " + r.Branch + " not read now: " + why
		fmt.Fprintf(a.err, "zmina: warning: %s: %s could not be read now (%s): a review counts only for the head it is of, %s\n",
			t.ID, r.Branch, why, short12(r.Head))
	case now != r.Head:
		detail += "; " + r.Branch + " is at " + short12(now) + " now: the review does not count for it"
		fmt.Fprintf(a.out, "review: %s moved from %s to %s since %s was filed: the review is of %s only and does not count for %s "+
			"(a review of the head it has now: zmina task new --route --kind review --branch %s)\n",
			r.Branch, short12(r.Head), short12(now), t.ID, short12(r.Head), short12(now), r.Branch)
	}

	s.Log(t.Role, "review-verdict", t.ID, detail)
}

// branchReviewOf says whether t is a review of a whole branch rather than of a task.
func branchReviewOf(t task.Task) bool { return t.Review != nil && t.Review.Branch != "" }
