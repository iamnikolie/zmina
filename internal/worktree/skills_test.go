package worktree

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/iamnikolie/zmina/internal/testgit"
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
	testgit.Run(t, repo, "init", "-q", "-b", "main")
	require.NoError(t, os.MkdirAll(filepath.Join(repo, ".agents", "skills", "house"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(repo, ".agents", "skills", "house", "SKILL.md"), []byte("x"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(repo, ".agents", "skills", "review"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(repo, ".agents", "skills", "review", "SKILL.md"), []byte("x"), 0o600))
	testgit.Run(t, repo, "add", ".")
	testgit.Run(t, repo, "commit", "-q", "-m", "a")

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
	testgit.Run(t, repo, "init", "-q", "-b", "main")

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

// A dir outside git is told so by git's English words whatever the locale zmina runs in: a localized git (a Linux
// server's, say) would refuse the start of a kit role whose dir is outside git. A git that answers in German unless
// LC_ALL=C stands in for one here.
func TestLinkSkillsOutsideGitUnderALocalizedGit(t *testing.T) {
	real, err := exec.LookPath("git")
	require.NoError(t, err)

	bin := t.TempDir()
	shim := "#!/bin/sh\nout=$('" + real + "' \"$@\" 2>&1); rc=$?\n" +
		"if [ $rc -ne 0 ] && [ \"$LC_ALL\" != C ]; then\n" +
		"  printf '%s\\n' \"$out\" | sed 's/not a git repository/kein Git-Repository/' >&2; exit $rc\nfi\n" +
		"printf '%s\\n' \"$out\"; exit $rc\n"
	require.NoError(t, os.WriteFile(filepath.Join(bin, "git"), []byte(shim), 0o700))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("LC_ALL", "de_DE.UTF-8")

	plain := t.TempDir()
	owned := filepath.Join(t.TempDir(), "kits")

	l, err := LinkSkills(plain, owned, kitSkills(t, owned, "pat", "alpha"))
	require.NoError(t, err)
	assert.Equal(t, []string{"alpha"}, l.Added)
	assert.Empty(t, l.Exclude)
}

// names are the entries of dir, in order.
func names(t *testing.T, dir string) []string {
	t.Helper()

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)

	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}

	return out
}

// A dir whose .agents or .agents/skills is a link (to a global skills folder, say) is refused before anything is
// linked, removed or added to info/exclude: nothing is written through the link, and a link of zmina's look that waits
// there is left as it is. With no kit skills it is left alone, with no error.
func TestLinkSkillsRefusesALinkedFolder(t *testing.T) {
	for _, linked := range []string{".agents", AgentSkills} {
		t.Run(linked, func(t *testing.T) {
			repo := t.TempDir()
			testgit.Run(t, repo, "init", "-q", "-b", "main")

			exclude := filepath.Join(repo, ".git", "info", "exclude")
			require.NoError(t, os.MkdirAll(filepath.Dir(exclude), 0o755))
			require.NoError(t, os.WriteFile(exclude, []byte("# someone's\n"), 0o644))

			owned := filepath.Join(t.TempDir(), "kits")
			skills := kitSkills(t, owned, "pat", "alpha")

			external := t.TempDir()
			held := external // where .agents/skills lands through the link

			if linked == ".agents" {
				held = filepath.Join(external, "skills")
			} else {
				require.NoError(t, os.Mkdir(filepath.Join(repo, ".agents"), 0o755))
			}

			require.NoError(t, os.MkdirAll(held, 0o755))
			require.NoError(t, os.Symlink(filepath.Join(owned, "pat", "skills", "old"), filepath.Join(held, "old")))
			require.NoError(t, os.Symlink(external, filepath.Join(repo, linked)))

			before := names(t, held)

			_, err := LinkSkills(repo, owned, skills)
			require.ErrorContains(t, err, filepath.Join(repo, linked)+" is a link to "+external+", not a folder")
			require.Error(t, CheckSkillsFolder(repo))
			assert.Equal(t, before, names(t, held), "nothing linked or removed through the link")

			raw, err := os.ReadFile(exclude)
			require.NoError(t, err)
			assert.Equal(t, "# someone's\n", string(raw), "nothing added to info/exclude")

			l, err := LinkSkills(repo, owned, nil)
			require.NoError(t, err)
			assert.Equal(t, Linked{}, l)
			assert.Equal(t, before, names(t, held), "no kit skills: the link's folder is left alone")
		})
	}

	plain := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(plain, ".agents"), []byte("x"), 0o600))

	owned := filepath.Join(t.TempDir(), "kits")
	_, err := LinkSkills(plain, owned, kitSkills(t, owned, "pat", "alpha"))
	require.ErrorContains(t, err, filepath.Join(plain, ".agents")+" is not a folder")
}

