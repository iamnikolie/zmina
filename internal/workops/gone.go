package workops

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"

	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// GoneOwned is a branch or worktree a work owns (Work.Adopted) that its repository no longer has: Owned as the work file holds
// it, and TreeOnly when only its worktree is gone and the branch it named stays.
type GoneOwned struct {
	Work     string
	Owned    work.Owned
	TreeOnly bool
	// Why it goes: "" for gone from its repository, else what it is though it stands (NoWorkSlot, NoWorkGate).
	Why string
}

// Why a pile item that stands is taken off its work all the same: it holds no work, and the pass over the ownerless put it
// there before it knew so.
const (
	NoWorkSlot = "the check runner's slot"
	NoWorkGate = "the merge gate's worktree"
)

// Said is the end of the log line for it: `gone from its repository`, or `released: the check runner's slot`.
func (g GoneOwned) Said() string {
	if g.Why != "" {
		return "released: " + g.Why
	}

	return "gone from its repository"
}

// What is the gone part's name for a line: `branch next`, `worktree /x/agent-x (branch a)`; `worktree /x/agent-x` when only the
// worktree is gone.
func (g GoneOwned) What() string {
	if g.TreeOnly {
		return "worktree " + g.Owned.Worktree
	}

	return LooseItem{Branch: g.Owned.Branch, Worktree: g.Owned.Worktree}.Name()
}

type repoInventory struct {
	branches map[string]bool
	trees    map[string]worktree.Listed
}

func readInventory(ctx context.Context, repo string) (*repoInventory, error) {
	if !filepath.IsAbs(repo) {
		return nil, errors.New("expected an absolute repository path")
	}

	if _, err := os.Stat(repo); errors.Is(err, fs.ErrNotExist) {
		return &repoInventory{}, nil
	} else if err != nil {
		return nil, err
	}

	trees, err := worktree.Worktrees(ctx, repo)
	if err != nil {
		return nil, err
	}

	// If .git went away, git -C can silently find a parent repository.
	if len(trees) == 0 || !SameDir(trees[0].Path, repo) {
		return nil, errors.New("git did not list this directory as its main checkout")
	}

	branches, err := worktree.Branches(ctx, repo)
	if err != nil {
		return nil, err
	}

	h := &repoInventory{branches: map[string]bool{}, trees: map[string]worktree.Listed{}}
	for _, b := range branches {
		// for-each-ref can exit successfully with a warning and omit a
		// broken ref. The shared git reader includes warnings in its output.
		if !worktree.IsSHA(b.Head) {
			return nil, errors.New("git returned an incomplete branch list")
		}
		h.branches[b.Name] = true
	}

	for _, wt := range trees {
		if !wt.Prunable {
			h.trees[dirKey(wt.Path)] = wt
		}
	}

	return h, nil
}

// ReadGone checks the adopted items of each repository once, outside the state lock.
// A missing repository is gone. A failed or ambiguous git read leaves every item alone.
func ReadGone(ctx context.Context, works []work.Work) ([]GoneOwned, []string) {
	var (
		gone     []GoneOwned
		problems []string
		repos    = map[string]*repoInventory{}
	)

	for _, w := range works {
		for _, o := range w.Adopted {
			if ctx.Err() != nil {
				return gone, append(problems, ctx.Err().Error())
			}
			if o.Repo == "" || o.Worktree == "" && o.Branch == "" {
				continue
			}
			if o.Worktree != "" && !filepath.IsAbs(o.Worktree) {
				problems = append(problems, fmt.Sprintf("%s: expected an absolute worktree path: %s", w.ID, o.Worktree))
				continue
			}

			h, seen := repos[o.Repo]
			if !seen {
				var err error
				h, err = readInventory(ctx, o.Repo)
				if err != nil {
					problems = append(problems, o.Repo+": "+err.Error())
				}
				repos[o.Repo] = h
			}
			if h == nil {
				continue
			}

			g := GoneOwned{Work: w.ID, Owned: o}
			if o.Worktree == "" {
				if h.branches[o.Branch] {
					continue
				}
			} else if wt, live := h.trees[dirKey(o.Worktree)]; live {
				// A former slot may now hold a user's branch.
				g.Why = noWork(wt)
				if o.How != work.OwnedPile || o.Branch != "" || g.Why == "" {
					continue
				}
			} else {
				g.TreeOnly = h.branches[o.Branch]
			}

			gone = append(gone, g)
		}
	}

	return gone, problems
}

// noWork recognizes the detached checkouts reset between checks and merges.
func noWork(wt worktree.Listed) string {
	switch {
	case wt.Branch != "":
		return ""
	case IsCheckSlot(wt.Path, wt.Branch):
		return NoWorkSlot
	case loop.IsGateDir(wt.Path):
		return NoWorkGate
	}

	return ""
}

// checkSlotDir matches a slot of the machine's check runner (remote-verify): a detached worktree it keeps at
// <cache>/remote-verify/run-<n> and resets for each check it runs.
var checkSlotDir = regexp.MustCompile(`(?i)/remote-verify/run-[0-9]+$`)

// IsCheckSlot reports whether a worktree at path on branch (empty: detached) is a slot of the check runner: like the merge gate's
// worktree it holds no work.
func IsCheckSlot(path, branch string) bool {
	return branch == "" && checkSlotDir.MatchString(filepath.ToSlash(filepath.Clean(path)))
}
