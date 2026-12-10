package review

import (
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// BranchRound is the round of a new review of branch at head in repo: one more than the reviews of it filed before (dropped ones
// aside) whose head the branch still has and the repository's current branch does not, that is the reviews of this batch: once a
// batch is merged, its reviews' heads are on the current branch and the next batch starts at round 1 again.
func BranchRound(s *shift.Shift, repo, branch, head string) (int, error) {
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
