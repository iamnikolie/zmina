package workops

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// OwnerlessTimeout bounds the git reads of one listing of the ownerless.
var OwnerlessTimeout = 30 * time.Second

// SameDir compares ownership paths as git lists them, resolving links and folding case on macOS.
func SameDir(a, b string) bool { return dirKey(a) == dirKey(b) }

func dirKey(path string) string {
	path = worktree.Resolved(path)
	if runtime.GOOS == "darwin" {
		return strings.ToLower(path)
	}

	return path
}

// KeepsWork is the title of the work the pass over the ownerless files to keep the branches and worktrees it could not place.
const KeepsWork = "Branches and worktrees made outside tasks are each in their own work, or removed"

// KeepingWork is the open work that keeps the unsure ones: the one an earlier pass filed while it is open, else a new one.
func KeepingWork(s *shift.Shift) (work.Work, error) {
	works, _, err := (&work.Store{Dir: s.Crew.Layout().Works()}).Scan()
	if err != nil {
		return work.Work{}, err
	}

	for _, w := range works {
		if w.Title == KeepsWork && w.State.Open() {
			return w, nil
		}
	}

	w := work.Work{Title: KeepsWork, Why: "zmina found them with no task and no work to own them (zmina work ownerless)",
		DoneWhen: "zmina work show lists no branch or worktree adopted here", By: s.By, Lang: s.Crew.OwnerLang}

	made, err := (&work.Store{Dir: s.Crew.Layout().Works()}).Add(w, s.Now())
	if err != nil {
		return work.Work{}, err
	}

	s.Log("", "work", made.ID, "new, to keep the ownerless: "+made.Title)

	// zmina made it, and no role holds it: the dispatcher hears of it now, not when it has sat idle (work_idle_after).
	if _, err := s.Note("zmina", fmt.Sprintf("zmina made %s to keep the branches and worktrees no task or work owns (zmina work "+
		"show %s); it has no step: give it one (zmina task new <role> --work %s \"give each its work, or remove it\"), or close "+
		"it once they are sorted.", made.ID, made.ID, made.ID), false); err != nil {
		s.Log("", "work-failed", made.ID, "the dispatcher not told of it: "+err.Error())
	}

	return made, nil
}

// HandOwned reads what zmina work adopt names from git: a branch of the repository, or a worktree git lists, with its branch.
func HandOwned(parent context.Context, branch, tree, repo string) (work.Owned, error) {
	ctx, cancel := context.WithTimeout(parent, OwnerlessTimeout)
	defer cancel()

	if tree != "" {
		abs, err := filepath.Abs(tree)
		if err != nil {
			return work.Owned{}, err
		}

		top, err := worktree.MainCheckout(abs)
		if err != nil {
			return work.Owned{}, err
		}

		trees, err := worktree.Worktrees(ctx, top)
		if err != nil {
			return work.Owned{}, err
		}

		for _, wt := range trees {
			if !SameDir(wt.Path, abs) {
				continue
			}

			if wt.Main {
				return work.Owned{}, fmt.Errorf("%s is the repository's main checkout: it is no work's", abs)
			}

			return work.Owned{Repo: top, Branch: wt.Branch, Worktree: wt.Path, How: work.OwnedHand}, nil
		}

		return work.Owned{}, fmt.Errorf("%s: %w %s", abs, worktree.ErrNotAWorktree, top)
	}

	if repo == "" {
		repo = "."
	}

	abs, err := filepath.Abs(repo)
	if err != nil {
		return work.Owned{}, err
	}

	top, err := worktree.MainCheckout(abs)
	if err != nil {
		return work.Owned{}, err
	}

	head, err := worktree.BranchHead(ctx, top, branch)
	if err != nil {
		return work.Owned{}, err
	}

	if head == "" {
		return work.Owned{}, fmt.Errorf("%s has no branch %s", top, branch)
	}

	if branch == loop.Main {
		return work.Owned{}, fmt.Errorf("%s is the main line: it is no work's", branch)
	}

	return work.Owned{Repo: top, Branch: branch, How: work.OwnedHand}, nil
}

// AdoptLanded makes the works t is a step of own the integration branch it landed in. A work that does not read is a line on
// stderr: the landing stands.
func AdoptLanded(errOut io.Writer, s *shift.Shift, t task.Task, l task.Landed) {
	if t.Repo == "" || len(t.Works) == 0 {
		return
	}

	repo := t.Repo
	if top, err := worktree.MainCheckout(t.Repo); err == nil {
		repo = top
	}

	store := &work.Store{Dir: s.Crew.Layout().Works()}

	for _, id := range t.Works {
		if !work.ValidID(id) {
			continue // a work of another crew keeps its own branches
		}

		w, err := store.Get(id)
		if err != nil {
			fmt.Fprintf(errOut, "zmina: %s does not own %s: %v\n", id, l.Into, err)

			continue
		}

		o := work.Owned{Repo: repo, Branch: l.Into, How: work.OwnedLand, From: t.ID, By: s.By, At: s.Now()}
		if !w.Adopt(o, SameDir) {
			continue
		}

		w.Updated = s.Now()
		if err := store.Put(w); err != nil {
			fmt.Fprintf(errOut, "zmina: %s does not own %s: %v\n", id, l.Into, err)

			continue
		}

		s.Log(t.Role, "work", w.ID, "adopted branch "+l.Into+": "+t.ID+" landed in it")
	}
}
