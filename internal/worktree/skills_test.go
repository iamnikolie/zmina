package worktree

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// status is git status --porcelain of dir, untracked files listed one by one.
func status(t *testing.T, dir string) string {
	t.Helper()

	out, err := exec.Command("git", "-C", dir, "status", "--porcelain", "--untracked-files=all").CombinedOutput()
	require.NoError(t, err, string(out))

	return string(out)
}

// kitSkills makes owned/<role>/skills/<name> for names, each a folder with a SKILL.md, and gives the targets a start
// links to.
func kitSkills(t *testing.T, owned, role string, names ...string) map[string]string {
	t.Helper()

	out := map[string]string{}

	for _, n := range names {
		p := filepath.Join(owned, role, "skills", n)
		require.NoError(t, os.MkdirAll(p, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(p, "SKILL.md"), []byte("---\nname: "+n+"\n---\n"), 0o600))
		out[n] = p
	}

	return out
}

// A Codex kit role's skills are linked into the dir it starts in, a task's worktree here: each path goes into zmina's
// block of the repo's common info/exclude first, so git status of the worktree and of the main checkout stays clean. A
// second start adds nothing; a skill dropped from the kit loses its link; the repo's own .agents/skills entries, one
// with a kit skill's name among them, are never touched, and the lines outside zmina's block stay as they were.
func TestLinkSkillsInAWorktree(t *testing.T) {
	repo := t.TempDir()
	run(t, repo, "init", "-q", "-b", "main")
	require.NoError(t, os.MkdirAll(filepath.Join(repo, ".agents", "skills", "house"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(repo, ".agents", "skills", "house", "SKILL.md"), []byte("x"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(repo, ".agents", "skills", "review"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(repo, ".agents", "skills", "review", "SKILL.md"), []byte("x"), 0o600))
	run(t, repo, "add", ".")
	run(t, repo, "commit", "-q", "-m", "a")

	exclude := filepath.Join(repo, ".git", "info", "exclude")
	require.NoError(t, os.MkdirAll(filepath.Dir(exclude), 0o755))
	require.NoError(t, os.WriteFile(exclude, []byte("# someone's\n*.log\n"), 0o644))

	wt := filepath.Join(t.TempDir(), "repo-T-1")
	_, err := Add(repo, wt, "zmina/t-1", "")
	require.NoError(t, err)

	owned := filepath.Join(t.TempDir(), "kits")
	skills := kitSkills(t, owned, "pat", "alpha", "beta")

	l, err := LinkSkills(wt, owned, skills)
	require.NoError(t, err)
	assert.Equal(t, []string{"alpha", "beta"}, l.Added)
	assert.Empty(t, l.Removed)
	assert.Empty(t, l.Kept)

	real, err := filepath.EvalSymlinks(exclude)
	require.NoError(t, err)
	got, err := filepath.EvalSymlinks(l.Exclude)
	require.NoError(t, err)
	assert.Equal(t, real, got, "the repo's common info/exclude, shared by its worktrees")

	for n, target := range skills {
		link, err := os.Readlink(filepath.Join(wt, ".agents", "skills", n))
		require.NoError(t, err)
		assert.Equal(t, target, link)
	}

	raw, err := os.ReadFile(exclude)
	require.NoError(t, err)
	assert.Equal(t, "# someone's\n*.log\n"+excludeBegin+"\n/.agents/skills/alpha\n/.agents/skills/beta\n"+excludeEnd+"\n",
		string(raw))
	assert.Empty(t, status(t, wt), "the worktree stays clean")
	assert.Empty(t, status(t, repo), "the main checkout stays clean")

	st, err := os.Stat(exclude)
	require.NoError(t, err)

	l, err = LinkSkills(wt, owned, skills)
	require.NoError(t, err)
	assert.Empty(t, l.Added, "a second start finds every link in place")

	again, err := os.Stat(exclude)
	require.NoError(t, err)
	assert.Equal(t, st.ModTime(), again.ModTime(), "nothing to add: the file is not written")

	// beta dropped, review added: the repo's own review wins and is left as it is, alpha stays.
	skills = kitSkills(t, owned, "pat", "alpha", "review")

	l, err = LinkSkills(wt, owned, skills)
	require.NoError(t, err)
	assert.Empty(t, l.Added)
	assert.Equal(t, []string{"beta"}, l.Removed)
	assert.Equal(t, []string{"review"}, l.Kept)
	assert.NoFileExists(t, filepath.Join(wt, ".agents", "skills", "beta"))

	st, err = os.Lstat(filepath.Join(wt, ".agents", "skills", "review"))
	require.NoError(t, err)
	assert.True(t, st.IsDir(), "the repo's own skill is never touched")
	assert.FileExists(t, filepath.Join(wt, ".agents", "skills", "house", "SKILL.md"))

	raw, err = os.ReadFile(exclude)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "/.agents/skills/review", "no line for a skill zmina did not link")
	assert.Contains(t, string(raw), "/.agents/skills/beta\n", "a line is never removed: another worktree may need it")
	assert.Empty(t, status(t, wt))
	assert.Empty(t, status(t, repo))

	// Another role, another kit, in the same dir: zmina's links of the first are replaced or taken away.
	l, err = LinkSkills(wt, owned, kitSkills(t, owned, "lee", "alpha", "gamma"))
	require.NoError(t, err)
	assert.Equal(t, []string{"alpha", "gamma"}, l.Added)
	link, err := os.Readlink(filepath.Join(wt, ".agents", "skills", "alpha"))
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(owned, "lee", "skills", "alpha"), link)
	assert.Empty(t, status(t, wt))

	// A kit with no skills left: zmina's links go, the dir's own entries stay, the exclude file is not written.
	st, err = os.Stat(exclude)
	require.NoError(t, err)

	l, err = LinkSkills(wt, owned, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"alpha", "gamma"}, l.Removed)

	entries, err := os.ReadDir(filepath.Join(wt, ".agents", "skills"))
	require.NoError(t, err)
	assert.Len(t, entries, 2, "house and review, the repo's own")

	again, err = os.Stat(exclude)
	require.NoError(t, err)
	assert.Equal(t, st.ModTime(), again.ModTime())
}

