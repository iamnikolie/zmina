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
// base: a later head that was merged holds every earlier one. head is the head it judged, empty when there is none to judge.
// It runs git in repo, bounded by ctx.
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

	for _, h := range heads {
		if h == "" || h == fork {
			continue
		}

		in, err := isAncestor(ctx, repo, h, base)
		if err != nil {
			return head, false, err
		}

		if in {
			return h, true, nil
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
