package crew

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const tempCrew = "namespace: /ns\nroles:\n  dispatcher: {}\n  dev: {}\n"

// tempStore writes the store of temporary roles beside the crew file.
func tempStore(t *testing.T, crewPath, body string) string {
	t.Helper()

	p := Layout{Dir: filepath.Dir(crewPath)}.TempRoles()
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
	require.NoError(t, os.WriteFile(p, []byte(body), 0o600))

	return p
}

func soon() string { return time.Now().Add(72 * time.Hour).Format("2006-01-02 15:04") }

func hasWarning(c *Crew, part string) bool {
	for _, w := range c.Warnings {
		if strings.Contains(w, part) {
			return true
		}
	}

	return false
}

// A temporary role is merged into the crew and marked so; the crew file, its sum and its history stay as they were.
func TestTempRoleMergesWithoutTouchingTheFile(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	path := write(t, tempCrew)
	tempStore(t, path, "roles:\n  watcher: {about: watch the dispatcher, expires: \""+soon()+"\", budget: 5}\n")

	c, err := Load(path)
	require.NoError(t, err)
	require.NotNil(t, c.Roles["watcher"])
	assert.True(t, c.Roles["watcher"].Temp())
	assert.False(t, c.Roles["dev"].Temp())
	assert.Equal(t, "zm-watcher", c.Roles["watcher"].Session)
	assert.Contains(t, c.Names(), "watcher")
	assert.Equal(t, SumOf([]byte(tempCrew)), c.Sum(), "the sum is the crew file's alone")
	assert.True(t, c.PlacedHere(c.Roles["watcher"]))
	assert.Empty(t, c.Warnings)

	file, err := LoadFile(path)
	require.NoError(t, err)
	assert.Nil(t, file.Roles["watcher"], "the crew file alone has no temporary role")

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, tempCrew, string(raw))

	vs, err := HistoryOf(path).List()
	require.NoError(t, err)
	assert.Empty(t, vs, "no version was written")
}

// On a crew over nodes a temporary role is placed on the node that loads it and counts for no node's dispatcher; a machine that is no
// node of the file merges none.
func TestTempRoleIsPlacedHereOnly(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	path := write(t, "namespace: /ns\nhome: alpha\nnodes: {alpha: {}, beta: {}}\nroles:\n  dispatcher: {}\n  dev: {}\n")
	tempStore(t, path, "roles:\n  watcher: {expires: \""+soon()+"\", budget: 5}\n")

	c, err := LoadFor(path, "alpha")
	require.NoError(t, err)
	w := c.Roles["watcher"]
	require.NotNil(t, w)
	assert.Equal(t, []string{"alpha"}, c.PlacesOf(w))
	assert.True(t, c.PlacedHere(w))
	assert.False(t, c.Holds("beta"))

	c, err = LoadFor(path, "beta")
	require.NoError(t, err)
	assert.Equal(t, []string{"beta"}, c.PlacesOf(c.Roles["watcher"]), "where the store is, never elsewhere")
	assert.False(t, c.Holds("beta"), "a temporary role starts no dispatcher on a node")

	c, err = LoadFor(path, "")
	require.NoError(t, err)
	assert.Nil(t, c.Roles["watcher"])
	assert.True(t, hasWarning(c, "no node of the crew"))
}

// What is wrong with the store is a warning, never a crew that does not load: a clash with the file, an entry without expires or
// budget, one with place:, a store that is no YAML, and a merge the crew does not load with.
func TestTempRoleClashesAreWarnings(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	cases := []struct{ crew, store, want string }{
		{tempCrew, "roles:\n  dev: {expires: \"" + soon() + "\", budget: 5, model: x}\n", "in the crew file too"},
		{tempCrew, "roles:\n  watcher: {expires: \"" + soon() + "\"}\n", "needs expires and budget"},
		{tempCrew, "roles:\n  watcher: {budget: 3}\n", "needs expires and budget"},
		{tempCrew, "roles:\n  watcher: {expires: \"" + soon() + "\", budget: 5, place: beta}\n", "runs only on the node"},
		{tempCrew, "roles:\n  watcher: {expires: \"" + soon() + "\", budget: 5, lead: nobody}\n", "no role of the crew file"},
		{tempCrew + "owner: [watcher]\n", "roles:\n  watcher: {expires: \"" + soon() + "\", budget: 5}\n", "a name of the owner"},
		{tempCrew, "roles: [", "left out"},
		{tempCrew, "roles:\n  watcher: {expires: \"" + soon() + "\", budget: 5, keep: sometimes}\n", "does not load with them"},
	}

	for _, tc := range cases {
		path := write(t, tc.crew)
		tempStore(t, path, tc.store)

		c, err := Load(path)
		require.NoError(t, err, tc.store)
		assert.Nil(t, c.Roles["watcher"], tc.store)
		assert.False(t, c.Roles["dev"].Temp(), tc.store)
		assert.True(t, hasWarning(c, tc.want), "%s: %v", tc.store, c.Warnings)
	}
}

// An edit of the crew file is checked on the file alone, and saves the file alone: the store is never written into it, and a store
// that does not read stops nothing.
func TestEditSaveIgnoresTheStore(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	path := write(t, tempCrew)
	tempStore(t, path, "roles:\n  watcher: {expires: \""+soon()+"\", budget: 5, keep: sometimes}\n")

	e, err := Open(path)
	require.NoError(t, err)
	require.NoError(t, e.Set("dev", map[string]string{"model": "opus"}))
	require.NoError(t, e.Save())

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "watcher")
	assert.Contains(t, string(raw), "model: opus")
}

