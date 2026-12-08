package crew

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// gitEnv gives the test's git an identity and no config of the machine's.
func gitEnv(t *testing.T) {
	t.Helper()

	for k, v := range map[string]string{
		"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME": "alex", "GIT_AUTHOR_EMAIL": "alex@example.com",
		"GIT_COMMITTER_NAME": "alex", "GIT_COMMITTER_EMAIL": "alex@example.com",
	} {
		t.Setenv(k, v)
	}
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()

	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	require.NoError(t, err, "git %v: %s", args, out)

	return strings.TrimSpace(string(out))
}

// newClone makes a bare remote and a clone of it with one commit on main; it returns the clone.
func newClone(t *testing.T) string {
	t.Helper()
	gitEnv(t)

	root := t.TempDir()
	remote := filepath.Join(root, "remote.git")
	clone := filepath.Join(root, "office")

	git(t, root, "init", "-q", "--bare", "-b", "main", remote)
	git(t, root, "clone", "-q", remote, clone)
	require.NoError(t, os.WriteFile(filepath.Join(clone, "README.md"), []byte("office\n"), 0o644))
	git(t, clone, "add", "README.md")
	git(t, clone, "commit", "-q", "-m", "start")
	git(t, clone, "push", "-q", "-u", "origin", "main")

	return clone
}

func TestReadSourceNoRepo(t *testing.T) {
	gitEnv(t)

	path := filepath.Join(t.TempDir(), "crew.yaml")
	require.NoError(t, os.WriteFile(path, []byte("roles: {}\n"), 0o600))

	s := ReadSource(path)
	require.Equal(t, SourceNoRepo, s.State)
	require.ErrorContains(t, s.StartErr(), "in no git repository")
	require.False(t, s.Committed())
}

func TestReadSourceStates(t *testing.T) {
	clone := newClone(t)
	file := filepath.Join(clone, "crew", "crew.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o755))
	require.NoError(t, os.WriteFile(file, []byte("roles: {}\n"), 0o644))

	// The crew loads it through a link from its own folder, as ~/.zmina/<crew>/crew.yaml does.
	link := filepath.Join(t.TempDir(), "crew.yaml")
	require.NoError(t, os.Symlink(file, link))

	s := ReadSource(link)
	require.Equal(t, SourceUntracked, s.State)
	require.Equal(t, "crew/crew.yaml", s.Rel)
	require.ErrorContains(t, s.StartErr(), "not committed")

	git(t, clone, "add", "crew/crew.yaml")
	s = ReadSource(link)
	require.Equal(t, SourceModified, s.State, "staged is not committed")

	git(t, clone, "commit", "-q", "-m", "crew")
	s = ReadSource(link)
	require.Equal(t, SourceClean, s.State)
	require.NoError(t, s.StartErr())
	require.Equal(t, "main", s.Branch)
	require.Equal(t, "origin/main", s.Upstream)
	require.Equal(t, 1, s.Ahead)
	require.Equal(t, 0, s.Behind)
	require.Len(t, s.Drift(), 1)
	require.Contains(t, s.Drift()[0], "1 commit not pushed")

	require.NoError(t, os.WriteFile(file, []byte("roles: {dev: {}}\n"), 0o644))
	s = ReadSource(link)
	require.Equal(t, SourceModified, s.State)
	require.ErrorContains(t, s.StartErr(), "changes not committed")

	// A file another change touched elsewhere in the clone does not count against the crew file.
	git(t, clone, "checkout", "--", "crew/crew.yaml")
	require.NoError(t, os.WriteFile(filepath.Join(clone, "README.md"), []byte("changed\n"), 0o644))
	require.Equal(t, SourceClean, ReadSource(link).State)
}

func TestReadSourceIgnored(t *testing.T) {
	clone := newClone(t)
	require.NoError(t, os.WriteFile(filepath.Join(clone, ".gitignore"), []byte("crew.yaml\n"), 0o644))
	git(t, clone, "add", ".gitignore")
	git(t, clone, "commit", "-q", "-m", "ignore")

	file := filepath.Join(clone, "crew.yaml")
	require.NoError(t, os.WriteFile(file, []byte("roles: {}\n"), 0o644))

	s := ReadSource(file)
	require.Equal(t, SourceIgnored, s.State)
	require.Error(t, s.StartErr())
}

func TestReadSourceBehind(t *testing.T) {
	clone := newClone(t)
	file := filepath.Join(clone, "crew.yaml")
	require.NoError(t, os.WriteFile(file, []byte("roles: {}\n"), 0o644))
	git(t, clone, "add", "crew.yaml")
	git(t, clone, "commit", "-q", "-m", "crew")
	git(t, clone, "push", "-q")

	// Another clone pushes a change; this one sees it only after a fetch.
	other := filepath.Join(t.TempDir(), "other")
	git(t, clone, "clone", "-q", git(t, clone, "remote", "get-url", "origin"), other)
	require.NoError(t, os.WriteFile(filepath.Join(other, "crew.yaml"), []byte("roles: {dev: {}}\n"), 0o644))
	git(t, other, "commit", "-q", "-am", "dev")
	git(t, other, "push", "-q")

	s := ReadSource(file)
	require.Equal(t, 0, s.Behind)
	require.NoError(t, FetchSource(s, SourceTimeout))

	s = ReadSource(file)
	require.Equal(t, 1, s.Behind)
	require.NoError(t, s.StartErr(), "a clone behind still runs what it holds")
	require.Contains(t, strings.Join(s.Drift(), "\n"), "1 commit behind origin/main")

	// Fetching changed nothing the crew runs.
	raw, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, "roles: {}\n", string(raw))
}