// Starts at once in worktrees of one repo, by zmina processes of crews with state of their own: each one's lines reach
// the repo's common info/exclude, and the lines that were there stay. The test runs itself once per worktree as a
// helper process.
func TestExcludeSkillsAcrossProcesses(t *testing.T) {
	if dir := os.Getenv("ZMINA_TEST_EXCLUDE_DIR"); dir != "" {
		if _, err := ExcludeSkills(dir, strings.Split(os.Getenv("ZMINA_TEST_EXCLUDE_NAMES"), ",")); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}

		os.Exit(0)
	}

	repo := t.TempDir()
	testgit.Run(t, repo, "init", "-q", "-b", "main")
	testgit.Run(t, repo, "commit", "-q", "--allow-empty", "-m", "a")

	// Lines of others, many of them, so that each process reads and writes for a while.
	var pre strings.Builder
	for i := range 20000 {
		fmt.Fprintf(&pre, "# someone's line %d\n", i)
	}

	exclude := filepath.Join(repo, ".git", "info", "exclude")
	require.NoError(t, os.MkdirAll(filepath.Dir(exclude), 0o755))
	require.NoError(t, os.WriteFile(exclude, []byte(pre.String()), 0o644))

	const n = 12

	var (
		procs []*exec.Cmd
		want  []string
	)

	for i := range n {
		wt := filepath.Join(t.TempDir(), fmt.Sprintf("repo-T-%d", i))
		_, err := Add(repo, wt, fmt.Sprintf("zmina/t-%d", i), "")
		require.NoError(t, err)

		a, b := fmt.Sprintf("s%da", i), fmt.Sprintf("s%db", i)
		want = append(want, "/.agents/skills/"+a, "/.agents/skills/"+b)

		p := exec.Command(os.Args[0], "-test.run=^TestExcludeSkillsAcrossProcesses$")
		p.Env = append(os.Environ(), "ZMINA_TEST_EXCLUDE_DIR="+wt, "ZMINA_TEST_EXCLUDE_NAMES="+a+","+b)
		procs = append(procs, p)
	}

	outs := make([]strings.Builder, n)
	for i, p := range procs {
		p.Stdout, p.Stderr = &outs[i], &outs[i]
		require.NoError(t, p.Start())
	}

	for i, p := range procs {
		require.NoError(t, p.Wait(), outs[i].String())
	}

	raw, err := os.ReadFile(exclude)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(string(raw), pre.String()), "the lines of others stay")

	lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	for _, w := range want {
		assert.Equal(t, 1, strings.Count("\n"+string(raw), "\n"+w+"\n"), "%s, once", w)
	}

	assert.Equal(t, 1, strings.Count(string(raw), excludeBegin))
	assert.Len(t, lines, 20000+2+len(want))
	assert.True(t, slices.Contains(lines, excludeEnd))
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

	// A line over any scanner's buffer, and the lines after it, stay.
	long := strings.Repeat("x", 2<<20)
	text, changed = withBlock(long+"\n*.tmp\n", []string{"/a"})
	assert.True(t, changed)
	assert.Equal(t, long+"\n*.tmp\n"+excludeBegin+"\n/a\n"+excludeEnd+"\n", text)

	// CRLF lines stay CRLF; zmina's block is found in them and its lines get CRLF too.
	text, changed = withBlock("*.log\r\n", []string{"/a"})
	assert.True(t, changed)
	assert.Equal(t, "*.log\r\n"+excludeBegin+"\r\n/a\r\n"+excludeEnd+"\r\n", text)

	_, changed = withBlock(text, []string{"/a"})
	assert.False(t, changed)

	text, _ = withBlock(text, []string{"/b"})
	assert.Equal(t, "*.log\r\n"+excludeBegin+"\r\n/a\r\n/b\r\n"+excludeEnd+"\r\n", text)
}

// An info/exclude that is a link stays one, the file it points to written, and the mode it had stays.
func TestExcludeSkillsKeepsALinkAndTheMode(t *testing.T) {
	// git gives the common dir with links resolved (macOS's /var is /private/var): the repo is named so too.
	repo, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	testgit.Run(t, repo, "init", "-q", "-b", "main")

	shared := filepath.Join(t.TempDir(), "exclude")
	require.NoError(t, os.WriteFile(shared, []byte("*.log\n"), 0o600))
	require.NoError(t, os.Chmod(shared, 0o600))

	exclude := filepath.Join(repo, ".git", "info", "exclude")
	require.NoError(t, os.MkdirAll(filepath.Dir(exclude), 0o755))
	require.NoError(t, os.RemoveAll(exclude))
	require.NoError(t, os.Symlink(shared, exclude))

	file, err := ExcludeSkills(repo, []string{"alpha"})
	require.NoError(t, err)
	assert.Equal(t, exclude, file)

	link, err := os.Readlink(exclude)
	require.NoError(t, err, "still a link")
	assert.Equal(t, shared, link)

	raw, err := os.ReadFile(shared)
	require.NoError(t, err)
	assert.Equal(t, "*.log\n"+excludeBegin+"\n/.agents/skills/alpha\n"+excludeEnd+"\n", string(raw))

	st, err := os.Stat(shared)
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o600), st.Mode().Perm())
}
