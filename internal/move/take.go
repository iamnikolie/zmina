package move

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// CrewRepo reports whether the repository at abs is one of this crew's: the crew's own directory, a role's directory, or a repository
// directly under the crew's directory, or one a task of this node's ledger already works in. The bundle names a repository by its top
// level, home-relative; nothing outside the crew's is looked at on another node's word.
func CrewRepo(cr *crew.Crew, known []task.Task, abs string) bool {
	if cr.Dir != "" && (samePlace(cr.Dir, abs) || samePlace(filepath.Dir(abs), cr.Dir)) {
		return true
	}

	for _, name := range cr.Names() {
		if r := cr.Roles[name]; r != nil && r.Dir != "" {
			if top, err := worktree.TopLevel(r.Dir); err == nil && samePlace(top, abs) {
				return true
			}
		}
	}

	for _, t := range known {
		if t.Repo != "" && samePlace(t.Repo, abs) {
			return true
		}
	}

	return false
}

// RefuseCancelled is the refusal of a take of a move that was called off at this node.
func RefuseCancelled(layout crew.Layout, id string) error {
	gone, err := Aborted(layout, id)

	switch {
	case err != nil:
		return err
	case gone:
		return fmt.Errorf("the move %s was called off at this node: no take of it runs (it was aborted; zmina seat move <role> <node> --abort %s makes the other node say so too)", id, id)
	}

	return nil
}

// DropTakeRefs takes the refs the take kept away: the local ones, and the private ref of each task's uncommitted work on origin. A ref
// that stays on origin is clutter, not work: the receipt is what the move stands on.
func DropTakeRefs(ctx context.Context, b Bundle, repos []string) {
	var refs []RefAt

	for i, bt := range b.Tasks {
		if repos[i] == "" || bt.Branch == "" {
			continue
		}

		if local, err := worktree.MoveRefs(repos[i], b.Move); err == nil {
			for _, r := range local {
				refs = append(refs, RefAt{repos[i], r})
			}
		}

		if bt.WIP != "" {
			refs = append(refs, RefAt{repos[i], worktree.MoveRef(b.Move, TaskNumber(bt.ID))})
		}
	}

	if ctx.Err() != nil {
		ctx = context.Background()
	}

	DropRefs(ctx, refs)
}

// TakeBranch fetches the branch of origin into a private ref of the move, checks that it is the commit the bundle names, and makes the
// local branch at it, so that the local branch equals origin's and the role's next push is a plain one. The uncommitted work, when the
// task carries some, is fetched from its own private ref and must be one commit over that tip.
func TakeBranch(ctx context.Context, repo, id string, bt BTask) error {
	n := TaskNumber(bt.ID)

	sha, err := worktree.FetchContext(ctx, repo, bt.Branch, fmt.Sprintf("refs/zmina-move/%s/b%d", id, n))
	if err != nil {
		return err
	}

	if sha != bt.Tip {
		return fmt.Errorf("origin has %s at %s, not at %s that the move pushed: the branch moved since", bt.Branch, txt.Short12(sha), txt.Short12(bt.Tip))
	}

	if bt.WIP != "" {
		wip, err := worktree.FetchWIP(ctx, repo, id, n, fmt.Sprintf("refs/zmina-move/%s/w%d", id, n))
		if err != nil {
			return fmt.Errorf("the uncommitted work: %w", err)
		}

		if wip != bt.WIP {
			return fmt.Errorf("origin has the uncommitted work of the move at %s, not at %s that the bundle names", txt.Short12(wip), txt.Short12(bt.WIP))
		}

		if parent, err := worktree.RevParse(repo, wip+"^"); err != nil || parent != sha {
			return fmt.Errorf("the uncommitted work %s is not one commit over the tip %s", txt.Short12(wip), txt.Short12(sha))
		}
	}

	// A worktree that has the branch checked out is an earlier task's (this role was here before, or an earlier try of this take left a
	// task that was closed): the new task's worktree cannot have it too, and the branch is not moved under that one.
	if where, err := worktree.CheckedOutAt(repo, bt.Branch); err != nil {
		return err
	} else if where != "" {
		return fmt.Errorf("the branch %s is checked out in %s, an earlier task's worktree of this role here: remove it (git worktree remove, "+
			"zmina task gc), then --resume", bt.Branch, where)
	}

	have, err := worktree.Branch(repo, bt.Branch)
	if err != nil {
		return err
	}

	switch have {
	case "":
		return worktree.MakeBranch(repo, bt.Branch, sha)
	case sha:
		return nil
	}

	// A branch this node had of its own (the task came here before, and went away, and comes back): it goes forward to the commit the
	// move carries when that is a descendant of it.
	if ahead, err := worktree.IsAncestor(repo, have, sha); err == nil && ahead {
		return worktree.FastForward(repo, bt.Branch, have, sha)
	}

	return fmt.Errorf("the branch %s is here already, at %s, which is not an ancestor of the commit the move carries (%s)", bt.Branch, txt.Short12(have), txt.Short12(sha))
}
