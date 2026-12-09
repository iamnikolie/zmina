package worktree

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Ways Reach found a head's work in a line.
const (
	// ReachMerge: the head is in the line.
	ReachMerge = "merge"
	// ReachPatch: every commit of the head's own has a commit of equal patch in the line.
	ReachPatch = "patch"
)

// ErrNoLine is a line Reach was asked about that the repository has no branch of.
var ErrNoLine = errors.New("no such branch")

// Reach says whether head's work is in line, a branch of repo, without asking that head be an ancestor of it alone: head is in
// the line (ReachMerge), or every commit of fork..head that is not a merge has a commit of equal patch in the line (ReachPatch,
// git cherry: a rebase, a cherry-pick, a branch stacked on another that went in rebased). fork is the commit the work started
// at; empty or not in the repository, every commit of head the line does not hold is judged. A head with no commit of its own
// to judge (only merges) is not found by patch. how is empty when the work is not in; at is the line's commit as read. Each git
// call is bounded by ctx and Timeout.
func Reach(ctx context.Context, repo, line, head, fork string) (how, at string, err error) {
	if at, err = BranchHead(ctx, repo, line); err != nil {
		return "", "", err
	}

	if at == "" {
		return "", "", fmt.Errorf("%s: %w", line, ErrNoLine)
	}

	if head == "" {
		return "", at, nil
	}

	in, err := isAncestor(ctx, repo, head, at)
	if err != nil {
		return "", at, err
	}

	if in {
		return ReachMerge, at, nil
	}

	args := []string{"cherry", at, head}

	if fork != "" && fork != head {
		if _, ferr := gitCtx(ctx, repo, "rev-parse", "--verify", "--quiet", fork+"^{commit}"); ferr == nil {
			args = append(args, fork)
		} else if ctx.Err() != nil {
			return "", at, ferr
		}
	}

	out, err := gitCtx(ctx, repo, args...)
	if err != nil {
		return "", at, err
	}

	// Each commit is a line, "- <sha>" when the line has its patch, "+ <sha>" when not.
	marks := 0

	for l := range strings.Lines(out) {
		mark, _, _ := strings.Cut(strings.TrimSpace(l), " ")

		switch mark {
		case "":
			continue
		case "-":
			marks++
		default:
			return "", at, nil
		}
	}

	if marks == 0 {
		return "", at, nil
	}

	return ReachPatch, at, nil
}

// Holds reports whether commit is in in (a commit or a branch) of repo: commit is in or an ancestor of it. It is bounded by ctx
// and Timeout.
func Holds(ctx context.Context, repo, commit, in string) (bool, error) {
	return isAncestor(ctx, repo, commit, in)
}

// Commit is the full name of rev in repo when it names a commit; an error when it names none. It is bounded by ctx and Timeout.
func Commit(ctx context.Context, repo, rev string) (string, error) {
	if rev == "" || strings.HasPrefix(rev, "-") {
		return "", fmt.Errorf("%q names no commit", rev)
	}

	out, err := gitCtx(ctx, repo, "rev-parse", "--verify", "--quiet", rev+"^{commit}")
	if err != nil {
		if ctx.Err() != nil {
			return "", err
		}

		return "", fmt.Errorf("%s has no commit %s", repo, rev)
	}

	return strings.TrimSpace(out), nil
}

// Ref is a branch of a repository and the commit it points at.
type Ref struct {
	Name string
	Head string
}

// Containing are the local branches of repo whose head holds commit (git for-each-ref --contains), each with its head. It is
// bounded by ctx and Timeout.
func Containing(ctx context.Context, repo, commit string) ([]Ref, error) {
	if commit == "" || strings.HasPrefix(commit, "-") {
		return nil, fmt.Errorf("%q names no commit", commit)
	}

	out, err := gitCtx(ctx, repo, "for-each-ref", "--contains", commit, "--format=%(objectname) %(refname:short)", "refs/heads/")
	if err != nil {
		return nil, err
	}

	var refs []Ref

	for l := range strings.Lines(out) {
		head, name, ok := strings.Cut(strings.TrimSpace(l), " ")
		if ok && name != "" {
			refs = append(refs, Ref{Name: name, Head: head})
		}
	}

	return refs, nil
}
