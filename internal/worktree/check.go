package worktree

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// ErrNotAWorktree is a path git does not list among the worktrees of the repository.
var ErrNotAWorktree = errors.New("not a worktree of the repository")

// listed is one entry of git worktree list --porcelain.
type listed struct {
	path, head, branch string
	locked, prunable   bool
	lockedWhy          string
}

// Check reports whether path is a worktree of repo that git finished making, on branch: git lists it among repo's worktrees,
// not locked (git keeps a worktree it is still making locked, "initializing", until its checkout is done) and not prunable,
// with branch checked out at a commit, and path is the top of its checkout. A path git does not list is ErrNotAWorktree.
func Check(repo, path, branch string) error {
	out, err := git(repo, "worktree", "list", "--porcelain")
	if err != nil {
		return err
	}

	var found *listed

	for _, e := range parseList(out) {
		if oneDir(e.path, path) {
			found = &e

			break
		}
	}

	switch {
	case found == nil:
		return fmt.Errorf("%s: %w %s", path, ErrNotAWorktree, repo)
	case found.locked:
		return fmt.Errorf("%s is locked (%s): git did not finish making it, or someone holds it", path, found.lockedWhy)
	case found.prunable:
		return fmt.Errorf("%s is prunable: git no longer finds its checkout", path)
	case found.branch != "refs/heads/"+branch:
		return fmt.Errorf("%s is on %q, not on branch %s", path, strings.TrimPrefix(found.branch, "refs/heads/"), branch)
	case found.head == "" || strings.Trim(found.head, "0") == "":
		return fmt.Errorf("%s stands at no commit", path)
	}

	top, err := TopLevel(path)
	if err != nil {
		return err
	}

	if !oneDir(top, path) {
		return fmt.Errorf("%s is not the top of a checkout (git says %s)", path, top)
	}

	return nil
}

// parseList reads git worktree list --porcelain.
func parseList(out string) []listed {
	var (
		all []listed
		cur *listed
	)

	for _, line := range strings.Split(out, "\n") {
		key, val, _ := strings.Cut(line, " ")

		if key == "worktree" {
			all = append(all, listed{path: val})
			cur = &all[len(all)-1]

			continue
		}

		if cur == nil {
			continue
		}

		switch key {
		case "HEAD":
			cur.head = val
		case "branch":
			cur.branch = val
		case "locked":
			cur.locked, cur.lockedWhy = true, val
			if val == "" {
				cur.lockedWhy = "no reason given"
			}
		case "prunable":
			cur.prunable = true
		}
	}

	return all
}

// oneDir reports whether a and b name one directory, links resolved where they resolve.
func oneDir(a, b string) bool {
	return resolved(a) == resolved(b)
}

func resolved(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}

	return filepath.Clean(p)
}
