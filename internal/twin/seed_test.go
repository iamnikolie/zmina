package twin

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/crew"
)

// projectMemory writes a project memory folder of files (path in the folder: content) and returns it.
func projectMemory(t *testing.T, files map[string]string) string {
	t.Helper()

	dir := filepath.Join(t.TempDir(), "ns", "projects", "-w-acme", "memory")
	for p, c := range files {
		path := filepath.Join(dir, filepath.FromSlash(p))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte(c), 0o600))
	}

	return dir
}

// folder is what the role's memory folder holds: path in it: content.
func folder(t *testing.T, l crew.Layout) map[string]string {
	t.Helper()

	out := map[string]string{}
	root := l.TwinMemory("analyst")

	require.NoError(t, filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if os.IsNotExist(err) && p == root {
			return nil
		}

		if err != nil || d.IsDir() {
			return err
		}

		rel, _ := filepath.Rel(root, p)
		out[filepath.ToSlash(rel)] = read(t, p)

		return nil
	}))

	return out
}

// conflicts are the contents of the conflict copies in a folder, sorted.
func conflicts(files map[string]string) []string {
	var out []string

	for p, c := range files {
		if strings.Contains(p, ".conflict-") {
			out = append(out, c)
		}
	}

	sort.Strings(out)

	return out
}

// A twin's first start copies the project memory into its empty folder, sends it to its twins as its own memory files, and records
// the seed; a second start does nothing. A link, a dotted file and a file over the cap are not copied.
func TestSeedCopiesTheProjectMemoryOnce(t *testing.T) {
	l := crew.Layout{Dir: t.TempDir()}
	src := projectMemory(t, map[string]string{"MEMORY.md": "- [a](notes/a.md)", "notes/a.md": "alex prefers short replies",
		".hidden.md": "no", "big.md": strings.Repeat("x", MemoryFileMax+1)})
	require.NoError(t, os.Symlink("/etc/hosts", filepath.Join(src, "link.md")))

	rec, changed, err := Seed(l, "analyst", "alpha", src, t0)
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, Seeded{State: SeedDone, From: src, At: t0, Files: 2}, rec)
	assert.Equal(t, map[string]string{"MEMORY.md": "- [a](notes/a.md)", "notes/a.md": "alex prefers short replies"}, folder(t, l))

	all, err := readStream(l.TwinLog("analyst"))
	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.True(t, SeedEntry(all[0]), all[0].ID)
	assert.Equal(t, KindIdle, all[0].Kind)
	assert.Equal(t, []MemoryFile{{Path: "MEMORY.md", Content: "- [a](notes/a.md)"}, {Path: "notes/a.md", Content: "alex prefers short replies"}},
		all[0].Memory, "never shared before: no base")
	assert.Equal(t, sum([]byte("alex prefers short replies")), readSums(l, "analyst").Files["notes/a.md"],
		"what was sent is what the next write is based on")

	// A project memory folder that is a link is read through it.
	l2 := crew.Layout{Dir: t.TempDir()}
	link := filepath.Join(t.TempDir(), "memory")
	require.NoError(t, os.Symlink(src, link))
	rec2, _, err := Seed(l2, "analyst", "alpha", link, t0)
	require.NoError(t, err)
	assert.Equal(t, 2, rec2.Files)

	got, ok := ReadSeeded(l, "analyst")
	require.True(t, ok)
	assert.Equal(t, rec, got)

	// The project memory changes after; the folder is the role's memory now, and a later start copies nothing.
	require.NoError(t, os.WriteFile(filepath.Join(src, "late.md"), []byte("late"), 0o600))

	_, changed, err = Seed(l, "analyst", "alpha", src, t0.Add(time.Hour))
	require.NoError(t, err)
	assert.False(t, changed)
	assert.NotContains(t, folder(t, l), "late.md")

	all, err = readStream(l.TwinLog("analyst"))
	require.NoError(t, err)
	assert.Len(t, all, 1)
}

// A file already in the folder is never written over: what the seed brings that differs goes beside it.
func TestSeedNeverOverwrites(t *testing.T) {
	l := crew.Layout{Dir: t.TempDir()}
	dir := l.TwinMemory("analyst")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "MEMORY.md"), []byte("already here"), 0o600))

	src := projectMemory(t, map[string]string{"MEMORY.md": "from before"})

	rec, _, err := Seed(l, "analyst", "alpha", src, t0)
	require.NoError(t, err)
	assert.Equal(t, 1, rec.Conflicts)
	assert.Equal(t, map[string]string{"MEMORY.md": "already here", "MEMORY.conflict-alpha-20261201-140000.md": "from before"}, folder(t, l))
}

