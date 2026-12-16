package learning_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/learning"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/registry"
)

// memoryCrew writes a crew whose dir has an auto memory of n files, and returns the crew file and the memory dir.
func memoryCrew(t *testing.T, extra string, n int) (string, string) {
	t.Helper()

	home := t.TempDir()
	path := filepath.Join(home, "crew.yaml")
	require.NoError(t, os.WriteFile(path, []byte("namespace: "+filepath.Join(home, "ns")+"\ndir: "+
		filepath.Join(home, "work")+"\n"+extra+"roles:\n  dispatcher:\n"), 0o600))

	c, err := crew.Load(path)
	require.NoError(t, err)

	mem := filepath.Join((&registry.Registry{Namespace: c.Namespace}).ProjectDir(filepath.Clean(c.Dir)), "memory")
	require.NoError(t, os.MkdirAll(mem, 0o700))

	var index strings.Builder

	index.WriteString("# Memory\n")

	for i := range n {
		name := "note-" + string(rune('a'+i)) + ".md"
		index.WriteString("- [" + name + "](" + name + ") — " + strings.Repeat("a long hook ", 80) + "\n")
		require.NoError(t, os.WriteFile(filepath.Join(mem, name), []byte("memory "+name), 0o600))
	}

	require.NoError(t, os.WriteFile(filepath.Join(mem, "MEMORY.md"), []byte(index.String()), 0o600))

	return path, mem
}

// fakeMemorySeat answers every call with a plan that merges note-b into note-a and keeps the rest.
func fakeMemorySeat(t *testing.T, calls *int, inlined *bool) {
	t.Helper()

	*learning.MemorySeat = func(_, model string) lesson.Seat {
		return func(_ context.Context, dir, prompt, schema string, budget float64) ([]byte, error) {
			*calls++
			assert.Equal(t, "opus", model)
			assert.FileExists(t, filepath.Join(dir, "MEMORY.md"), "the seat works in the memory directory")
			assert.Contains(t, prompt, "Bring the index under")
			*inlined = strings.Contains(prompt, "<file name=")
			assert.InDelta(t, 8.0, budget, 0.001)

			entries, _ := os.ReadDir(dir)
			index := "# Memory\\n"

			for _, e := range entries {
				if n := e.Name(); n != "MEMORY.md" && n != "note-b.md" {
					index += "- [" + n + "](" + n + ") — short\\n"
				}
			}

			return []byte(`{"total_cost_usd":0.5,"structured_output":{"index":"` + index + `",` +
				`"write":[{"file":"note-a.md","text":"memory note-a and note-b"}],"drop":[{"file":"note-b.md","why":"merged into note-a"}],` +
				`"summary":"merged note-b into note-a"}}`), nil
		}
	}

	t.Cleanup(func() { *learning.MemorySeat = nil })
}

