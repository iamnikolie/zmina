// Package worktree gives a task its own git worktree and branch, so two seats never edit one checkout, and takes it
// away again once the branch is merged.
package worktree

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Timeout bounds every git call: a hung git must not hold zmina's lock.
var Timeout = time.Minute

// waitDelay is how long after the end of a call made under a Tree's Ctx zmina still waits for its output pipes: a
// process git started (a hook, a credential helper) that outlives it and holds them would keep Wait for as long as it
// lives, and the deadline would not be one. Calls with no Ctx wait as they always did.
const waitDelay = 2 * time.Second

// gitCmd is git in ctx; bounded gives up its pipes waitDelay after ctx ends.
func gitCmd(ctx context.Context, bounded bool, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", args...)

	if bounded {
		cmd.WaitDelay = waitDelay
	}

	return cmd
}

// Tree is one task's worktree.
type Tree struct {
	// Repo is the main checkout's top level.
	Repo string
	Path string
	// Branch is the task's branch; Base is the branch (or commit) it started from.
	Branch string
	Base   string
	// Ctx, when set, ends the git calls of Dirty and Merged when it is done (a sweep a signal stops). Remove does
	// not take it: a removal cut in the middle leaves a half-deleted worktree that no check can read, a slow one
	// only leaves the tick waiting, and each of its calls has Timeout.
	Ctx context.Context
}

// ctx is the context of the tree's reading calls.
func (t *Tree) ctx() context.Context {
	if t.Ctx != nil {
		return t.Ctx
	}

	return context.Background()
}

// TopLevel is the top of the git checkout dir is in.
func TopLevel(dir string) (string, error) {
	out, err := git(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("%s is not in a git repository", dir)
	}

	return strings.TrimSpace(out), nil
}

// MainCheckout is the top of the main checkout of the repository dir is in, from a linked worktree of it too: where the
// repository's branches are kept, which outlives any worktree. A repository with no main checkout answers with dir's own top.
func MainCheckout(dir string) (string, error) {
	out, err := git(dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", fmt.Errorf("%s is not in a git repository", dir)
	}

	if common := filepath.Clean(strings.TrimSpace(out)); filepath.Base(common) == ".git" {
		return filepath.Dir(common), nil
	}

	return TopLevel(dir)
}

// ResolveBase is the base a new branch starts from: base as given, else the repo's current branch, else (a detached
// checkout) its commit.
func ResolveBase(repo, base string) (string, error) {
	if base != "" {
		if _, err := git(repo, "rev-parse", "--verify", "--quiet", base+"^{commit}"); err != nil {
			return "", fmt.Errorf("base %q is not a branch or commit in %s", base, repo)
		}

		return base, nil
	}

	out, err := git(repo, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", err
	}

	if b := strings.TrimSpace(out); b != "HEAD" {
		return b, nil
	}

	out, err = git(repo, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(out), nil
}

// Add creates path as a worktree of repo on a new branch from base; an empty base is the repo's current branch.
func Add(repo, path, branch, base string) (*Tree, error) {
	top, err := TopLevel(repo)
	if err != nil {
		return nil, err
	}

	if base, err = ResolveBase(top, base); err != nil {
		return nil, err
	}

	if _, err := os.Stat(path); err == nil {
		return nil, fmt.Errorf("%s already exists", path)
	}

	if exists, err := branchExists(context.Background(), top, branch); err != nil {
		return nil, err
	} else if exists {
		return nil, fmt.Errorf("branch %s already exists in %s", branch, top)
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}

	if _, err := git(top, "worktree", "add", "-b", branch, path, base); err != nil {
		return nil, err
	}

	return &Tree{Repo: top, Path: path, Branch: branch, Base: base}, nil
}

// Dirty lists the worktree's uncommitted changes (git status --short, every untracked file listed whatever the user's
// status.showUntrackedFiles says), empty when clean. A worktree that is gone is clean.
func (t *Tree) Dirty() (string, error) {
	if _, err := os.Stat(t.Path); errors.Is(err, os.ErrNotExist) {
		return "", nil
	}

	out, err := gitCtx(t.ctx(), t.Path, "status", "--short", "--untracked-files=all")

	return strings.TrimSpace(out), err
}

// Head is the commit the worktree stands at.
func (t *Tree) Head() (string, error) {
	out, err := gitCtx(t.ctx(), t.Path, "rev-parse", "--verify", "HEAD")

	return strings.TrimSpace(out), err
}

// Ahead is how many commits the worktree has beyond its base (git rev-list --count <base>..HEAD): none for a branch
// nothing was committed on, or one whose work its base already has.
func (t *Tree) Ahead() (int, error) {
	out, err := gitCtx(t.ctx(), t.Path, "rev-list", "--count", t.Base+"..HEAD")
	if err != nil {
		return 0, err
	}

	n, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return 0, fmt.Errorf("git rev-list: %q is not a count", strings.TrimSpace(out))
	}

	return n, nil
}