// A push checks and writes the file it carries: a store on the node it lands on changes neither what is taken nor what is said of it.
func TestPutIgnoresTheStore(t *testing.T) {
	path := putDir(t, pushedFile)
	tempStore(t, path, "roles:\n  dev: {expires: \""+soon()+"\", budget: 5}\n  watcher: {keep: sometimes}\n")

	next := strings.Replace(pushedFile, "dev: {place: beta}", "dev: {place: beta, model: opus}", 1)

	res, err := Put(path, []byte(next), opts("beta", SumOf([]byte(pushedFile))))
	require.NoError(t, err)
	assert.True(t, res.Wrote)

	for _, w := range res.Warnings {
		assert.NotContains(t, w, "temp-roles")
	}

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, next, string(raw))
}

// An edit of the store is checked with the crew merged and refuses what the load would leave out; it never writes the crew file.
func TestTempEditSavesTheStoreAlone(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	path := write(t, tempCrew)

	e, err := OpenTemp(path)
	require.NoError(t, err)
	require.NoError(t, e.Add("watcher", map[string]string{"expires": soon(), "budget": "5", "about": "watch"}))
	require.NoError(t, e.Save())

	c, err := Load(path)
	require.NoError(t, err)
	assert.True(t, c.Roles["watcher"].Temp())
	assert.Equal(t, 5.0, c.Roles["watcher"].Budget)

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, tempCrew, string(raw))

	e, err = OpenTemp(path)
	require.NoError(t, err)
	require.NoError(t, e.Set("watcher", map[string]string{"budget": ""}))
	assert.ErrorContains(t, e.Save(), "needs expires and budget")

	e, err = OpenTemp(path)
	require.NoError(t, err)
	assert.ErrorContains(t, e.Set("watcher", map[string]string{"place": "beta"}), "runs only on the node")
}

// The ticker's removal keeps a role whose expires moved since it read the crew, and keeps a tombstone of one it removes.
func TestRemoveTempIfKeepsAMovedExpiry(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	path := write(t, tempCrew)
	tempStore(t, path, "roles:\n  watcher: {expires: \"2026-12-14 09:00\", budget: 5}\n")

	removed, err := RemoveTempIf(path, "watcher", "2026-12-12 09:00", Gone{Role: "watcher", Session: "zm-watcher"})
	require.NoError(t, err)
	assert.False(t, removed)

	removed, err = RemoveTempIf(path, "watcher", "2026-12-14 09:00", Gone{Role: "watcher", Session: "zm-watcher"})
	require.NoError(t, err)
	assert.True(t, removed)

	c, err := Load(path)
	require.NoError(t, err)
	assert.Nil(t, c.Roles["watcher"])
	require.Len(t, c.GoneTemp(), 1)
	assert.Equal(t, "zm-watcher", c.GoneTemp()[0].Session)
}

// A promote writes the role into the crew file without expires; cut short before the entry goes, the file wins at the next load, and the
// beat's prune drops the entry.
func TestPromoteCutShortIsRepaired(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	path := write(t, tempCrew)
	tempStore(t, path, "roles:\n  watcher: {about: watch, expires: \""+soon()+"\", budget: 5}\n")

	te, err := OpenTemp(path)
	require.NoError(t, err)
	fe, err := Open(path)
	require.NoError(t, err)
	require.NoError(t, fe.AddTempRole(te, "watcher", ""))
	require.NoError(t, fe.Save())

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "watcher")
	assert.NotContains(t, string(raw), "expires")
	assert.Contains(t, string(raw), "budget: 5")

	// The process died here: the entry is still in the store.
	c, err := Load(path)
	require.NoError(t, err)
	require.NotNil(t, c.Roles["watcher"])
	assert.False(t, c.Roles["watcher"].Temp(), "the crew file wins")
	assert.True(t, c.Roles["watcher"].ExpiresAt().IsZero())

	dropped, err := PruneTemp(path, func(n string) bool { return c.Roles[n] != nil && !c.Roles[n].Temp() })
	require.NoError(t, err)
	assert.Equal(t, []string{"watcher"}, dropped)

	c, err = Load(path)
	require.NoError(t, err)
	assert.False(t, c.Roles["watcher"].Temp())
	assert.False(t, hasWarning(c, "temp-roles"))
}

// The limit holds at load, whoever wrote the store: an expires more than 30 days after the store's last write is left out, so a
// session that writes the file itself buys no more than a write through zmina would.
func TestTempExpiresPastTheLimitIsLeftOut(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	path := write(t, tempCrew)
	store := tempStore(t, path, "roles:\n  watcher: {expires: \"2099-01-01\", budget: 5}\n")

	c, err := Load(path)
	require.NoError(t, err)
	assert.Nil(t, c.Roles["watcher"])
	assert.True(t, hasWarning(c, "more than 30 days after the store was written"))
	require.Len(t, c.TempLeftOut(), 1)
	assert.WithinDuration(t, time.Now().Add(TempMaxLife), c.TempLeftOut()[0].Deadline, time.Minute)

	// Within the limit of a fresh write, past it of an old one.
	tempStore(t, path, "roles:\n  watcher: {expires: \""+soon()+"\", budget: 5}\n")
	c, err = Load(path)
	require.NoError(t, err)
	assert.True(t, c.Roles["watcher"].Temp())

	old := time.Now().Add(-40 * 24 * time.Hour)
	require.NoError(t, os.Chtimes(store, old, old))
	c, err = Load(path)
	require.NoError(t, err)
	assert.Nil(t, c.Roles["watcher"])
}
