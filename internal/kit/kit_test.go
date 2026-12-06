package kit

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// put writes a file under dir, its folders with it.
func put(t *testing.T, dir, rel string) {
	t.Helper()

	p := filepath.Join(dir, rel)
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
	require.NoError(t, os.WriteFile(p, []byte("x"), 0o600))
}

// Every kind is found at its own place in a folder; the first folder of kit_from that holds a name gives it, the later
// ones that hold it too are kept as a clash; a name in none is missing.
func TestResolveTakesTheFirstFolderThatHoldsAName(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()

	put(t, a, "skills/review/SKILL.md")
	put(t, a, "agents/scout.md")
	put(t, a, "rules/house.md")
	put(t, a, "hooks/recall.json")
	put(t, a, "mcp/tracker.json")
	put(t, a, "settings/quiet.json")
	put(t, b, "skills/review/SKILL.md")
	put(t, b, "skills/notes/SKILL.md")

	roots := []Root{{As: "a", Dir: a}, {As: "b", Dir: b}}
	k := Resolve(roots, Names{
		Skills: []string{"review", "notes"}, Agents: []string{"scout"}, Rules: []string{"house"},
		Hooks: []string{"recall"}, MCP: []string{"tracker"}, Settings: []string{"quiet", "loud"},
	})

	assert.Equal(t, []Entry{
		{Kind: Skills, Name: "review", Path: filepath.Join(a, "skills", "review"), From: "a", Also: []string{"b"}},
		{Kind: Skills, Name: "notes", Path: filepath.Join(b, "skills", "notes"), From: "b"},
		{Kind: Agents, Name: "scout", Path: filepath.Join(a, "agents", "scout.md"), From: "a"},
		{Kind: Rules, Name: "house", Path: filepath.Join(a, "rules", "house.md"), From: "a"},
		{Kind: Hooks, Name: "recall", Path: filepath.Join(a, "hooks", "recall.json"), From: "a"},
		{Kind: MCP, Name: "tracker", Path: filepath.Join(a, "mcp", "tracker.json"), From: "a"},
		{Kind: Settings, Name: "quiet", Path: filepath.Join(a, "settings", "quiet.json"), From: "a"},
	}, k.Entries)
	assert.Equal(t, []Missing{{Kind: Settings, Name: "loud"}}, k.Missing)
	assert.Equal(t, []Entry{k.Entries[0]}, k.Clashes())
	assert.EqualError(t, k.Err(roots), "kit settings loud: in none of kit_from (a, b)")
}

// A skill is a folder with its SKILL.md: a folder without one is no skill, nor is a file of the name.
func TestASkillNeedsItsSkillFile(t *testing.T) {
	a := t.TempDir()

	require.NoError(t, os.MkdirAll(filepath.Join(a, "skills", "empty"), 0o700))
	put(t, a, "skills/flat")

	k := Resolve([]Root{{As: "a", Dir: a}}, Names{Skills: []string{"empty", "flat"}})
	assert.Empty(t, k.Entries)
	assert.Len(t, k.Missing, 2)
}

// In the namespace only skills and agents are looked up: its rules, hooks or settings folders are never read, so a
// name found only there is missing, said so.
func TestTheNamespaceGivesSkillsAndAgentsOnly(t *testing.T) {
	ns := t.TempDir()

	put(t, ns, "skills/review/SKILL.md")
	put(t, ns, "agents/scout.md")
	put(t, ns, "hooks/recall.json")

	roots := []Root{{As: Namespace, Dir: ns, Namespace: true}}
	k := Resolve(roots, Names{Skills: []string{"review"}, Agents: []string{"scout"}, Hooks: []string{"recall"}})

	assert.Len(t, k.Entries, 2)
	assert.Equal(t, []Missing{{Kind: Hooks, Name: "recall"}}, k.Missing)
	assert.EqualError(t, k.Err(roots), "kit hooks recall: no folder of kit_from holds hooks")
}

// kit_base's names come first, then the role's own, each once.
func TestMergePutsTheBaseFirstAndEachNameOnce(t *testing.T) {
	got := Merge(Names{Hooks: []string{"recall"}, Rules: []string{"house"}},
		Names{Hooks: []string{"guard", "recall"}, Skills: []string{"review"}})

	assert.Equal(t, Names{Skills: []string{"review"}, Rules: []string{"house"}, Hooks: []string{"recall", "guard"}}, got)
}

// A name is a plain word: no path, nothing hidden, listed once in its kind.
func TestCheckRefusesAPathAndATwiceListedName(t *testing.T) {
	require.NoError(t, Names{Skills: []string{"review", "anthropic.docx", "a_b-2"}}.Check("kit"))
	require.EqualError(t, Names{Skills: []string{"../review"}}.Check("kit"),
		`kit.skills "../review": a plain name (a letter or digit, then letters, digits, '.', '_', '-'), no path`)
	require.EqualError(t, Names{Agents: []string{".hidden"}}.Check("kit_base"),
		`kit_base.agents ".hidden": a plain name (a letter or digit, then letters, digits, '.', '_', '-'), no path`)
	require.EqualError(t, Names{Rules: []string{"house", "house"}}.Check("kit"), "kit.rules: house is listed twice")
}

// A name of the right characters that starts with '.', '_' or '-' is refused, and the message says why.
func TestCheckSaysTheFirstCharacterRule(t *testing.T) {
	require.NoError(t, Names{Skills: []string{"2fa", "Review"}}.Check("kit"))

	for _, name := range []string{".hidden", "_draft", "-x"} {
		require.EqualError(t, Names{Agents: []string{name}}.Check("kit_base"),
			`kit_base.agents "`+name+`": a plain name (a letter or digit, then letters, digits, '.', '_', '-'), no path`)
	}
}

// The flags of a Claude role's kit: no user settings, the kit as a plugin, its rules on the system prompt, its own MCP
// servers only, and the MCP file only when it names one.
func TestFlags(t *testing.T) {
	dir := filepath.Join("state", "kits", "dev")

	assert.Equal(t, []string{"--setting-sources", "project,local", "--plugin-dir", dir,
		"--append-system-prompt-file", filepath.Join(dir, "rules.md"), "--strict-mcp-config"}, Kit{}.Flags(dir))

	k := Kit{Entries: []Entry{{Kind: MCP, Name: "tracker"}}}
	assert.Equal(t, []string{"--mcp-config", filepath.Join(dir, "mcp.json")}, k.Flags(dir)[7:])
}
