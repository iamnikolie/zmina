package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/running"
	"github.com/iamnikolie/zmina/internal/todolist"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// todo add --until stores an absolute time on the ask, which todo ls says in one clause and --json and the plugin item
// carry; a bad value is refused and makes no ask.
func TestTodoAddUntil(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	before := time.Now()
	out, _, err := zm(t, file, "todo", "add", "Ship the docs?", "--rec", "yes", "--until", "6h")
	require.NoError(t, err)
	assert.Equal(t, "A-1\n", out)

	ask, err := cli.AskStore(mustCrew(t, file)).Get("A-1")
	require.NoError(t, err)
	assert.WithinDuration(t, before.Add(6*time.Hour), ask.Until, time.Minute)
	assert.Contains(t, string(mustRead(t, filepath.Join(filepath.Dir(file), "asks", "A-1.json"))), `"until": "`)

	out, _, err = zm(t, file, "todo", "ls")
	require.NoError(t, err)
	assert.Regexp(t, `A-1 .* · until (\w{3} )?\d\d:\d\d`, out)

	var list struct {
		Items []todolist.Item `json:"items"`
	}

	out, _, err = zm(t, file, "todo", "ls", "--json")
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal([]byte(out), &list))
	require.Len(t, list.Items, 1)
	assert.True(t, ask.Until.Equal(list.Items[0].Until))
	assert.True(t, ask.Until.Equal(running.ItemFacts(mustCrew(t, file), list.Items[0]).Until))

	_, _, err = zm(t, file, "todo", "add", "Ship the site?", "--until", "soon")
	require.ErrorContains(t, err, `--until "soon"`)

	_, err = os.Stat(filepath.Join(filepath.Dir(file), "asks", "A-2.json"))
	require.ErrorIs(t, err, os.ErrNotExist, "a refused --until makes no ask")

	// An action ask is zmina's own words: --until is not given with it.
	_, _, err = zm(t, file, "todo", "add", "--action", "crew-push", "beta", "--until", "6h")
	require.ErrorContains(t, err, "--until is not given with it")

	// An ask given no --until has none, and says none.
	_, _, err = zm(t, file, "todo", "add", "Sign in")
	require.NoError(t, err)

	ask, _ = cli.AskStore(mustCrew(t, file)).Get("A-2")
	assert.True(t, ask.Until.IsZero())
	assert.NotContains(t, string(mustRead(t, filepath.Join(filepath.Dir(file), "asks", "A-2.json"))), `"until"`)
}

// An ask file written before until was kept reads as before and, written back, is the same file.
func TestOldAskWithoutUntilIsWrittenBackUnchanged(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	store := cli.AskStore(mustCrew(t, file))
	old := `{
  "id": "A-1",
  "kind": "decision",
  "text": "Rename the flag?",
  "rec": "keep",
  "role": "dev",
  "class": "look",
  "state": "open",
  "created": "2026-11-01T10:00:00Z",
  "updated": "2026-11-01T10:00:00Z"
}`
	path := filepath.Join(store.Dir, "A-1.json")
	require.NoError(t, os.MkdirAll(store.Dir, 0o700))
	require.NoError(t, os.WriteFile(path, []byte(old), 0o600))

	ask, err := store.Get("A-1")
	require.NoError(t, err)
	assert.True(t, ask.Until.IsZero())

	out, _, err := zm(t, file, "todo", "ls")
	require.NoError(t, err)
	assert.NotContains(t, out, "until")

	require.NoError(t, store.Put(ask))
	assert.Equal(t, old, string(mustRead(t, path)))
}
