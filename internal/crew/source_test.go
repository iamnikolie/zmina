package crew

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/testgit"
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

// newClone makes a bare remote and a clone of it with one commit on main; it returns the clone.
func newClone(t *testing.T) string {
	t.Helper()
	gitEnv(t)

	root := t.TempDir()
	remote := filepath.Join(root, "remote.git")
	clone := filepath.Join(root, "office")

	testgit.Run(t, root, "init", "-q", "--bare", "-b", "main", remote)
	testgit.Run(t, root, "clone", "-q", remote, clone)
	require.NoError(t, os.WriteFile(filepath.Join(clone, "README.md"), []byte("office\n"), 0o644))
	testgit.Run(t, clone, "add", "README.md")
	testgit.Run(t, clone, "commit", "-q", "-m", "start")
	testgit.Run(t, clone, "push", "-q", "-u", "origin", "main")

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

	testgit.Run(t, clone, "add", "crew/crew.yaml")
	s = ReadSource(link)
	require.Equal(t, SourceModified, s.State, "staged is not committed")

	testgit.Run(t, clone, "commit", "-q", "-m", "crew")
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
	testgit.Run(t, clone, "checkout", "--", "crew/crew.yaml")
	require.NoError(t, os.WriteFile(filepath.Join(clone, "README.md"), []byte("changed\n"), 0o644))
	require.Equal(t, SourceClean, ReadSource(link).State)
}

