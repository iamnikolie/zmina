package worktree

import (
	"context"
	"strconv"
	"strings"
)

// BranchAt is a local branch of a repository and the commit it points at.
type BranchAt struct {
	Name string `json:"name"`
	Head string `json:"head"`
}

// Branches are the local branches of repo, by name. It is bounded by ctx and Timeout.
func Branches(ctx context.Context, repo string) ([]BranchAt, error) {
	out, err := gitCtx(ctx, repo, "for-each-ref", "--format=%(objectname) %(refname)", "refs/heads/")
	if err != nil {
		return nil, err
	}

	var all []BranchAt

	for l := range strings.Lines(out) {
		head, ref, ok := strings.Cut(strings.TrimSpace(l), " ")
		if !ok {
			continue
		}

		all = append(all, BranchAt{Name: strings.TrimPrefix(ref, "refs/heads/"), Head: head})
	}

	return all, nil
}

// Listed is a worktree of a repository as git lists it: its directory, the commit it stands at, its branch (empty when
// detached), whether it is the main checkout (git lists that one first) and whether git no longer finds its checkout.
type Listed struct {
	Path     string `json:"path"`
	Head     string `json:"head,omitempty"`
	Branch   string `json:"branch,omitempty"`
	Main     bool   `json:"main,omitempty"`
	Prunable bool   `json:"prunable,omitempty"`
}

// Worktrees are the worktrees of repo, the main checkout first. It is bounded by ctx and Timeout.
func Worktrees(ctx context.Context, repo string) ([]Listed, error) {
	out, err := gitCtx(ctx, repo, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}

	var all []Listed

	for i, e := range parseList(out) {
		all = append(all, Listed{Path: e.path, Head: e.head, Branch: strings.TrimPrefix(e.branch, "refs/heads/"), Main: i == 0,
			Prunable: e.prunable})
	}

	return all, nil
}

// Ahead is how many commits head has that line does not. It is bounded by ctx and Timeout.
func Ahead(ctx context.Context, repo, line, head string) (int, error) {
	out, err := gitCtx(ctx, repo, "rev-list", "--count", line+".."+head)
	if err != nil {
		return 0, err
	}

	return strconv.Atoi(strings.TrimSpace(out))
}

// SamePath reports whether a and b name one directory, links resolved where they resolve.
func SamePath(a, b string) bool { return oneDir(a, b) }

// Resolved is p with its links resolved, or p cleaned when it does not resolve.
func Resolved(p string) string { return resolved(p) }
