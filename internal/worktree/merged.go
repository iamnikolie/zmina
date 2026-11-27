package worktree

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// MergedHead says whether a task's work is in its base: the branch's head (or, when the branch is gone, known, the head last
// seen) is an ancestor of base, and is not fork, the commit the branch started at (a branch nothing was committed on is no
// merge). head is the head it judged, empty when there is none to judge. It runs git in repo, bounded by ctx.
func MergedHead(ctx context.Context, repo, branch, base, fork, known string) (head string, merged bool, err error) {
	exists, err := branchExists(ctx, repo, branch)
	if err != nil {
		return known, false, err
	}

	head = known

	if exists {
		if head, err = gitCtx(ctx, repo, "rev-parse", "--verify", "refs/heads/"+branch+"^{commit}"); err != nil {
			return known, false, err
		}

		head = strings.TrimSpace(head)
	}

	if head == "" || head == fork {
		return head, false, nil
	}

	cctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()

	err = gitCmd(cctx, true, "-C", repo, "merge-base", "--is-ancestor", head, base).Run()

	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 && cctx.Err() == nil {
		return head, false, nil
	}

	if err != nil {
		return head, false, fmt.Errorf("git merge-base: %w", err)
	}

	return head, true, nil
}
