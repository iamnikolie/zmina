package worktree

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// A review copy is a checkout a reviewer reads instead of the work's own worktree (auto_review's plant): a clone of the work's
// repository that shares its objects (git clone --shared) and has no remote. What is committed in it is written only into the
// copy's own objects, and no ref of the work's repository is ever set from it, so nothing made in it can reach the author's
// branch; removing the directory removes all of it.

// MakeCopy makes dst a review copy of the repository the checkout src belongs to, checked out at head on its own branch named
// branch (detached when branch is empty, a commit name, base itself or no valid branch name), with branch base set at what base
// is in src, so that `git -C dst diff <base>...HEAD` and `git log <branch>` read as they do in src. dst must not exist.
func MakeCopy(src, dst, head, base, branch string) error {
	ctx := context.Background()

	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("%s already exists", dst)
	}

	common, err := commonDir(ctx, src)
	if err != nil {
		return err
	}

	headCommit, err := commitOf(ctx, src, head)
	if err != nil {
		return err
	}

	baseCommit, err := commitOf(ctx, src, base)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}

	made := false

	defer func() {
		if !made {
			_ = os.RemoveAll(dst)
		}
	}()

	if _, err := gitCtx(ctx, filepath.Dir(dst), "clone", "-q", "--shared", "--no-checkout", common, dst); err != nil {
		return err
	}

	// No remote: a push from the copy has nowhere to go, and no branch of the work's repository shows in it as one of its own.
	if _, err := gitCtx(ctx, dst, "remote", "remove", "origin"); err != nil {
		return err
	}

	checkout := []string{"checkout", "-q", "--detach", headCommit}
	if branch != "" && branch != base && !IsSHA(branch) && CheckBranch(branch) == nil {
		checkout = []string{"checkout", "-q", "-B", branch, headCommit}
	}

	if _, err := gitCtx(ctx, dst, checkout...); err != nil {
		return err
	}

	if !IsSHA(base) && CheckBranch(base) == nil {
		if _, err := gitCtx(ctx, dst, "update-ref", "refs/heads/"+base, baseCommit); err != nil {
			return err
		}
	}

	made = true

	return nil
}

// commitOf is the commit name stands for in the checkout dir.
func commitOf(ctx context.Context, dir, name string) (string, error) {
	out, err := gitCtx(ctx, dir, "rev-parse", "--verify", "--quiet", name+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("%s is no commit in %s", name, dir)
	}

	return strings.TrimSpace(out), nil
}

// AmendCopy writes content as file (a path in the checkout) in review copy dst and amends its head commit with it: the commit
// keeps its message, author and dates, and its committer, so the copy's log reads as the work's. It returns the new head.
func AmendCopy(dst, file, content string) (string, error) {
	if err := IsCopy(dst); err != nil {
		return "", err
	}

	ctx := context.Background()
	path := filepath.Join(dst, filepath.FromSlash(file))

	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}

	if err := os.WriteFile(path, []byte(content), info.Mode().Perm()); err != nil {
		return "", err
	}

	if _, err := gitCtx(ctx, dst, "add", "--", file); err != nil {
		return "", err
	}

	out, err := gitCtx(ctx, dst, "log", "-1", "--format=%cn%x00%ce%x00%cI")
	if err != nil {
		return "", err
	}

	who := strings.Split(strings.TrimSpace(out), "\x00")
	if len(who) != 3 {
		return "", errors.New("the head's committer does not read")
	}

	env := []string{"GIT_COMMITTER_NAME=" + who[0], "GIT_COMMITTER_EMAIL=" + who[1], "GIT_COMMITTER_DATE=" + who[2],
		"GIT_CONFIG_COUNT=2", "GIT_CONFIG_KEY_0=commit.gpgsign", "GIT_CONFIG_VALUE_0=false", "GIT_CONFIG_KEY_1=core.hooksPath",
		"GIT_CONFIG_VALUE_1=" + os.DevNull}

	if _, err := gitEnv(ctx, dst, env, "commit", "-q", "--amend", "--no-edit", "--no-verify", "--allow-empty"); err != nil {
		return "", err
	}

	return commitOf(ctx, dst, "HEAD")
}

// IsCopy says whether dir is a review copy: a checkout of its own (a .git directory, not a worktree's .git file) that borrows
// its objects from another repository. Anything else is an error, and RemoveCopy leaves it alone.
func IsCopy(dir string) error {
	info, err := os.Stat(filepath.Join(dir, ".git"))
	if err != nil || !info.IsDir() {
		return fmt.Errorf("%s is no review copy: no .git directory", dir)
	}

	if _, err := os.Stat(filepath.Join(dir, ".git", "objects", "info", "alternates")); err != nil {
		return fmt.Errorf("%s is no review copy: it shares no objects", dir)
	}

	return nil
}

// RemoveCopy takes review copy dir away; a dir that is gone is no error, and one that is no review copy is not touched.
func RemoveCopy(dir string) error {
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err := IsCopy(dir); err != nil {
		return err
	}

	return os.RemoveAll(dir)
}

// Diff is the change of checkout dir from base to head as a reviewer reads it: git diff base...head, no color, no external
// diff driver.
func Diff(dir, base, head string) (string, error) {
	return gitCtx(context.Background(), dir, "diff", "--no-color", "--no-ext-diff", base+"..."+head)
}