func TestMemoryTidyAppliesRecordsAndReverts(t *testing.T) {
	path, mem := memoryCrew(t, "", 12)
	calls := 0
	inlined := false
	fakeMemorySeat(t, &calls, &inlined)

	out, _, err := zm(t, path, "memory", "tidy", "--dry-run", "--mode", "read")
	require.NoError(t, err)
	assert.Contains(t, out, "(dry run, read, ")
	assert.False(t, inlined, "read mode: the files are not in the prompt")

	out, _, err = zm(t, path, "memory", "tidy", "--dry-run")
	require.NoError(t, err)
	assert.Contains(t, out, "(dry run, inline, ", "auto puts a small memory in the prompt")
	assert.True(t, inlined)

	_, _, err = zm(t, path, "memory", "tidy", "--mode", "fast")
	require.ErrorContains(t, err, "auto, inline or read")
	assert.Contains(t, out, "drop note-b.md: merged into note-a")
	assert.FileExists(t, filepath.Join(mem, "note-b.md"), "a dry run changes nothing")

	out, _, err = zm(t, path, "memory", "tidy")
	require.NoError(t, err)
	assert.Contains(t, out, "memory tidied: 12 → 11 files")
	assert.NoFileExists(t, filepath.Join(mem, "note-b.md"))

	raw, err := os.ReadFile(filepath.Join(mem, "note-a.md"))
	require.NoError(t, err)
	assert.Equal(t, "memory note-a and note-b", string(raw))

	c, err := crew.Load(path)
	require.NoError(t, err)

	runs := learning.MemoryRuns(c)
	require.Len(t, runs, 1)
	assert.InDelta(t, 0.5, runs[0].Cost, 0.001)

	ask, err := cli.AskStore(c).Get(runs[0].Ask)
	require.NoError(t, err)
	assert.Equal(t, asks.Look, ask.Class)
	assert.Contains(t, ask.Text, "zmina memory revert "+runs[0].ID)

	out, _, err = zm(t, path, "memory", "show", runs[0].ID)
	require.NoError(t, err)
	assert.Contains(t, out, "dropped note-b.md: merged into note-a")

	out, _, err = zm(t, path, "memory", "revert", runs[0].ID)
	require.NoError(t, err)
	assert.Contains(t, out, "back as it was")
	assert.FileExists(t, filepath.Join(mem, "note-b.md"))

	out, _, err = zm(t, path, "memory", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "reverted")
	assert.Equal(t, 3, calls)
}

// The ticker tidies a memory only when its index is past memory.max and its last pass is memory.every ago; off is off.
func TestMemoryDue(t *testing.T) {
	path, mem := memoryCrew(t, "", 12)
	c, err := crew.Load(path)
	require.NoError(t, err)

	now := time.Now()
	st := learning.MemoryState{Dirs: map[string]time.Time{}}
	assert.Equal(t, []string{mem}, learning.MemoryDue(c, st, now))

	st.Dirs[mem] = now.Add(-24 * time.Hour)
	assert.Empty(t, learning.MemoryDue(c, st, now), "tidied a day ago")

	st.Dirs[mem] = now.Add(-8 * 24 * time.Hour)
	assert.Equal(t, []string{mem}, learning.MemoryDue(c, st, now))

	delete(st.Dirs, mem)
	st.Failed = map[string]time.Time{mem: now.Add(-time.Hour)}
	assert.Empty(t, learning.MemoryDue(c, st, now), "failed an hour ago")

	st.Failed[mem] = now.Add(-25 * time.Hour)
	assert.Equal(t, []string{mem}, learning.MemoryDue(c, st, now), "failed yesterday: tried again")

	small, _ := memoryCrew(t, "", 2)
	cs, err := crew.Load(small)
	require.NoError(t, err)
	assert.Empty(t, learning.MemoryDue(cs, learning.MemoryState{}, now), "under memory.max")

	off, _ := memoryCrew(t, "memory: off\n", 12)
	co, err := crew.Load(off)
	require.NoError(t, err)
	assert.False(t, co.Memory.On())
}

// A run whose model gives no plan is recorded as failed; the directory is not counted as tidied.
func TestMemoryTidyFailureIsRetriedNotTidied(t *testing.T) {
	path, mem := memoryCrew(t, "", 12)

	*learning.MemorySeat = func(_, _ string) lesson.Seat {
		return func(context.Context, string, string, string, float64) ([]byte, error) {
			return nil, errors.New("claude: no answer in 50m0s")
		}
	}
	t.Cleanup(func() { *learning.MemorySeat = nil })

	_, _, err := zm(t, path, "memory", "tidy")
	require.ErrorContains(t, err, "no answer")

	c, err := crew.Load(path)
	require.NoError(t, err)

	st := learning.LoadMemoryState(c)
	assert.NotContains(t, st.Dirs, mem)
	assert.Contains(t, st.Failed, mem)
	assert.Empty(t, learning.MemoryDue(c, st, time.Now()))

	out, _, err := zm(t, path, "memory", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "never tidied, failed ")
}
