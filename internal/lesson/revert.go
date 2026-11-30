package lesson

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// revertLine is the line git revert (and GitLab's Revert button) writes in a revert's message.
var revertLine = regexp.MustCompile(`This reverts commit ([0-9a-f]{7,64})`)

// revertScan is how many reverts on the target a look reads back, the newest.
const revertScan = 2000

// Reverts are the landed lessons (Lesson.Commit set) a commit of into reverts — by zmina lesson revert, git revert or
// the forge's Revert button: each lesson with the revert's commit. A look that fails finds none.
func Reverts(ctx context.Context, repo, into string, landed []Lesson) []Applied {
	if len(landed) == 0 {
		return nil
	}

	out, err := GitContext(ctx, repo, "log", "-n", fmt.Sprint(revertScan), "--format=%H%x00%B%x1e",
		"--grep=This reverts commit", into)
	if err != nil {
		return nil
	}

	var found []Applied

	seen := map[string]bool{}

	for rec := range strings.SplitSeq(out, "\x1e") {
		sha, body, ok := strings.Cut(strings.TrimSpace(rec), "\x00")
		if !ok {
			continue
		}

		for _, m := range revertLine.FindAllStringSubmatch(body, -1) {
			for _, l := range landed {
				if l.Commit != "" && !seen[l.ID] && strings.HasPrefix(l.Commit, m[1]) {
					seen[l.ID] = true

					found = append(found, Applied{ID: l.ID, File: l.Reason, Commit: sha})
				}
			}
		}
	}

	return found
}

// ErrReverted is Revert's answer for a lesson whose commit the target reverts already.
var ErrReverted = errors.New("reverted already")

// Revert takes a lesson zmina landed (Lesson.Commit) back off <remote>/<branch>: git revert of its commit in a worktree
// of zmina's own cut from the target as the remote has it (the checkout's unpushed commits are not in it), pushed as a
// fast-forward through the repository's pre-push hook, only when it is one commit undoing exactly that commit's files.
// It returns the revert's commit; with ErrReverted, the commit that reverted it before.
func Revert(ctx context.Context, repo, remote, branch, work string, l Lesson) (string, error) {
	if remote == "" {
		remote = "origin"
	}

	if l.Commit == "" {
		return "", fmt.Errorf("%s was not landed by zmina: no commit of its own to revert", l.ID)
	}

	if _, err := GitContext(ctx, repo, "fetch", "-q", remote, branch); err != nil {
		return "", err
	}

	into := remote + "/" + branch

	if r := Reverts(ctx, repo, into, []Lesson{l}); len(r) > 0 {
		return r[0].Commit, ErrReverted
	}

	if !isAncestor(repo, l.Commit, into) {
		return "", fmt.Errorf("%s: its commit %s is not on %s", l.ID, shortCommit(l.Commit), into)
	}

	wt := filepath.Join(work, "revert-"+l.ID)
	_, _ = Git(repo, "worktree", "remove", "--force", wt)

	if _, err := GitContext(ctx, repo, "worktree", "add", "-q", "--detach", wt, into); err != nil {
		return "", err
	}

	defer func() { _, _ = Git(repo, "worktree", "remove", "--force", wt) }()

	if _, err := GitContext(ctx, wt, "revert", "--no-edit", l.Commit); err != nil {
		_, _ = Git(wt, "revert", "--abort")

		return "", fmt.Errorf("the revert of %s (%s) does not apply cleanly on %s: a later edit touched its lines; revert "+
			"it by hand, then the next lessons run marks it reverted", l.ID, shortCommit(l.Commit), into)
	}

	sha, err := Git(wt, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}

	commits, _ := Git(repo, "rev-list", into+".."+sha)
	want, _ := Git(repo, "diff-tree", "--no-commit-id", "--name-only", "-r", l.Commit)
	got, _ := Git(repo, "diff-tree", "--no-commit-id", "--name-only", "-r", sha)

	if commits != sha || want == "" || got != want {
		return "", fmt.Errorf("refusing to push the revert of %s: it is not one commit undoing %s", l.ID, want)
	}

	if out, err := gitCombined(ctx, repo, "push", remote, sha+":refs/heads/"+branch); err != nil {
		return "", fmt.Errorf("push the revert of %s: %w: %s", l.ID, err, lastLine(out))
	}

	return sha, nil
}

func shortCommit(s string) string {
	if len(s) > 7 {
		return s[:7]
	}

	return s
}
