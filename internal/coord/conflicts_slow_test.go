//go:build slow

package coord

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/testgit"
)

func TestCoordParallelBranches(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := t.TempDir()
	git := testgit.In(t, repo)
	git("init", "-q", "-b", "main")
	write := func(dir, file, text string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, file), []byte(text+"\n"), 0600))
		testgit.Run(t, dir, "add", file)
		testgit.Run(t, dir, "commit", "-qm", "update")
	}
	write(repo, "file name", "initial")
	makeTask := func(branch, file string) task.Task {
		dir := filepath.Join(t.TempDir(), branch)
		git("worktree", "add", "-q", "-b", branch, dir, "main")
		write(dir, file, branch)
		return task.Task{Role: "dev", Branch: branch, Worktree: dir, Repo: repo, Base: "main", State: task.Open}
	}
	tasks := map[string]task.Task{
		"a": makeTask("left", "file name"),
		"b": makeTask("right", "file name"),
		"c": makeTask("separate", "other"),
	}
	retired := makeTask("retired", "gone")
	git("worktree", "remove", retired.Worktree)
	git("branch", "-D", "retired")
	live := Parallel(t.Context(), map[string]task.Task{"live": retired}, 10)
	require.NotEmpty(t, live.Problems)
	retired.State = task.Done
	tasks["closed"] = retired
	before := git("show-ref")
	objects := git("count-objects", "-v")
	r := Parallel(context.Background(), tasks, 10)
	require.Empty(t, r.Problems)
	require.Equal(t, 1, r.Retired)
	require.Len(t, r.Pairs, 3)
	require.Equal(t, "conflict", r.Pairs[0].Status)
	require.Equal(t, []string{"file name"}, r.Pairs[0].Files)
	require.Equal(t, "clean", r.Pairs[1].Status)
	require.Equal(t, "clean", r.Pairs[2].Status)
	require.Equal(t, before, git("show-ref"))
	require.Equal(t, objects, git("count-objects", "-v"))
	require.Empty(t, git("status", "--porcelain"))
	limited := Parallel(context.Background(), tasks, 1)
	require.Len(t, limited.Pairs, 1)
	require.NotEmpty(t, limited.Problems)
	git("config", "merge.external.driver", "false")
	require.NotEmpty(t, Parallel(context.Background(), tasks, 10).Problems)
	git("config", "--unset", "merge.external.driver")
	git("merge", "--ff-only", "left")
	after := Parallel(context.Background(), tasks, 10)
	require.Len(t, after.Pairs, 1)
	require.Equal(t, "b", after.Pairs[0].Left.Ref)
}
