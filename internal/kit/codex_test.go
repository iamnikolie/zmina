package kit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// write puts text in a file under dir, its folders with it.
func write(t *testing.T, dir, rel, text string) {
	t.Helper()

	p := filepath.Join(dir, rel)
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
	require.NoError(t, os.WriteFile(p, []byte(text), 0o600))
}

// A Codex role's subagent is a Codex agent file, agents/<name>.toml: a Claude one of the same name is not it.
func TestACodexKitTakesCodexAgentFiles(t *testing.T) {
	a := t.TempDir()

	put(t, a, "agents/scout.md")
	put(t, a, "agents/critic.md")
	put(t, a, "agents/critic.toml")

	roots := []Root{{As: "a", Dir: a}}
	k := ResolveCodex(roots, Names{Agents: []string{"scout", "critic"}})

	assert.True(t, k.Codex)
	assert.Equal(t, []Entry{{Kind: Agents, Name: "critic", Path: filepath.Join(a, "agents", "critic.toml"), From: "a"}}, k.Entries)
	assert.Equal(t, []Missing{{Kind: Agents, Name: "scout"}}, k.Missing)
	assert.False(t, Resolve(roots, Names{Agents: []string{"scout"}}).Codex)
}

// A Codex kit applies its subagents, rules and hooks; its skills, MCP servers and settings are not applied yet. A
// Claude kit applies every kind.
func TestACodexKitAppliesAgentsRulesAndHooksOnly(t *testing.T) {
	k := Kit{Codex: true, Entries: []Entry{{Kind: Agents}, {Kind: Rules}, {Kind: Skills}, {Kind: Hooks}, {Kind: MCP}, {Kind: Skills}}}
	assert.Equal(t, []string{Skills, MCP}, k.Unbuilt())

	k.Codex = false
	assert.Empty(t, k.Unbuilt())
}

// What a thread would get outside its kit: the skill folders of the Codex home and of ~/.agents/skills, by the name
// their SKILL.md gives (else the folder's), each once and sorted; dot folders, folders without a SKILL.md and files
// are not skills; the plugins config.toml enables, not those it turns off. Folders that are not there give nothing.
func TestReadCodexHomeListsWhatTheKitSwitchesOff(t *testing.T) {
	home, agents := t.TempDir(), t.TempDir()

	write(t, home, "skills/notes/SKILL.md", "---\nname: notes\ndescription: x\n---\nbody\n")
	write(t, home, "skills/renamed-dir/SKILL.md", "---\ndescription: x\nname: \"review\"\n---\n")
	write(t, home, "skills/plain/SKILL.md", "no front matter\nname: not-this\n")
	write(t, home, "skills/.system/inner/SKILL.md", "---\nname: inner\n---\n")
	write(t, home, "skills/empty/README.md", "x")
	write(t, home, "skills/flat", "x")
	write(t, agents, "notes/SKILL.md", "---\nname: notes\n---\n")
	write(t, agents, "atlas/SKILL.md", "---\nname: atlas\n---\n")
	write(t, home, "config.toml", `model = "m"
[plugins."docs@acme.market"]
enabled = true
[plugins."off@acme"]
enabled = false
[plugins."calendar@acme"]
enabled = true
`)

	h, err := ReadCodexHome(home, agents)
	require.NoError(t, err)
	assert.Equal(t, CodexHome{Skills: []string{"atlas", "notes", "plain", "review"},
		Plugins: []string{"calendar@acme", "docs@acme.market"}}, h)

	h, err = ReadCodexHome(filepath.Join(home, "gone"), filepath.Join(agents, "gone"))
	require.NoError(t, err)
	assert.Equal(t, CodexHome{}, h)

	write(t, home, "config.toml", "[plugins\n")
	_, err = ReadCodexHome(home, agents)
	assert.ErrorContains(t, err, "invalid TOML")
}

