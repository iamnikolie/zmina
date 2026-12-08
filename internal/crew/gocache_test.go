package crew

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// go_cache is off unless the crew file gives a cap: a size alone, or a block with every, holds and dir; bad values refuse
// the file.
func TestGoCacheKey(t *testing.T) {
	base := "dir: " + t.TempDir() + "\nroles:\n  dispatcher:\n"

	c, err := Load(write(t, base))
	require.NoError(t, err)
	assert.False(t, c.GoCache.On())

	c, err = Load(write(t, base+"go_cache: off\n"))
	require.NoError(t, err)
	assert.False(t, c.GoCache.On())

	c, err = Load(write(t, base+"go_cache: 20G\n"))
	require.NoError(t, err)
	assert.True(t, c.GoCache.On())
	assert.Equal(t, int64(20<<30), c.GoCache.MaxBytes())
	assert.Equal(t, DefaultGoCacheEvery, c.GoCache.Interval())

	c, err = Load(write(t, base+"go_cache: {max: 512MiB, every: 30m, holds: [\"~/locks/run-<n>.lock\", /var/a.lock], hold_slots: 2, dir: /cache/go}\n"))
	require.NoError(t, err)
	assert.Equal(t, int64(512<<20), c.GoCache.MaxBytes())
	assert.Equal(t, 30*time.Minute, c.GoCache.Interval())

	locks := filepath.Join(ExpandHome("~"), "locks")
	assert.Equal(t, []string{locks + "/run-1.lock", locks + "/run-2.lock", "/var/a.lock"}, c.GoCache.HoldPaths())
	assert.Equal(t, "/cache/go", c.GoCache.CacheDir(func(string) string { return "/elsewhere" }))

	none := func(string) string { return "" }
	assert.Equal(t, "/env/cache", GoCache{Max: "1G"}.CacheDir(func(string) string { return "/env/cache" }))
	assert.Empty(t, GoCache{Max: "1G"}.CacheDir(func(string) string { return "off" }))
	assert.Equal(t, "go-build", filepath.Base(GoCache{Max: "1G"}.CacheDir(none)))

	for v, want := range map[string]string{
		"go_cache: 20\n":                                "go_cache.max",
		"go_cache: 100M\n":                              "256M at least",
		"go_cache: {max: 1G, every: 10s}\n":             "go_cache.every",
		"go_cache: {max: 1G, holds: [run.lock]}\n":      "go_cache.holds",
		"go_cache: {max: 1G, holds: [/x/run-*.lock]}\n": "never a glob",
		"go_cache: {max: 1G, holds: [/x/<n>-<n>]}\n":    "go_cache.holds",
		"go_cache: {max: 1G, hold_slots: 100}\n":        "go_cache.hold_slots",
		"go_cache: {max: 1G, dir: cache}\n":             "go_cache.dir",
	} {
		_, err := Load(write(t, base+v))
		assert.ErrorContains(t, err, want, v)
	}
}

// A hold with <n> is the slots 1 to hold_slots (4), made or not, and up to a higher slot whose file is there; a slot file
// of another name is not counted.
func TestGoCacheHoldPathsNumbersEverySlot(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a[b]")
	require.NoError(t, os.MkdirAll(dir, 0o700))

	g := GoCache{Max: "1G", Holds: []string{dir + "/run-<n>.lock"}}
	want := func(ns ...int) []string {
		var out []string
		for _, n := range ns {
			out = append(out, fmt.Sprintf("%s/run-%d.lock", dir, n))
		}

		return out
	}

	assert.Equal(t, want(1, 2, 3, 4), g.HoldPaths())

	for _, name := range []string{"run-6.lock", "run-x.lock", "run-9.lock.bak"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), nil, 0o600))
	}

	assert.Equal(t, want(1, 2, 3, 4, 5, 6), g.HoldPaths())
}
