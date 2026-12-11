package worktree

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
)

type offlineKey struct{}

// OfflineGit confines the demo's Git settings, including those of the normal
// branch and ancestry readers, to its new, private home. No process-wide
// environment is changed. The caller supplies an empty directory for templates.
func OfflineGit(parent context.Context, home string) context.Context {
	return context.WithValue(parent, offlineKey{}, home)
}

func gitCommand(ctx context.Context, args ...string) *exec.Cmd {
	home, ok := ctx.Value(offlineKey{}).(string)
	if !ok {
		return exec.CommandContext(ctx, "git", args...)
	}
	args = append([]string{"-c", "core.hooksPath=" + os.DevNull, "-c", "commit.gpgSign=false", "-c", "gc.auto=0"}, args...)
	// Avoid PATH entries supplied by a project, along with GIT_DIR, hooks,
	// templates, helpers, injected configuration and network transports.
	cmd := exec.CommandContext(ctx, "/usr/bin/git", args...)
	cmd.Dir = home
	cmd.Env = []string{
		"HOME=" + home, "PATH=/usr/bin:/bin", "LC_ALL=C",
		"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_ATTR_NOSYSTEM=1",
		"GIT_CEILING_DIRECTORIES=" + home, "GIT_TEMPLATE_DIR=" + filepath.Join(home, "empty"),
		"GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=",
		"GIT_AUTHOR_NAME=Local Demo", "GIT_AUTHOR_EMAIL=demo@example.invalid",
		"GIT_COMMITTER_NAME=Local Demo", "GIT_COMMITTER_EMAIL=demo@example.invalid",
	}
	return cmd
}

// OfflineCommand builds a local Git command with the same environment as
// OfflineGit. The caller chooses fixed arguments for a new repository.
func OfflineCommand(ctx context.Context, home, repo string, args ...string) *exec.Cmd {
	return gitCmd(OfflineGit(ctx, home), true, append([]string{"-C", repo}, args...)...)
}
