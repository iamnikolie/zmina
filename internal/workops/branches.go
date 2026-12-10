package workops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/reached"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// What a work's branch or worktree is now (WorkBranch.State).
const (
	// BranchLive: its step is still open and the branch is there.
	BranchLive = "live"
	// BranchLanded: the step's landing record (task.Reached) covers the branch: the work it saw reached its line.
	BranchLanded = "landed"
	// BranchKept: the step is closed and its work is not landed, and an open task's branch builds on it (its base).
	BranchKept = "kept"
	// BranchRemoved: the branch is gone and nothing records its work landed.
	BranchRemoved = "removed"
	// BranchUnlanded: the step is closed, the branch is there, and nothing records its work landed.
	BranchUnlanded = "unlanded"
)

// workBranchesFor bounds the git reads of one listing.
const workBranchesFor = 20 * time.Second

// WorkBranch is a branch and worktree a step of a work made, with what it is now. Whether its work landed is read from the step's
// landing record, never from ancestry, which a rebased landing or a branch stacked on another's loses.
type WorkBranch struct {
	// Task and Role are the step that made it.
	Task     string `json:"task"`
	Role     string `json:"role"`
	Repo     string `json:"repo"`
	Branch   string `json:"branch,omitempty"`
	Worktree string `json:"worktree,omitempty"`
	State    string `json:"state"`
	// Head is the branch's head now; empty when it is gone. BranchGone and WorktreeGone say what is no longer there.
	Head         string `json:"head,omitempty"`
	BranchGone   bool   `json:"branch_gone,omitempty"`
	WorktreeGone bool   `json:"worktree_gone,omitempty"`
	// Reached is the landing record when it covers the branch (where, at which commit, how zmina knows); Stale the record when the
	// branch went on past it, which says nothing of the work after it.
	Reached *task.Reached `json:"reached,omitempty"`
	Stale   *task.Reached `json:"stale,omitempty"`
	// KeptBy are the open tasks whose branch builds on this one.
	KeptBy []string `json:"kept_by,omitempty"`
	// Unread is why git could not be read, when it could not: the state is then the record's and the task's alone.
	Unread string `json:"unread,omitempty"`
}

// WorkBranches lists the branches and worktrees steps made, in their order, one per branch; all are every task of the crew, for
// the open ones that build on a branch.
func WorkBranches(steps, all []task.Task) []WorkBranch {
	ctx, cancel := context.WithTimeout(context.Background(), workBranchesFor)
	defer cancel()

	out := []WorkBranch{}
	seen := map[[2]string]bool{}

	for _, t := range steps {
		if t.Branch == "" && t.Worktree == "" {
			continue
		}

		key := [2]string{t.Repo, t.Branch}
		if t.Branch == "" {
			key = [2]string{t.Repo, "worktree " + t.Worktree}
		}

		if seen[key] {
			continue
		}

		seen[key] = true

		out = append(out, branchOf(ctx, t, all))
	}

	return out
}

// branchOf is what t's branch and worktree are now.
func branchOf(ctx context.Context, t task.Task, all []task.Task) WorkBranch {
	b := WorkBranch{Task: t.ID, Role: t.Role, Repo: t.Repo, Branch: t.Branch, Worktree: t.Worktree, KeptBy: builders(t, all)}

	if t.Worktree != "" {
		_, err := os.Stat(t.Worktree)
		b.WorktreeGone = errors.Is(err, os.ErrNotExist)
	}

	read := t.Branch != "" && t.Repo != ""
	if read {
		if _, err := os.Stat(t.Repo); errors.Is(err, os.ErrNotExist) {
			// The repository is gone, and every branch in it.
			b.BranchGone, read = true, false
		}
	}

	if read {
		head, err := worktree.BranchHead(ctx, t.Repo, t.Branch)
		if err != nil {
			b.Unread = gitWhy(err)
		}

		b.Head, b.BranchGone = head, err == nil && head == ""
	}

	if r := t.Reached; r != nil {
		covers := true

		if read && b.Unread == "" {
			var err error
			if covers, err = reached.Covers(ctx, t, *r); err != nil {
				b.Unread, covers = gitWhy(err), true
			}
		}

		if covers {
			b.Reached = r
		} else {
			b.Stale = r
		}
	}

	b.State = branchState(t, b)

	return b
}

// branchState is the state of b, made by t: landed by its record first, then live while t is open, then kept while an open task
// builds on it, removed when it is gone, else unlanded.
func branchState(t task.Task, b WorkBranch) string {
	gone := b.BranchGone || t.Branch == "" && b.WorktreeGone

	switch {
	case b.Reached != nil:
		return BranchLanded
	case gone:
		return BranchRemoved
	case t.State.Active():
		return BranchLive
	case len(b.KeptBy) > 0:
		return BranchKept
	default:
		return BranchUnlanded
	}
}

// builders are the open tasks other than t whose base is t's branch in its repository.
func builders(t task.Task, all []task.Task) []string {
	if t.Branch == "" {
		return nil
	}

	var out []string

	for _, o := range all {
		if o.ID != t.ID && o.Repo == t.Repo && o.Base == t.Branch && o.State.Active() {
			out = append(out, o.ID)
		}
	}

	return out
}

// gitWhy is a git error on one line.
func gitWhy(err error) string {
	line, _, _ := strings.Cut(strings.TrimSpace(err.Error()), "\n")

	return line
}

// BranchLine is b in words, for work show: `T-1  landed    api zmina/t-1 · main 1234567 by patch, recorded by ticker · …`.
func BranchLine(b WorkBranch) string {
	name := b.Branch
	if name == "" {
		name = "(no branch)"
	}

	parts := []string{filepath.Base(b.Repo) + " " + name}

	if r := b.Reached; r != nil {
		w := reached.Words(*r)
		if r.By != "" {
			w += ", recorded by " + r.By
		}

		parts = append(parts, w)
	}

	if r := b.Stale; r != nil && r.Head != "" {
		parts = append(parts, "went on past its landing at "+txt.ShortSHA(r.Head))
	}

	if b.Head != "" && b.State != BranchLanded {
		parts = append(parts, "head "+txt.ShortSHA(b.Head))
	}

	if len(b.KeptBy) > 0 {
		verb := " builds on it"
		if len(b.KeptBy) > 1 {
			verb = " build on it"
		}

		parts = append(parts, strings.Join(b.KeptBy, ", ")+verb)
	}

	switch {
	case b.Worktree == "":
	case b.WorktreeGone:
		parts = append(parts, "worktree removed")
	default:
		parts = append(parts, "worktree "+b.Worktree)
	}

	if b.BranchGone && b.Branch != "" && b.State != BranchRemoved {
		parts = append(parts, "branch removed")
	}

	if b.Unread != "" {
		parts = append(parts, "git: "+b.Unread)
	}

	return strings.Join(parts, " · ")
}