// Since is how many commits the worktree has since the commit from (git rev-list --count <from>..HEAD).
func (t *Tree) Since(from string) (int, error) {
	out, err := gitCtx(t.ctx(), t.Path, "rev-list", "--count", from+"..HEAD")
	if err != nil {
		return 0, err
	}

	n, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return 0, fmt.Errorf("git rev-list: %q is not a count", strings.TrimSpace(out))
	}

	return n, nil
}

// Created is the commit the branch was made at: the first entry of its reflog, when that is the entry that made it.
// It is empty when git kept no such entry (the reflog is off or has expired), and the caller then does not know.
func (t *Tree) Created() (string, error) {
	out, err := gitCtx(t.ctx(), t.Path, "reflog", "show", "--format=%H %gs", "refs/heads/"+t.Branch)
	if err != nil {
		return "", err
	}

	lines := strings.Split(strings.TrimSpace(out), "\n")

	hash, subject, _ := strings.Cut(strings.TrimSpace(lines[len(lines)-1]), " ")
	if !strings.HasPrefix(subject, "branch: Created") || hash == "" {
		return "", nil
	}

	return hash, nil
}

// Merged reports whether every commit of the branch is in its base. A branch that no longer exists has nothing to
// lose and counts as merged.
//
// A base that no longer exists is no git failure: a task started on another task's branch (a stack) loses its base when
// that one is merged and its branch swept, and git would fail every time (exit 128, not a valid object name). The branch
// is judged by the repository's main line instead (MainLines): merged when it is in any of them, and nothing is lost by
// removing it. When it is in none, nothing can say it is merged: false and a *BaseGoneError, for the caller to keep the
// work and say so (a branch is never judged merged by a line it is not in).
func (t *Tree) Merged() (bool, error) {
	exists, err := branchExists(t.ctx(), t.Repo, t.Branch)
	if err != nil || !exists {
		return !exists, err
	}

	ctx, cancel := context.WithTimeout(t.ctx(), Timeout)
	defer cancel()

	has, err := commitExists(ctx, t.Repo, t.Base)
	if err != nil {
		return false, err
	}

	if !has {
		return t.mergedInMainLine(ctx)
	}

	err = gitCmd(ctx, t.Ctx != nil, "-C", t.Repo, "merge-base", "--is-ancestor", t.Branch, t.Base).Run()

	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 && ctx.Err() == nil {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("git merge-base: %w", err)
	}

	return true, nil
}

// BaseGoneError says a branch is not merged as far as anyone can tell: its base is gone, and it is in none of the
// repository's main lines (Lines, those there are; none when it has no main or master and origin/HEAD names none).
type BaseGoneError struct {
	Branch, Base string
	Lines        []string
}

func (e *BaseGoneError) Error() string {
	if len(e.Lines) == 0 {
		return fmt.Sprintf("branch %s is not merged: its base %s is gone, and the repository has no main or master to judge it by", e.Branch, e.Base)
	}

	return fmt.Sprintf("branch %s is not merged: its base %s is gone, and the branch is not in %s", e.Branch, e.Base, strings.Join(e.Lines, " or "))
}

// mergedInMainLine is Merged for a branch whose base is gone: whether the branch is in one of the repository's main lines.
func (t *Tree) mergedInMainLine(ctx context.Context) (bool, error) {
	lines, err := MainLines(ctx, t.Repo)
	if err != nil {
		return false, err
	}

	for _, line := range lines {
		in, err := isAncestor(ctx, t.Repo, "refs/heads/"+t.Branch, "refs/heads/"+line)
		if err != nil {
			return false, err
		}

		if in {
			return true, nil
		}
	}

	return false, &BaseGoneError{Branch: t.Branch, Base: t.Base, Lines: lines}
}