func TestCommitSourceCommitsOnlyTheCrewFile(t *testing.T) {
	clone := newClone(t)
	file := filepath.Join(clone, "crew.yaml")
	require.NoError(t, os.WriteFile(file, []byte("roles: {}\n"), 0o644))

	// A seat's change staged in the same clone stays staged and out of the commit.
	require.NoError(t, os.WriteFile(filepath.Join(clone, "README.md"), []byte("a seat's work\n"), 0o644))
	git(t, clone, "add", "README.md")

	committed, err := CommitSource(file, "crew: added dev")
	require.NoError(t, err)
	require.True(t, committed)
	require.Equal(t, "crew: added dev", git(t, clone, "log", "-1", "--format=%s"))
	require.Equal(t, "crew.yaml", git(t, clone, "show", "--name-only", "--format=", "HEAD"))
	require.Equal(t, "M  README.md", git(t, clone, "status", "--porcelain", "README.md"))
	require.Equal(t, SourceClean, ReadSource(file).State)

	committed, err = CommitSource(file, "again")
	require.NoError(t, err)
	require.False(t, committed, "nothing to commit")

	// A file in no repository is left as it is.
	elsewhere := filepath.Join(t.TempDir(), "crew.yaml")
	require.NoError(t, os.WriteFile(elsewhere, []byte("roles: {}\n"), 0o600))
	committed, err = CommitSource(elsewhere, "x")
	require.NoError(t, err)
	require.False(t, committed)
}

func TestHistoryCommitGoesToTheSource(t *testing.T) {
	clone := newClone(t)
	file := filepath.Join(clone, "crew.yaml")
	require.NoError(t, os.WriteFile(file, []byte("roles:\n  dev: {}\n"), 0o644))
	git(t, clone, "add", "crew.yaml")
	git(t, clone, "commit", "-q", "-m", "crew")

	// The crew's own folder holds a link and the history, as ~/.zmina/<crew>/ does.
	home := t.TempDir()
	link := filepath.Join(home, "crew.yaml")
	require.NoError(t, os.Symlink(file, link))

	saved, err := HistoryOf(link).Commit(link, []byte("roles:\n  dev: {model: opus}\n"), "hand", "zmina seat set dev")
	require.NoError(t, err)
	require.NoError(t, saved.SourceErr)
	require.True(t, saved.Committed)

	// Written through the link: the link stays, the clone's file changed and is committed.
	fi, err := os.Lstat(link)
	require.NoError(t, err)
	require.NotZero(t, fi.Mode()&os.ModeSymlink)
	require.Equal(t, SourceClean, ReadSource(link).State)
	require.Contains(t, git(t, clone, "log", "-1", "--format=%B"), "by zmina seat set dev (hand)")

	// The history stays in the crew's folder, not in the clone.
	_, err = os.Stat(filepath.Join(home, "crew.d", "history"))
	require.NoError(t, err)
	_, err = os.Stat(filepath.Join(clone, "crew.d"))
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestReadFolder(t *testing.T) {
	clone := newClone(t)
	agents := filepath.Join(clone, "agents")
	require.NoError(t, os.MkdirAll(filepath.Join(agents, "dev"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(agents, "dev", "AGENT.md"), []byte("dev\n"), 0o644))
	git(t, clone, "add", "agents")
	git(t, clone, "commit", "-q", "-m", "agents")

	f := ReadFolder("agents", agents)
	require.NoError(t, f.Err)
	require.Empty(t, f.Changed)
	require.Empty(t, f.Line())

	require.NoError(t, os.WriteFile(filepath.Join(agents, "dev", "AGENT.md"), []byte("dev, changed\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(agents, "new.md"), []byte("x\n"), 0o644))
	git(t, clone, "mv", "README.md", "READ.md")

	f = ReadFolder("agents", agents)
	require.ElementsMatch(t, []string{"dev/AGENT.md", "new.md"}, f.Changed, "only the folder's own files")
	require.Contains(t, f.Line(), "2 files not committed")

	out := ReadFolder("agents", t.TempDir())
	require.Empty(t, out.Repo)
	require.Contains(t, out.Line(), "in no git repository")
}

// A seat holding the clone's index lock for a moment does not fail the commit of a seat edit.
func TestCommitSourceWaitsOutAnIndexLock(t *testing.T) {
	clone := newClone(t)
	file := filepath.Join(clone, "crew.yaml")
	require.NoError(t, os.WriteFile(file, []byte("roles: {}\n"), 0o644))

	lock := filepath.Join(clone, ".git", "index.lock")
	require.NoError(t, os.WriteFile(lock, nil, 0o644))

	keep := gitLockPause
	gitLockPause = 50 * time.Millisecond
	t.Cleanup(func() { gitLockPause = keep })

	go func() {
		time.Sleep(120 * time.Millisecond)
		_ = os.Remove(lock)
	}()

	committed, err := CommitSource(file, "crew")
	require.NoError(t, err)
	require.True(t, committed)
}