// A seed that died after its files were copied, before it was recorded done, is taken up by the next start: nothing is written
// twice, its conflict copy included, and the stream holds each entry once.
func TestSeedTakenUpAgainIsHarmless(t *testing.T) {
	l := crew.Layout{Dir: t.TempDir()}
	dir := l.TwinMemory("analyst")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "MEMORY.md"), []byte("a twin's"), 0o600))

	files := map[string]string{"MEMORY.md": "mine", "notes/a.md": "a"}
	for i := range 9 {
		files["notes/n"+string(rune('0'+i))+".md"] = "note"
	}

	src := projectMemory(t, files)

	first, _, err := Seed(l, "analyst", "alpha", src, t0)
	require.NoError(t, err)
	assert.Equal(t, 11, first.Files)
	before := folder(t, l)
	entries, err := readStream(l.TwinLog("analyst"))
	require.NoError(t, err)
	assert.Len(t, entries, 2, "at most MemoryFilesMax files an entry")

	// As if it died before its record said done.
	require.NoError(t, writeSeeded(l, "analyst", Seeded{State: SeedPending, From: src, At: t0}))

	rec, changed, err := Seed(l, "analyst", "alpha", src, t0.Add(time.Minute))
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, SeedDone, rec.State)
	assert.Equal(t, 1, rec.Conflicts)
	assert.Equal(t, before, folder(t, l), "no file written twice")

	again, err := readStream(l.TwinLog("analyst"))
	require.NoError(t, err)
	assert.Len(t, again, 2, "each entry once")
}

// A pending seed whose copy has turns meanwhile is still finished; a copy that ran as a twin before seeding was there is never
// seeded: its folder is its memory already.
func TestSeedOfACopyThatRanBefore(t *testing.T) {
	l := crew.Layout{Dir: t.TempDir()}
	_, _, err := Append(l, "analyst", turn("alpha", 1))
	require.NoError(t, err)

	src := projectMemory(t, map[string]string{"MEMORY.md": "from before"})

	rec, changed, err := Seed(l, "analyst", "alpha", src, t0)
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, SeedSkipped, rec.State)
	assert.Empty(t, folder(t, l))

	// A seed begun before the copy's turns goes on.
	l2 := crew.Layout{Dir: t.TempDir()}
	require.NoError(t, writeSeeded(l2, "analyst", Seeded{State: SeedPending, From: src, At: t0}))
	_, _, err = Append(l2, "analyst", turn("alpha", 1))
	require.NoError(t, err)

	rec, _, err = Seed(l2, "analyst", "alpha", src, t0)
	require.NoError(t, err)
	assert.Equal(t, SeedDone, rec.State)
	assert.Equal(t, map[string]string{"MEMORY.md": "from before"}, folder(t, l2))
}

// exchange sends each node's own stream to the other, as the push does.
func exchange(t *testing.T, la, lb crew.Layout) {
	t.Helper()

	for _, p := range []struct {
		from, to crew.Layout
		node     string
	}{{la, lb, "alpha"}, {lb, la, "beta"}} {
		batch, _, err := Unsent(p.from, "analyst", "other", EntryMax*4)
		require.NoError(t, err)

		_, _, err = Take(p.to, "analyst", p.node, batch, t0)
		require.NoError(t, err)
	}
}

// Two nodes that seed at once, with different notes, each end with the union: their own version of a file both had, the other's
// beside it, and every file only one had; never one swapped for the other.
func TestSeedsOnTwoNodesAtOnceEndAsTheUnion(t *testing.T) {
	la, lb := crew.Layout{Dir: t.TempDir()}, crew.Layout{Dir: t.TempDir()}

	_, _, err := Seed(la, "analyst", "alpha", projectMemory(t, map[string]string{"MEMORY.md": "alpha's index", "a.md": "a",
		"same.md": "s"}), t0)
	require.NoError(t, err)
	_, _, err = Seed(lb, "analyst", "beta", projectMemory(t, map[string]string{"MEMORY.md": "beta's index", "b.md": "b",
		"same.md": "s"}), t0)
	require.NoError(t, err)

	exchange(t, la, lb)

	assert.Equal(t, map[string]string{"MEMORY.md": "alpha's index", "MEMORY.conflict-beta-20261201-140000.md": "beta's index",
		"a.md": "a", "b.md": "b", "same.md": "s"}, folder(t, la))
	assert.Equal(t, map[string]string{"MEMORY.md": "beta's index", "MEMORY.conflict-alpha-20261201-140000.md": "alpha's index",
		"a.md": "a", "b.md": "b", "same.md": "s"}, folder(t, lb))
}

