package worktree

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// BranchHead is the commit branch points at in repo; empty, with no error, when the branch is not there.
func BranchHead(ctx context.Context, repo, branch string) (string, error) {
	exists, err := branchExists(ctx, repo, branch)
	if err != nil || !exists {
		return "", err
	}

	head, err := gitCtx(ctx, repo, "rev-parse", "--verify", "refs/heads/"+branch+"^{commit}")
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(head), nil
}

// MergedHead says whether a task's work is in its base: the branch's head is an ancestor of base, and is not fork, the commit
// the branch started at (a branch nothing was committed on is no merge). When the branch is gone the heads known of it are
// judged instead (the one the ticker last saw, the one the task's done check ran at), and it is merged when any of them is in
// base: a later head that was merged holds every earlier one. A base that is gone is stood in for by the repository's main
// lines (MainLines). head is the head it judged, empty when there is none to judge. It runs git in repo, bounded by ctx.
func MergedHead(ctx context.Context, repo, branch, base, fork string, known ...string) (head string, merged bool, err error) {
	var first string

	for _, k := range known {
		if k != "" {
			first = k

			break
		}
	}

	live, err := BranchHead(ctx, repo, branch)
	if err != nil {
		return first, false, err
	}

	heads := known
	if live != "" {
		heads = []string{live}
	}

	head = first
	if live != "" {
		head = live
	}

	// A base that is gone (a stacked task's, swept once it was merged) is no git failure: the heads are judged by the
	// repository's main lines, as Merged does, and none to judge by is a *BaseGoneError.
	bases := []string{base}

	has, err := commitExists(ctx, repo, base)
	if err != nil {
		return head, false, err
	}

	if !has {
		lines, err := MainLines(ctx, repo)
		if err != nil {
			return head, false, err
		}

		if len(lines) == 0 {
			return head, false, &BaseGoneError{Branch: branch, Base: base}
		}

		bases = bases[:0]
		for _, line := range lines {
			bases = append(bases, "refs/heads/"+line)
		}
	}

	for _, h := range heads {
		if h == "" || h == fork {
			continue
		}

		for _, b := range bases {
			in, err := isAncestor(ctx, repo, h, b)
			if err != nil {
				return head, false, err
			}

			if in {
				return h, true, nil
			}
		}
	}

	return head, false, nil
}

// isAncestor reports whether commit is in base.
func isAncestor(ctx context.Context, repo, commit, base string) (bool, error) {
	cctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()

	err := gitCmd(cctx, true, "-C", repo, "merge-base", "--is-ancestor", commit, base).Run()

	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 && cctx.Err() == nil {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("git merge-base: %w", err)
	}

	return true, nil
}
