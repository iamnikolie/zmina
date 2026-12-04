package kit

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// entry writes text as an entry of kind in dir and gives it as resolved.
func entry(t *testing.T, dir, kind, name, text string) Entry {
	t.Helper()

	p := filepath.Join(dir, kind, name+".json")
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
	require.NoError(t, os.WriteFile(p, []byte(text), 0o600))

	return Entry{Kind: kind, Name: name, Path: p, From: dir}
}

// Settings are set in the kit's order: a key two of them set is the later one's, and said so.
func TestSettingsTakeTheLaterOfTwoThatSetAKey(t *testing.T) {
	dir := t.TempDir()
	k := Kit{Entries: []Entry{
		entry(t, dir, Settings, "base", `{"theme": "dark", "env": {"A": "1"}}`),
		entry(t, dir, Settings, "own", `{"theme": "light"}`),
	}}

	values, by, overlaps, err := k.Settings()
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"theme": "light", "env": map[string]any{"A": "1"}}, values)
	assert.Equal(t, map[string]string{"theme": "own", "env": "base"}, by)
	assert.Equal(t, []Overlap{{Key: "theme", By: []string{"base", "own"}}}, overlaps)

	values, _, _, err = Kit{}.Settings()
	require.NoError(t, err)
	assert.Nil(t, values, "none without settings")
}

// Hooks files are joined event by event in the kit's order; one whose event is not a list is refused.
func TestHooksAreJoinedEventByEvent(t *testing.T) {
	dir := t.TempDir()
	k := Kit{Entries: []Entry{
		entry(t, dir, Hooks, "a", `{"hooks": {"SessionStart": [{"hooks": [{"type": "command", "command": "a"}]}]}}`),
		entry(t, dir, Hooks, "b", `{"hooks": {"SessionStart": [{"hooks": [{"type": "command", "command": "b"}]}], "Stop": []}}`),
	}}

	hooks, err := k.Hooks()
	require.NoError(t, err)
	require.Len(t, hooks["SessionStart"], 2)
	assert.Equal(t, "a", hooks["SessionStart"][0].(map[string]any)["hooks"].([]any)[0].(map[string]any)["command"])
	assert.Contains(t, hooks, "Stop")

	bad := Kit{Entries: []Entry{entry(t, dir, Hooks, "c", `{"hooks": {"Stop": {"type": "command"}}}`)}}
	_, err = bad.Hooks()
	require.ErrorContains(t, err, "kit hooks c: "+filepath.Join(dir, "hooks", "c.json")+": Stop is not a list of hook groups")

	hooks, err = Kit{}.Hooks()
	require.NoError(t, err)
	assert.Nil(t, hooks)
}

// A settings entry that sets enabledPlugins fails the check, naming it: a kit role gets no plugin by name.
func TestCheckRefusesSettingsThatEnablePlugins(t *testing.T) {
	a := t.TempDir()
	put(t, a, "settings/quiet.json")
	require.NoError(t, os.WriteFile(filepath.Join(a, "settings", "quiet.json"), []byte(`{"effortLevel": "high"}`), 0o600))
	put(t, a, "settings/plugins.json")
	require.NoError(t, os.WriteFile(filepath.Join(a, "settings", "plugins.json"), []byte(`{"enabledPlugins": {"x@y": true}}`), 0o600))

	roots := []Root{{As: "a", Dir: a}}
	require.NoError(t, Resolve(roots, Names{Settings: []string{"quiet"}}).Check())
	require.EqualError(t, Resolve(roots, Names{Settings: []string{"quiet", "plugins"}}).Check(),
		"kit settings plugins: sets enabledPlugins, which would load plugins of the namespace into a kit role: a kit names no plugin")
}