// A node whose twin's seed came before its own first start keeps what came and writes its own beside it; the twin takes that copy
// too: the union on both. A seeded file the twin had nothing of is agreed: the next write of it goes over it, no conflict.
func TestSeedAfterATwinsSeedEndsAsTheUnion(t *testing.T) {
	la, lb := crew.Layout{Dir: t.TempDir()}, crew.Layout{Dir: t.TempDir()}

	_, _, err := Seed(lb, "analyst", "beta", projectMemory(t, map[string]string{"MEMORY.md": "beta's index", "b.md": "b"}), t0)
	require.NoError(t, err)
	exchange(t, la, lb)

	rec, _, err := Seed(la, "analyst", "alpha", projectMemory(t, map[string]string{"MEMORY.md": "alpha's index", "b.md": "b",
		"a.md": "a"}), t0)
	require.NoError(t, err)
	assert.Equal(t, Seeded{State: SeedDone, From: rec.From, At: t0, Files: 3, Conflicts: 1}, rec)
	exchange(t, la, lb)

	union := map[string]string{"MEMORY.md": "beta's index", "MEMORY.conflict-alpha-20261201-140000.md": "alpha's index",
		"a.md": "a", "b.md": "b"}
	assert.Equal(t, union, folder(t, la))
	assert.Equal(t, union, folder(t, lb))

	// alpha writes a.md again: beta holds the seeded version, which the write is based on, and takes it over it.
	dir := la.TwinMemory("analyst")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.md"), []byte("a2"), 0o600))

	e := turn("alpha", 9)
	e.Memory = MemoryWrites(dir, []string{filepath.Join(dir, "a.md")})
	_, _, err = Append(la, "analyst", e)
	require.NoError(t, err)
	exchange(t, la, lb)

	assert.Equal(t, "a2", folder(t, lb)["a.md"])
	assert.Equal(t, []string{"alpha's index"}, conflicts(folder(t, lb)), "no conflict copy of a.md")
}

// The seed's entry is told to the twin as the memory it had before, not as a turn.
func TestFeedTellsASeed(t *testing.T) {
	la, lb := crew.Layout{Dir: t.TempDir()}, crew.Layout{Dir: t.TempDir()}

	_, _, err := Seed(la, "analyst", "alpha", projectMemory(t, map[string]string{"MEMORY.md": "alpha's index"}), t0)
	require.NoError(t, err)
	exchange(t, la, lb)

	out := must(Feed(lb, "analyst", "s9", t0.Add(time.Minute), time.UTC))
	assert.Contains(t, out, "- 14:00 its memory from before it was a twin, now shared\n  memory: MEMORY.md (in your memory folder now)")
	assert.NotContains(t, out, "a short turn")
}

// The project memory of a role's dir is the one Claude Code keeps for its git repository, the main checkout's for a worktree, else
// for the dir; by real path.
func TestMemorySource(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)

	ns := filepath.Join(root, "ns")
	repo := filepath.Join(root, "acme")
	wt := filepath.Join(root, "wt", "acme-T-1")

	require.NoError(t, os.MkdirAll(filepath.Join(repo, ".git", "worktrees", "acme-T-1"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(repo, "office"), 0o700))
	require.NoError(t, os.MkdirAll(wt, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+filepath.Join(repo, ".git", "worktrees", "acme-T-1")+"\n"),
		0o600))

	slug := func(d string) string {
		return strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
				return r
			}

			return '-'
		}, d)
	}
	want := filepath.Join(ns, "projects", slug(repo), "memory")

	assert.Equal(t, want, MemorySource(ns, repo))
	assert.Equal(t, want, MemorySource(ns, filepath.Join(repo, "office")), "a subfolder of the repository")
	assert.Equal(t, want, MemorySource(ns, wt), "a worktree is its main checkout's")

	plain := filepath.Join(root, "plain")
	require.NoError(t, os.MkdirAll(plain, 0o700))
	assert.Equal(t, filepath.Join(ns, "projects", slug(plain), "memory"), MemorySource(ns, plain))

	// A link to the dir is named by its real path.
	link := filepath.Join(root, "link")
	require.NoError(t, os.Symlink(plain, link))
	assert.Equal(t, filepath.Join(ns, "projects", slug(plain), "memory"), MemorySource(ns, link))

	// A memory folder kept under the dir's own name (a repository whose memory began before) is found where it is.
	sub := filepath.Join(repo, "office")
	own := filepath.Join(ns, "projects", slug(sub), "memory")
	require.NoError(t, os.MkdirAll(own, 0o700))
	assert.Equal(t, own, MemorySource(ns, sub))
}
