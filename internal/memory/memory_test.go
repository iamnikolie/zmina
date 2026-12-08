package memory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fixture writes a memory directory: an index that links each file, and the files.
func fixture(t *testing.T, files map[string]string) string {
	t.Helper()

	dir := t.TempDir()
	index := "# Memory\n"

	for name, text := range files {
		index += "- [" + strings.TrimSuffix(name, ".md") + "](" + name + ") — a hook\n"
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600))
	}

	require.NoError(t, os.WriteFile(filepath.Join(dir, Index), []byte(index), 0o600))

	return dir
}

func read(t *testing.T, dir string) Snapshot {
	t.Helper()

	s, err := Read(dir)
	require.NoError(t, err)

	return s
}

func TestCheckRefusesAnUnsoundPlan(t *testing.T) {
	s := read(t, fixture(t, map[string]string{"a.md": "alpha", "b.md": "beta"}))
	good := Plan{Index: "- [A](a.md) — x\n", Drop: []Drop{{File: "b.md", Why: "duplicate of a"}}}
	require.NoError(t, Check(s, good))

	for why, p := range map[string]Plan{
		"no such file":       {Index: "- [A](a.md)\n- [B](b.md)\n", Drop: []Drop{{File: "c.md", Why: "x"}}},
		"not a file name":    {Index: "- [A](a.md)\n- [B](b.md)\n", Write: []Write{{File: "../x.md", Text: "x"}}},
		"ends in .md":        {Index: "- [A](a.md)\n- [B](b.md)\n", Write: []Write{{File: "x.txt", Text: "x"}}},
		"written from":       {Index: "- [A](a.md)\n- [B](b.md)\n", Write: []Write{{File: Index, Text: "x"}}},
		"both written":       {Index: "- [A](a.md)\n", Write: []Write{{File: "b.md", Text: "x"}}, Drop: []Drop{{File: "b.md", Why: "x"}}},
		"without a reason":   {Index: "- [A](a.md)\n", Drop: []Drop{{File: "b.md"}}},
		"would not be there": {Index: "- [A](a.md)\n- [B](b.md)\n", Drop: []Drop{{File: "b.md", Why: "x"}}},
		"does not link it":   {Index: "- [A](a.md)\n"},
		"the index is empty": {Index: " \n"},
		"written empty":      {Index: "- [A](a.md)\n- [B](b.md)\n", Write: []Write{{File: "a.md", Text: " "}}},
	} {
		assert.ErrorContains(t, Check(s, p), why, why)
	}

	many := map[string]string{}
	for i := range 10 {
		many[string(rune('a'+i))+".md"] = "x"
	}

	m := read(t, fixture(t, many))
	p := Plan{Index: "- [A](a.md)\n"}

	for _, n := range m.Names()[1:] {
		p.Drop = append(p.Drop, Drop{File: n, Why: "stale"})
	}

	assert.ErrorContains(t, Check(m, p), "less than a fifth")
}

// Apply archives the directory, merges, drops and rewrites the index; a file changed meanwhile is left as it is and a
// new one is kept with its index line. Revert puts everything back.
func TestApplyAndRevert(t *testing.T) {
	dir := fixture(t, map[string]string{"a.md": "alpha", "b.md": "beta", "c.md": "gamma", "d.md": "delta"})
	before := read(t, dir)

	// While the model works, a role changes d.md and writes e.md with its index line.
	later := time.Now().Add(time.Minute)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "d.md"), []byte("delta, newer"), 0o600))
	require.NoError(t, os.Chtimes(filepath.Join(dir, "d.md"), later, later))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "e.md"), []byte("epsilon"), 0o600))
	idx, err := os.ReadFile(filepath.Join(dir, Index))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, Index), append(idx, []byte("- [E](e.md) — new\n")...), 0o600))

	plan := Plan{Index: "# Memory\n- [AB](a.md) — merged\n- [C](c.md) — kept\n",
		Write: []Write{{File: "a.md", Text: "alpha and beta"}},
		Drop:  []Drop{{File: "b.md", Why: "merged into a"}, {File: "d.md", Why: "stale"}}}
	require.NoError(t, Check(before, plan))

	archive := filepath.Join(t.TempDir(), "run")
	res, err := Apply(before, plan, archive)
	require.NoError(t, err)

	assert.Equal(t, []string{"a.md"}, res.Written)
	assert.Equal(t, []string{"b.md"}, res.Dropped)
	assert.Equal(t, []string{"d.md"}, res.Kept, "changed while the model worked")
	assert.Equal(t, []string{"e.md"}, res.Added)
	assert.Equal(t, 5, res.FilesBefore)
	assert.Equal(t, 4, res.FilesAfter)

	now := read(t, dir)
	assert.Equal(t, "alpha and beta", now.Files["a.md"].Text)
	assert.NotContains(t, now.Files, "b.md")
	assert.Equal(t, "delta, newer", now.Files["d.md"].Text)
	assert.ElementsMatch(t, []string{"a.md", "c.md", "d.md", "e.md"}, Linked(now.Index))

	archived := read(t, filepath.Join(archive, Before))
	assert.Equal(t, "beta", archived.Files["b.md"].Text, "the archive holds the directory as it was")

	require.NoError(t, Revert(dir, archive))
	back := read(t, dir)
	assert.Equal(t, archived.Index, back.Index)
	assert.Equal(t, "alpha", back.Files["a.md"].Text)
	assert.Equal(t, "beta", back.Files["b.md"].Text)
	assert.Len(t, back.Files, len(archived.Files))
	assert.FileExists(t, filepath.Join(archive, "reverted", "a.md"), "what was there is kept too")
}

func TestPromptAndTokens(t *testing.T) {
	s := read(t, fixture(t, map[string]string{"a.md": "alpha"}))
	p := Prompt(s, 3000, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), false)
	assert.Contains(t, p, "Read MEMORY.md and every memory file")
	assert.NotContains(t, p, "<file name=")

	in := Prompt(s, 3000, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), true)
	assert.Contains(t, in, "are below, whole")
	assert.Contains(t, in, "<file name=\"a.md\">\nalpha\n</file>")
	assert.Contains(t, in, "<file name=\"MEMORY.md\">")

	assert.True(t, Inline("auto", s))
	assert.True(t, Inline("inline", s))
	assert.False(t, Inline("read", s))

	big := Snapshot{Index: strings.Repeat("x", InlineMax+1)}
	assert.False(t, Inline("auto", big), "past InlineMax auto reads")

	assert.Contains(t, p, "Today is 2026-11-01")
	assert.Contains(t, p, "links 1 memory files")
	assert.Contains(t, p, "under 3000 tokens")
	assert.Contains(t, p, "under 7800 characters")
	assert.Equal(t, 10, Tokens(strings.Repeat("x", 26)))
}