// MainLines are the branches of repo, as they exist there, that stand for its main line: the one origin/HEAD names, then
// main and master. Local branches only: that is where work is merged.
func MainLines(ctx context.Context, repo string) ([]string, error) {
	var candidates []string

	if out, err := gitCtx(ctx, repo, "symbolic-ref", "--short", "-q", "refs/remotes/origin/HEAD"); err == nil {
		if name := strings.TrimPrefix(strings.TrimSpace(out), "origin/"); name != "" {
			candidates = append(candidates, name)
		}
	}

	candidates = append(candidates, "main", "master")

	var lines []string

	for _, name := range candidates {
		if slices.Contains(lines, name) {
			continue
		}

		exists, err := branchExists(ctx, repo, name)
		if err != nil {
			return nil, err
		}

		if exists {
			lines = append(lines, name)
		}
	}

	return lines, nil
}

// commitExists tells whether rev names a commit in repo (git exit 1 for one that does not) from a git that failed. An empty rev
// names none.
func commitExists(ctx context.Context, repo, rev string) (bool, error) {
	if rev == "" {
		return false, nil
	}

	cctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()

	out, err := gitCmd(cctx, true, "-C", repo, "rev-parse", "--verify", "--quiet", rev+"^{commit}").CombinedOutput()

	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 && cctx.Err() == nil {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("git rev-parse: %s: %w", strings.TrimSpace(string(out)), err)
	}

	return true, nil
}

// Remove deletes the worktree and its branch. force also drops uncommitted changes and an unmerged branch.
func (t *Tree) Remove(force bool) error {
	if _, err := os.Stat(t.Path); err == nil {
		args := []string{"worktree", "remove", t.Path}
		if force {
			args = []string{"worktree", "remove", "--force", t.Path}
		}

		if _, err := git(t.Repo, args...); err != nil {
			return err
		}
	} else if _, err := git(t.Repo, "worktree", "prune"); err != nil {
		return err
	}

	exists, err := branchExists(context.Background(), t.Repo, t.Branch)
	if err != nil || !exists {
		return err
	}

	flag := "-d"
	if force {
		flag = "-D"
	}

	_, err = git(t.Repo, "branch", flag, t.Branch)

	return err
}

// RemoveLanded deletes the worktree and its branch once the branch's work is recorded in its line some other way than ancestry
// (a rebase, a batch, a squash), which git branch -d cannot see: the branch goes with -D, but the worktree is removed only when
// clean (git worktree remove refuses one with changes), and then the branch is left alone.
func (t *Tree) RemoveLanded() error {
	if t.Path != "" {
		if _, err := os.Stat(t.Path); err == nil {
			if _, err := git(t.Repo, "worktree", "remove", t.Path); err != nil {
				return err
			}
		} else if _, err := git(t.Repo, "worktree", "prune"); err != nil {
			return err
		}
	}

	exists, err := branchExists(context.Background(), t.Repo, t.Branch)
	if err != nil || !exists {
		return err
	}

	_, err = git(t.Repo, "branch", "-D", t.Branch)

	return err
}

// branchExists tells "no such branch" (git exit 1) from a git that failed.
func branchExists(parent context.Context, repo, branch string) (bool, error) {
	ctx, cancel := context.WithTimeout(parent, Timeout)
	defer cancel()

	out, err := gitCmd(ctx, parent.Done() != nil, "-C", repo, "show-ref", "--verify", "--quiet", "refs/heads/"+branch).CombinedOutput()

	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 && ctx.Err() == nil {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("git show-ref: %s: %w", strings.TrimSpace(string(out)), err)
	}

	return true, nil
}

func git(dir string, args ...string) (string, error) {
	return gitCtx(context.Background(), dir, args...)
}

// gitCtx is git that also ends when parent does.
func gitCtx(parent context.Context, dir string, args ...string) (string, error) {
	return gitEnv(parent, dir, nil, args...)
}

// gitEnv is gitCtx with env added to the environment git runs in (GIT_INDEX_FILE, for a snapshot that leaves the real
// index alone).
func gitEnv(parent context.Context, dir string, env []string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(parent, Timeout)
	defer cancel()

	cmd := gitCmd(ctx, parent.Done() != nil, append([]string{"-C", dir}, args...)...)
	if env != nil {
		cmd.Env = append(os.Environ(), env...)
	}

	out, err := cmd.CombinedOutput()
	if parent.Err() != nil {
		return "", fmt.Errorf("git %s: stopped: %w", args[0], parent.Err())
	}

	if ctx.Err() != nil {
		return "", fmt.Errorf("git %s: no answer in %s", args[0], Timeout)
	}

	if err != nil {
		return "", fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(string(out)))
	}

	return string(out), nil
}
