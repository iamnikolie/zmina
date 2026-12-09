package kit

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An Antigravity kit applies its skills, rules, hooks and MCP servers; its subagents and settings are refused. Its
// entries are looked up as a Claude role's are.
func TestAnAntigravityKitAppliesSkillsRulesHooksAndMCPOnly(t *testing.T) {
	lib := t.TempDir()
	write(t, lib, "agents/scout.md", "---\nname: scout\n---\nScout.\n")

	k := ResolveAntigravity([]Root{{As: "lib", Dir: lib}}, Names{Agents: []string{"scout"}})
	assert.Equal(t, RuntimeAntigravity, k.Runtime)
	assert.Equal(t, []Entry{{Kind: Agents, Name: "scout", Path: filepath.Join(lib, "agents", "scout.md"), From: "lib"}}, k.Entries)

	k = Kit{Runtime: RuntimeAntigravity, Entries: []Entry{{Kind: Hooks}, {Kind: Skills}, {Kind: Agents}, {Kind: Rules},
		{Kind: MCP}, {Kind: Settings}, {Kind: Hooks}}}
	assert.Equal(t, []string{Agents, Settings}, k.Unbuilt())
	assert.Equal(t, []string{"--kit-config", filepath.Join("/k", "antigravity-config.json")}, AntigravityFlags("/k"))
}

// The build links the skills, joins the rules and writes the session config: the rules' text and the MCP servers as
// ACP's list, by name, env and headers as name/value lists, args always a list.
func TestBuildAntigravityWritesTheSessionConfig(t *testing.T) {
	lib := t.TempDir()
	write(t, lib, "skills/review/SKILL.md", skill("review"))
	write(t, lib, "rules/house.md", "\nHouse rule.\n")
	write(t, lib, "rules/tests.md", "Test rule.\n")
	write(t, lib, "mcp/docs.json", `{"mcpServers": {"docs": {"command": "docs-mcp", "args": ["--port", "0"],
		"env": {"B": "2", "A": "1"}}, "bare": {"type": "stdio", "command": "bare-mcp"}}}`)
	write(t, lib, "mcp/search.json", `{"mcpServers": {"search": {"type": "http", "url": "https://search.example",
		"headers": {"X-Team": "acme"}}}}`)

	k := ResolveAntigravity([]Root{{As: "lib", Dir: lib}}, Names{Skills: []string{"review"},
		Rules: []string{"house", "tests"}, MCP: []string{"docs", "search"}})
	require.Empty(t, k.Missing)
	require.Empty(t, k.Unbuilt())
	require.NoError(t, k.Check())

	dir := filepath.Join(t.TempDir(), "kits", "pat")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	write(t, dir, "stale.txt", "from the last start")

	require.NoError(t, BuildAntigravity(dir, k, "zmina"))

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)

	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}

	assert.Equal(t, []string{AntigravityFile, RulesFile, Skills}, got, "no plugin manifest, no stale file")

	link, err := os.Readlink(filepath.Join(dir, Skills, "review"))
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(lib, "skills", "review"), link)

	rules, err := os.ReadFile(filepath.Join(dir, RulesFile))
	require.NoError(t, err)
	assert.Equal(t, "House rule.\n\nTest rule.\n", string(rules))

	raw, err := os.ReadFile(filepath.Join(dir, AntigravityFile))
	require.NoError(t, err)
	assert.JSONEq(t, `{"rules": "House rule.\n\nTest rule.\n", "mcpServers": [
		{"name": "bare", "command": "bare-mcp", "args": [], "env": []},
		{"name": "docs", "command": "docs-mcp", "args": ["--port", "0"], "env": [{"name": "A", "value": "1"}, {"name": "B", "value": "2"}]},
		{"type": "http", "name": "search", "url": "https://search.example", "headers": [{"name": "X-Team", "value": "acme"}]}]}`,
		string(raw))
}

// A kit with neither rules nor MCP servers still writes both keys: the bridge reads an empty text and an empty list.
func TestBuildAntigravityWritesAnEmptyConfig(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pat")
	require.NoError(t, BuildAntigravity(dir, ResolveAntigravity(nil, Names{}), "zmina"))

	raw, err := os.ReadFile(filepath.Join(dir, AntigravityFile))
	require.NoError(t, err)
	assert.JSONEq(t, `{"rules": "", "mcpServers": []}`, string(raw))
}