func TestReadSourceIgnored(t *testing.T) {
	clone := newClone(t)
	require.NoError(t, os.WriteFile(filepath.Join(clone, ".gitignore"), []byte("crew.yaml\n"), 0o644))
	testgit.Run(t, clone, "add", ".gitignore")
	testgit.Run(t, clone, "commit", "-q", "-m", "ignore")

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
	testgit.Run(t, clone, "add", "crew.yaml")
	testgit.Run(t, clone, "commit", "-q", "-m", "crew")
	testgit.Run(t, clone, "push", "-q")

	// Another clone pushes a change; this one sees it only after a fetch.
	other := filepath.Join(t.TempDir(), "other")
	testgit.Run(t, clone, "clone", "-q", testgit.Run(t, clone, "remote", "get-url", "origin"), other)
	require.NoError(t, os.WriteFile(filepath.Join(other, "crew.yaml"), []byte("roles: {dev: {}}\n"), 0o644))
	testgit.Run(t, other, "commit", "-q", "-am", "dev")
	testgit.Run(t, other, "push", "-q")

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
	testgit.Run(t, clone, "add", "README.md")

	committed, err := CommitSource(file, "crew: added dev")
	require.NoError(t, err)
	require.True(t, committed)
	require.Equal(t, "crew: added dev", testgit.Run(t, clone, "log", "-1", "--format=%s"))
	require.Equal(t, "crew.yaml", testgit.Run(t, clone, "show", "--name-only", "--format=", "HEAD"))
	require.Equal(t, "M  README.md", testgit.Run(t, clone, "status", "--porcelain", "README.md"))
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
	testgit.Run(t, clone, "add", "crew.yaml")
	testgit.Run(t, clone, "commit", "-q", "-m", "crew")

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
	require.Contains(t, testgit.Run(t, clone, "log", "-1", "--format=%B"), "by zmina seat set dev (hand)")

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
	testgit.Run(t, clone, "add", "agents")
	testgit.Run(t, clone, "commit", "-q", "-m", "agents")

	f := ReadFolder("agents", agents)
	require.NoError(t, f.Err)
	require.Empty(t, f.Changed)
	require.Empty(t, f.Line())

	require.NoError(t, os.WriteFile(filepath.Join(agents, "dev", "AGENT.md"), []byte("dev, changed\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(agents, "new.md"), []byte("x\n"), 0o644))
	testgit.Run(t, clone, "mv", "README.md", "READ.md")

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

// behindClone is a clone one commit behind its remote after a fetch: another clone pushed README.md again. It returns the clone,
// the commit it is at, and what the file will say once it is pulled.
func behindClone(t *testing.T) (clone, head string) {
	t.Helper()

	clone = newClone(t)
	head = testgit.Run(t, clone, "rev-parse", "HEAD")

	other := filepath.Join(t.TempDir(), "other")
	testgit.Run(t, clone, "clone", "-q", testgit.Run(t, clone, "remote", "get-url", "origin"), other)
	require.NoError(t, os.WriteFile(filepath.Join(other, "README.md"), []byte("office, changed\n"), 0o644))
	testgit.Run(t, other, "commit", "-q", "-am", "change")
	testgit.Run(t, other, "push", "-q")

	require.NoError(t, FetchSource(ReadSource(filepath.Join(clone, "README.md")), SourceTimeout))

	return clone, head
}

func readmeOf(t *testing.T, clone string) string {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join(clone, "README.md"))
	require.NoError(t, err)

	return string(raw)
}

// A clone behind its remote with a clean tree and nothing of its own is moved by a fast-forward and nothing else: no commit of its
// own, no push, the branch the same.
func TestFastForwardMovesACleanCloneBehind(t *testing.T) {
	clone, _ := behindClone(t)
	remote := testgit.Run(t, clone, "rev-parse", "origin/main")

	src := ReadSource(filepath.Join(clone, "README.md"))
	require.Equal(t, 1, src.Behind)

	m := FastForward(src)
	require.True(t, m.Done, "%+v", m)
	require.Empty(t, m.Refused)
	require.Empty(t, m.Unsure)
	require.Equal(t, remote[:8], m.Now)

	require.Equal(t, remote, testgit.Run(t, clone, "rev-parse", "HEAD"), "level with the remote branch")
	require.Equal(t, "main", testgit.Run(t, clone, "branch", "--show-current"))
	require.Equal(t, "office, changed\n", readmeOf(t, clone))
	require.Equal(t, remote, testgit.Run(t, clone, "rev-parse", "origin/main"), "the remote is not touched")

	again := ReadSource(filepath.Join(clone, "README.md"))
	require.Zero(t, again.Behind)

	require.Equal(t, Moved{}, FastForward(again), "nothing to do is not a refusal, nor a doubt")
}

// What another zmina did between the read and the call is not a refusal: the clone is found level, or on another branch, and
// nothing is told of it either way.
func TestFastForwardOfACloneThatMovedMeanwhileIsNoRefusal(t *testing.T) {
	clone, _ := behindClone(t)
	src := ReadSource(filepath.Join(clone, "README.md"))
	require.Equal(t, 1, src.Behind)

	// Another beat pulled it already: the source read before still says behind.
	testgit.Run(t, clone, "merge", "-q", "--ff-only", "@{upstream}")

	m := FastForward(src)
	require.False(t, m.Done)
	require.True(t, m.Level, "found level: the next read says so")
	require.Empty(t, m.Refused, "level is no reason to raise anything")

	// A seat switched the branch since the read.
	clone, _ = behindClone(t)
	src = ReadSource(filepath.Join(clone, "README.md"))
	testgit.Run(t, clone, "checkout", "-q", "-b", "side")

	m = FastForward(src)
	require.False(t, m.Done)
	require.Empty(t, m.Refused)
	require.NotEmpty(t, m.Unsure, "the read is old: nothing is known")
}

// A file of the clone's own that git ignores is not a change in its tree, and not zmina's to overwrite: when the remote branch starts
// tracking a file of that name, the clone stays as it is, and says why. Without --no-overwrite-ignore git would replace it.
func TestFastForwardNeverOverwritesAnIgnoredFile(t *testing.T) {
	clone := newClone(t)

	require.NoError(t, os.WriteFile(filepath.Join(clone, ".git", "info", "exclude"), []byte("local.env\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(clone, "local.env"), []byte("mine\n"), 0o644))
	require.Empty(t, testgit.Run(t, clone, "status", "--porcelain"), "ignored: no change in the tree")

	other := filepath.Join(t.TempDir(), "other")
	testgit.Run(t, clone, "clone", "-q", testgit.Run(t, clone, "remote", "get-url", "origin"), other)
	require.NoError(t, os.WriteFile(filepath.Join(other, "local.env"), []byte("theirs\n"), 0o644))
	testgit.Run(t, other, "add", "local.env")
	testgit.Run(t, other, "commit", "-q", "-m", "track local.env")
	testgit.Run(t, other, "push", "-q")
	require.NoError(t, FetchSource(ReadSource(filepath.Join(clone, "README.md")), SourceTimeout))

	head := testgit.Run(t, clone, "rev-parse", "HEAD")
	m := FastForward(ReadSource(filepath.Join(clone, "README.md")))
	require.False(t, m.Done, "%+v", m)
	require.NotEmpty(t, m.Refused, "it stays for a reason that lasts until a hand moves the file")
	require.Empty(t, m.Unsure)

	raw, err := os.ReadFile(filepath.Join(clone, "local.env"))
	require.NoError(t, err)
	require.Equal(t, "mine\n", string(raw), "the ignored file is as it was")
	require.Equal(t, head, testgit.Run(t, clone, "rev-parse", "HEAD"))
}

// A git that did not answer (a lock, a time out) refuses nothing: the clone may well be one that moves at the next try.
func TestFastForwardThatGitCouldNotAnswerIsNoRefusal(t *testing.T) {
	clone, _ := behindClone(t)
	src := ReadSource(filepath.Join(clone, "README.md"))
	require.Equal(t, 1, src.Behind)

	// A lock that stays: the merge cannot take the index.
	require.NoError(t, os.WriteFile(filepath.Join(clone, ".git", "index.lock"), nil, 0o644))

	head := testgit.Run(t, clone, "rev-parse", "HEAD")
	m := FastForward(src)
	require.False(t, m.Done)
	require.Empty(t, m.Refused, "%+v", m)
	require.NotEmpty(t, m.Unsure)
	require.Equal(t, head, testgit.Run(t, clone, "rev-parse", "HEAD"))
}

// Whatever would be lost stops it: a changed file, a new file, commits of its own, a merge half done; a clone on no branch follows
// none, so it is behind nothing. The clone is left
// exactly as it was.
func TestFastForwardTouchesNothingThatHoldsAChange(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(t *testing.T, clone string)
		why   string
		file  string
	}{
		{"changed file", func(t *testing.T, clone string) {
			require.NoError(t, os.WriteFile(filepath.Join(clone, "README.md"), []byte("mine\n"), 0o644))
		}, "1 changed or new file", "mine\n"},
		{"staged file", func(t *testing.T, clone string) {
			require.NoError(t, os.WriteFile(filepath.Join(clone, "notes.txt"), []byte("n\n"), 0o644))
			testgit.Run(t, clone, "add", "notes.txt")
		}, "1 changed or new file", "office\n"},
		{"untracked file", func(t *testing.T, clone string) {
			require.NoError(t, os.WriteFile(filepath.Join(clone, "scratch.txt"), []byte("x\n"), 0o644))
		}, "1 changed or new file", "office\n"},
		{"commit of its own", func(t *testing.T, clone string) {
			require.NoError(t, os.WriteFile(filepath.Join(clone, "own.txt"), []byte("own\n"), 0o644))
			testgit.Run(t, clone, "add", "own.txt")
			testgit.Run(t, clone, "commit", "-q", "-m", "own")
		}, "of its own", "office\n"},
		{"detached", func(t *testing.T, clone string) {
			testgit.Run(t, clone, "checkout", "-q", "--detach")
		}, "", "office\n"}, // behind nothing: a clone on no branch follows none
		{"merge half done", func(t *testing.T, clone string) {
			head := testgit.Run(t, clone, "rev-parse", "HEAD")
			require.NoError(t, os.WriteFile(filepath.Join(clone, ".git", "MERGE_HEAD"), []byte(head+"\n"), 0o644))
		}, "in the middle of a merge", "office\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			clone, _ := behindClone(t)
			c.setup(t, clone)

			head := testgit.Run(t, clone, "rev-parse", "HEAD")
			status := testgit.Run(t, clone, "status", "--porcelain")

			m := FastForward(ReadSource(filepath.Join(clone, "README.md")))
			require.False(t, m.Done)
			require.Contains(t, m.Refused, c.why)
			require.Empty(t, m.Unsure, "a refusal is a reason, not a doubt")

			require.Equal(t, head, testgit.Run(t, clone, "rev-parse", "HEAD"), "HEAD stays")
			require.Equal(t, status, testgit.Run(t, clone, "status", "--porcelain"), "the tree stays")
			require.Equal(t, c.file, readmeOf(t, clone))
		})
	}
}

// The drifts carry what the owner's todo item says: a few words, a plain sentence and the command that fixes it; the commits not pushed
// keep the words a standing order of a crew matches.
func TestDriftsCarryTheirFixes(t *testing.T) {
	src := Source{State: SourceClean, Repo: "/work/acme office", Branch: "main", Upstream: "origin/main", Head: "0123456789",
		Behind: 2, Ahead: 1}

	got := map[DriftKind]DriftItem{}
	for _, d := range src.Drifts() {
		got[d.Kind] = d
	}

	behind := got[DriftBehind]
	require.Equal(t, "clone/work/acme office/behind/origin/main", behind.Cond, "the condition has no count, and tells the clone")
	require.Equal(t, "clone/work/acme office", behind.Duty, "the clone is what crews whose files lie in it share")
	require.Equal(t, "behind/origin/main/2", behind.Key)
	require.Contains(t, behind.Text, "2 commits behind origin/main")
	require.Contains(t, behind.Text, "It also has 1 commit of its own.")
	require.Equal(t, "git -C '/work/acme office' pull --rebase", behind.Fix, "a path with a space is quoted")

	ahead := got[DriftAhead]
	require.Equal(t, "the clone /work/acme office has 1 commit not pushed to origin/main: other nodes do not have them", ahead.Line)
	require.Empty(t, ahead.Fix, "commits not pushed are told to the dispatcher, not fixed here")

	src = Source{State: SourceClean, Repo: "/work/office", Branch: "main", Upstream: "origin/main", Behind: 1}
	require.Equal(t, "git -C /work/office pull --ff-only", src.Drifts()[0].Fix)

	src = Source{State: SourceClean, Repo: "/work/office", Branch: "dev", Head: "0123456789"}
	d := src.Drifts()[0]
	require.Equal(t, DriftNoUpstream, d.Kind)
	require.Equal(t, "git -C /work/office branch --set-upstream-to=origin/dev dev", d.Fix)
}

// A folder of settings is its own condition and its own duty, told by its path: two crews with a folder each in one clone do not share
// one, and two that use one folder do.
func TestFolderDriftsAreToldByTheirFolder(t *testing.T) {
	folder := func(dir string) DriftItem {
		src := Source{State: SourceClean, Repo: "/work/office", Branch: "main", Upstream: "origin/main", Head: "0123456789",
			Folders: []FolderSource{{What: "agents", Dir: dir, Repo: "/work/office", Changed: []string{"dev/AGENT.md"}}}}

		for _, d := range src.Drifts() {
			if d.Kind == DriftFolder {
				return d
			}
		}

		t.Fatal("no folder drift")

		return DriftItem{}
	}

	a, b := folder("/work/office/agents-a"), folder("/work/office/agents-b")
	require.Equal(t, "folder/work/office/agents-a/agents/changed", a.Cond)
	require.Equal(t, "folder/work/office/agents-a", a.Duty)
	require.NotEqual(t, a.Cond, b.Cond)
	require.NotEqual(t, a.Duty, b.Duty)
	require.Equal(t, a.Cond, folder("/work/office/agents-a").Cond, "the same folder is the same condition for any crew")
	require.Equal(t, "folder/agents/changed", a.Key, "the dispatcher's line key stays")

	// What git could not tell about is held, not raised.
	src := Source{State: SourceClean, Repo: "/work/office", Branch: "main", Upstream: "origin/main",
		Folders: []FolderSource{{What: "agents", Dir: "/work/office/agents-a", Err: errors.New("git did not answer")}}}

	var unread []DriftItem

	for _, d := range src.Drifts() {
		if d.Unread {
			unread = append(unread, d)
		}
	}

	require.Len(t, unread, 1)
	require.Equal(t, "folder/work/office/agents-a/agents/unread", unread[0].Cond)
}