// A dir below a checkout's top gets lines with its own path, a path's wildcards escaped; a dir outside git gets its
// links all the same, with no exclude file; a dir with no kit skills and no links gets nothing at all.
func TestLinkSkillsBelowTheTopAndOutsideGit(t *testing.T) {
	repo := t.TempDir()
	run(t, repo, "init", "-q", "-b", "main")

	sub := filepath.Join(repo, "svc", "a[1]")
	require.NoError(t, os.MkdirAll(sub, 0o700))

	owned := filepath.Join(t.TempDir(), "kits")
	skills := kitSkills(t, owned, "pat", "alpha")

	l, err := LinkSkills(sub, owned, skills)
	require.NoError(t, err)
	assert.Equal(t, []string{"alpha"}, l.Added)

	raw, err := os.ReadFile(filepath.Join(repo, ".git", "info", "exclude"))
	require.NoError(t, err)
	assert.Contains(t, string(raw), "\n/svc/a\\[1]/.agents/skills/alpha\n")
	assert.Empty(t, status(t, repo))

	plain := t.TempDir()

	l, err = LinkSkills(plain, owned, skills)
	require.NoError(t, err)
	assert.Equal(t, []string{"alpha"}, l.Added)
	assert.Empty(t, l.Exclude)

	empty := t.TempDir()

	l, err = LinkSkills(empty, owned, nil)
	require.NoError(t, err)
	assert.Equal(t, Linked{}, l)
	assert.NoDirExists(t, filepath.Join(empty, ".agents"))
}

// zmina's block keeps the lines it has, adds the ones it lacks before its end, and is appended to a file without one;
// a file that does not end in a newline keeps its last line whole.
func TestWithBlock(t *testing.T) {
	text, changed := withBlock("", []string{"/a"})
	assert.True(t, changed)
	assert.Equal(t, excludeBegin+"\n/a\n"+excludeEnd+"\n", text)

	_, changed = withBlock(text, []string{"/a"})
	assert.False(t, changed)

	text, changed = withBlock("x\n"+excludeBegin+"\n/a\n"+excludeEnd+"\ny", []string{"/b", "/a", "/b"})
	assert.True(t, changed)
	assert.Equal(t, "x\n"+excludeBegin+"\n/a\n/b\n"+excludeEnd+"\ny\n", text)
	assert.Equal(t, 1, strings.Count(text, excludeBegin))

	text, _ = withBlock("*.log", []string{"/a"})
	assert.Equal(t, "*.log\n"+excludeBegin+"\n/a\n"+excludeEnd+"\n", text)
}