// What agy acp could not be given as written refuses the build, naming the server; so do the kinds it does not apply,
// and a kit of another runtime.
func TestBuildAntigravityRefusesWhatItCannotApply(t *testing.T) {
	lib := t.TempDir()
	write(t, lib, "hooks/guard.json", `{"hooks": {"PreToolUse": [{"hooks": [{"type": "command", "command": "true"}]}]}}`)
	write(t, lib, "settings/calm.json", `{"model": "x"}`)

	for name, server := range map[string]string{
		"sse":     `{"type": "sse", "url": "https://x.example"}`,
		"cwd":     `{"command": "x", "cwd": "/tmp"}`,
		"nocmd":   `{"args": ["a"]}`,
		"nourl":   `{"type": "http"}`,
		"argnum":  `{"command": "x", "args": [1]}`,
		"envnum":  `{"command": "x", "env": {"A": 1}}`,
		"expand":  `{"command": "x", "env": {"TOKEN": "${TOKEN}"}}`,
		"hexpand": `{"type": "http", "url": "https://x.example", "headers": {"Authorization": "Bearer ${KEY}"}}`,
		"list":    `["x"]`,
	} {
		write(t, lib, "mcp/"+name+".json", `{"mcpServers": {"`+name+`": `+server+`}}`)
	}

	roots := []Root{{As: "lib", Dir: lib}}
	dir := filepath.Join(t.TempDir(), "pat")
	require.NoError(t, BuildAntigravity(dir, ResolveAntigravity(roots, Names{}), "zmina"))

	for name, want := range map[string]string{
		"sse":     "kit mcp server sse: type sse, which an Antigravity role is not given: agy acp takes stdio and http servers",
		"cwd":     "kit mcp server cwd: sets cwd, which agy acp is not given (a stdio server takes only command, args, env)",
		"nocmd":   "kit mcp server nocmd: no command",
		"nourl":   "kit mcp server nourl: no url",
		"argnum":  "kit mcp server argnum: args[0] is not a string",
		"envnum":  "kit mcp server envnum: env.A is not a string",
		"expand":  "kit mcp server expand: env.TOKEN holds ${...}, which agy acp does not expand: write the value itself",
		"hexpand": "kit mcp server hexpand: headers.Authorization holds ${...}",
		"list":    "kit mcp server list: not a JSON object",
	} {
		k := ResolveAntigravity(roots, Names{MCP: []string{name}})
		require.Empty(t, k.Missing, name)
		assert.ErrorContains(t, k.Check(), want, name)
		assert.ErrorContains(t, BuildAntigravity(dir, k, "zmina"), want, name)
	}

	assert.ErrorContains(t, BuildAntigravity(dir, ResolveAntigravity(roots, Names{Hooks: []string{"guard"},
		Settings: []string{"calm"}}), "zmina"), "kit settings: not applied by this zmina yet")
	assert.NoError(t, ResolveAntigravity(roots, Names{Settings: []string{"calm"}}).Refused(),
		"an Antigravity kit's settings are refused as unbuilt, not by the settings rule")
	assert.ErrorContains(t, BuildAntigravity(dir, Resolve(roots, Names{}), "zmina"), "not built by BuildAntigravity")
	assert.ErrorContains(t, BuildAntigravity(dir, ResolveCodex(roots, Names{}), "zmina"), "not built by BuildAntigravity")
	assert.ErrorContains(t, Build(dir, ResolveAntigravity(roots, Names{})), "built by BuildAntigravity")
	assert.ErrorContains(t, BuildCodex(dir, ResolveAntigravity(roots, Names{}), CodexHome{}), "not built by BuildCodex")

	raw, err := os.ReadFile(filepath.Join(dir, AntigravityFile))
	require.NoError(t, err, "a refused build leaves the last one")
	assert.JSONEq(t, `{"rules": "", "mcpServers": []}`, string(raw))
}