// A Codex kit is built afresh into its dir: copies of its agent files, its rules joined, and the thread config its
// bridge lays over the profile, as nested objects: the Codex home's skills off by name, the bundled ones off, every
// plugin the home enables off by name and the rest by _default, the apps off, the rules as developer_instructions and
// each subagent pointing at its copy, with the description its file gives.
func TestBuildCodexWritesTheThreadConfig(t *testing.T) {
	lib := t.TempDir()

	write(t, lib, "agents/scout.toml", "name = \"scout\"\ndescription = \"Scouts the repo.\"\ndeveloper_instructions = \"Reply SCOUT-OK.\"\n")
	write(t, lib, "agents/critic.toml", "developer_instructions = \"Critique.\"\n")
	write(t, lib, "rules/house.md", "\nHouse rule.\n")
	write(t, lib, "rules/tests.md", "Test rule.\n")

	k := ResolveCodex([]Root{{As: "lib", Dir: lib}}, Names{Agents: []string{"scout", "critic"}, Rules: []string{"house", "tests"}})
	require.Empty(t, k.Missing)

	dir := filepath.Join(t.TempDir(), "kits", "pat")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	write(t, dir, "stale.txt", "from the last start")

	h := CodexHome{Skills: []string{"notes", "review"}, Plugins: []string{"docs@acme.market"}}
	require.NoError(t, BuildCodex(dir, k, h))

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)

	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}

	assert.Equal(t, []string{"agents", CodexFile, RulesFile}, got, "built afresh: what the last start left is gone")

	st, err := os.Lstat(filepath.Join(dir, "agents", "scout.toml"))
	require.NoError(t, err)
	assert.True(t, st.Mode().IsRegular(), "an agent file is a copy")

	raw, err := os.ReadFile(filepath.Join(dir, CodexFile))
	require.NoError(t, err)

	var cfg map[string]any
	require.NoError(t, json.Unmarshal(raw, &cfg))
	assert.Equal(t, map[string]any{
		"skills": map[string]any{
			"bundled": map[string]any{"enabled": false},
			"config": []any{
				map[string]any{"name": "notes", "enabled": false},
				map[string]any{"name": "review", "enabled": false},
			},
		},
		"plugins": map[string]any{
			"_default":         map[string]any{"enabled": false},
			"docs@acme.market": map[string]any{"enabled": false},
		},
		"features":               map[string]any{"apps": false},
		"developer_instructions": "House rule.\n\nTest rule.",
		"agents": map[string]any{
			"scout":  map[string]any{"config_file": filepath.Join(dir, "agents", "scout.toml"), "description": "Scouts the repo."},
			"critic": map[string]any{"config_file": filepath.Join(dir, "agents", "critic.toml")},
		},
	}, cfg)
	assert.NotContains(t, string(raw), `"skills.`, "nested objects, never dotted keys")
}

// An empty Codex kit still switches off what is outside it; an agent file that is no TOML, a kit naming skills (not
// applied yet) and a Claude kit refuse the build, and leave what the dir held.
func TestBuildCodexRefusesWhatItCannotApply(t *testing.T) {
	lib := t.TempDir()
	write(t, lib, "agents/broken.toml", "name = \n")
	write(t, lib, "skills/notes/SKILL.md", "x")

	dir := filepath.Join(t.TempDir(), "pat")
	require.NoError(t, BuildCodex(dir, ResolveCodex(nil, Names{}), CodexHome{}))

	raw, err := os.ReadFile(filepath.Join(dir, CodexFile))
	require.NoError(t, err)
	assert.JSONEq(t, `{"skills":{"bundled":{"enabled":false}},"plugins":{"_default":{"enabled":false}},"features":{"apps":false}}`, string(raw))

	roots := []Root{{As: "lib", Dir: lib}}
	assert.ErrorContains(t, BuildCodex(dir, ResolveCodex(roots, Names{Agents: []string{"broken"}}), CodexHome{}),
		"kit agents broken: "+filepath.Join(lib, "agents", "broken.toml")+" is not a Codex agent file (TOML)")
	assert.ErrorContains(t, BuildCodex(dir, ResolveCodex(roots, Names{Skills: []string{"notes"}}), CodexHome{}),
		"kit skills: not applied by this zmina yet")
	assert.ErrorContains(t, BuildCodex(dir, Resolve(roots, Names{}), CodexHome{}), "built by Build")
	assert.ErrorContains(t, Build(dir, ResolveCodex(roots, Names{})), "built by BuildCodex")

	_, err = os.Stat(filepath.Join(dir, CodexFile))
	assert.NoError(t, err, "a refused build leaves the last one")
}
