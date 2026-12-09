package worktree

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// Landing is a move of an integration branch (Into) to the commit checked out in a worktree (Commit), from the commit it pointed
// at when the move was planned (Prev). It moves only from Prev: a branch that moved since is left where it is.
type Landing struct {
	Dir    string
	Into   string
	Commit string
	Prev   string
}

// ErrNotIn is a landing refused because the branch's commit is not in the worktree's HEAD: the branch is not merged in yet, or its
// merge is still under way (a conflicted merge has not made its commit).
var ErrNotIn = errors.New("not in HEAD")

// ErrAtHead is a landing refused because the branch already points at the worktree's HEAD: there is nothing to move.
var ErrAtHead = errors.New("already at HEAD")

// ErrMoved is a landing refused because the branch moved after it was read: nothing changed.
var ErrMoved = errors.New("moved")

// PlanLand reads what landing dir's HEAD into the branch into would do and refuses what must not land: a branch that is not
// there, a symbolic ref (the move would go through it to the branch it names), one checked out in a worktree (moving it would
// leave that checkout behind its branch), a HEAD the branch already points at (ErrAtHead, with Commit and Prev read), and a HEAD
// that does not hold the branch's commit (ErrNotIn). repo, when set, is the repository the worktree must belong to. It changes
// nothing.
func PlanLand(ctx context.Context, dir, into, repo string) (Landing, error) {
	l := Landing{Dir: dir, Into: into}

	if strings.HasPrefix(into, "-") {
		return l, fmt.Errorf("%q is not a branch name", into)
	}

	if _, err := gitCtx(ctx, dir, "check-ref-format", "--branch", into); err != nil {
		return l, fmt.Errorf("%q is not a branch name", into)
	}

	if repo != "" {
		same, err := sameRepo(ctx, dir, repo)
		if err != nil {
			return l, err
		}

		if !same {
			return l, fmt.Errorf("%s is not a checkout of %s", dir, repo)
		}
	}

	head, err := gitCtx(ctx, dir, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return l, fmt.Errorf("%s has no commit checked out: %w", dir, err)
	}

	l.Commit = strings.TrimSpace(head)

	if l.Prev, err = BranchHead(ctx, dir, into); err != nil {
		return l, err
	}

	if l.Prev == "" {
		return l, fmt.Errorf("there is no branch %s: a landing moves a branch that is there", into)
	}

	if to, err := gitCtx(ctx, dir, "symbolic-ref", "-q", "refs/heads/"+into); err == nil {
		return l, fmt.Errorf("%s is a symbolic ref to %s: a landing moves a branch of its own, never one it names",
			into, strings.TrimSpace(to))
	}

	if at, err := checkedOut(ctx, dir, into); err != nil {
		return l, err
	} else if at != "" {
		return l, fmt.Errorf("%s is checked out in %s: an integration branch is moved, never checked out", into, at)
	}

	if l.Commit == l.Prev {
		return l, fmt.Errorf("%s is %w %s: nothing to land", into, ErrAtHead, short(l.Commit))
	}

	in, err := isAncestor(ctx, dir, l.Prev, l.Commit)
	if err != nil {
		return l, err
	}

	if !in {
		return l, fmt.Errorf("%s (%s) is %w (%s): merge it first (git merge --no-edit %s), finish the merge and verify",
			into, short(l.Prev), ErrNotIn, short(l.Commit), l.Prev)
	}

	return l, nil
}

// Move sets the branch to Commit if it still points at Prev (git update-ref with the old value): a branch that moved since the
// plan is left where it is, and the error is ErrMoved, naming where it is now. It sets the ref itself (--no-deref): one made a
// symbolic ref since the plan is replaced, never followed to the branch it names.
func (l Landing) Move(ctx context.Context) error {
	if _, err := gitCtx(ctx, l.Dir, "update-ref", "--no-deref", "-m", "zmina task land", "refs/heads/"+l.Into, l.Commit, l.Prev); err == nil {
		return nil
	}

	now, err := BranchHead(ctx, l.Dir, l.Into)
	if err != nil {
		return err
	}

	if now != l.Prev {
		return fmt.Errorf("%s %w from %s to %s: nothing changed; merge it again and land", l.Into, ErrMoved, short(l.Prev), short(now))
	}

	return fmt.Errorf("git update-ref %s did not move it from %s", l.Into, short(l.Prev))
}

// checkedOut is the worktree branch is checked out in, empty when none.
func checkedOut(ctx context.Context, dir, branch string) (string, error) {
	out, err := gitCtx(ctx, dir, "worktree", "list", "--porcelain")
	if err != nil {
		return "", err
	}

	at := ""

	for line := range strings.SplitSeq(out, "\n") {
		if p, ok := strings.CutPrefix(line, "worktree "); ok {
			at = p
		}

		if line == "branch refs/heads/"+branch {
			return at, nil
		}
	}

	return "", nil
}

// sameRepo says whether two checkouts share one repository (one common git dir).
func sameRepo(ctx context.Context, a, b string) (bool, error) {
	ca, err := commonDir(ctx, a)
	if err != nil {
		return false, err
	}

	cb, err := commonDir(ctx, b)
	if err != nil {
		return false, err
	}

	return ca == cb, nil
}

// commonDir is a checkout's common git dir, absolute and with its links resolved.
func commonDir(ctx context.Context, dir string) (string, error) {
	out, err := gitCtx(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", fmt.Errorf("%s is not in a git repository", dir)
	}

	p := strings.TrimSpace(out)
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}

	return filepath.Clean(p), nil
}

// InCheckout says whether dir is in the checkout whose top is top: its own top, with links resolved, is that one. A worktree of
// the same repository elsewhere is not.
func InCheckout(ctx context.Context, dir, top string) (bool, error) {
	out, err := gitCtx(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return false, fmt.Errorf("%s is not in a git checkout", dir)
	}

	return oneDir(strings.TrimSpace(out), top), nil
}
