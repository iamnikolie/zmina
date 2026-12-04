package crew

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/kit"
)

// kitCrew writes a crew whose library/ folder (next to the crew file) and namespace hold a few entries, the body after
// the roles' common head.
func kitCrew(t *testing.T, body string) string {
	t.Helper()
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	dir := t.TempDir()
	for _, rel := range []string{"library/skills/review/SKILL.md", "library/rules/house.md", "library/hooks/recall.json",
		"ns/skills/review/SKILL.md", "ns/agents/scout.md"} {
		p := filepath.Join(dir, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, []byte("x"), 0o600))
	}

	path := filepath.Join(dir, "crew.yaml")
	require.NoError(t, os.WriteFile(path, []byte("namespace: "+filepath.Join(dir, "ns")+"\ndir: "+dir+"\n"+body), 0o600))

	return path
}

// A role's kit is kit_base's names then its own, looked up in kit_from in order: a relative folder is next to the crew
// file, namespace is the namespace. A role without kit: has none, whatever kit_base says.
func TestKitResolvesInKitFromOrder(t *testing.T) {
	path := kitCrew(t, `kit_from: [library, namespace]
kit_base: {hooks: [recall]}
roles:
  dispatcher: {}
  alex:
    kit: {skills: [review], agents: [scout], rules: [house]}
`)

	c, err := LoadStrict(path)
	require.NoError(t, err)

	dir := filepath.Dir(path)
	assert.Equal(t, []kit.Root{{As: "library", Dir: filepath.Join(dir, "library")},
		{As: "namespace", Dir: filepath.Join(dir, "ns"), Namespace: true}}, c.KitRoots())

	alex := c.Roles["alex"]
	require.True(t, alex.HasKit())
	require.NoError(t, alex.KitErr())

	k := alex.ResolvedKit()
	assert.Equal(t, []kit.Entry{
		{Kind: kit.Skills, Name: "review", Path: filepath.Join(dir, "library", "skills", "review"), From: "library", Also: []string{"namespace"}},
		{Kind: kit.Agents, Name: "scout", Path: filepath.Join(dir, "ns", "agents", "scout.md"), From: "namespace"},
		{Kind: kit.Rules, Name: "house", Path: filepath.Join(dir, "library", "rules", "house.md"), From: "library"},
		{Kind: kit.Hooks, Name: "recall", Path: filepath.Join(dir, "library", "hooks", "recall.json"), From: "library"},
	}, k.Entries)

	d := c.Roles["dispatcher"]
	assert.False(t, d.HasKit())
	assert.Empty(t, d.ResolvedKit().Entries)
	assert.Equal(t, filepath.Join(dir, "kits", "alex"), c.Layout().Kit("alex"))
}

// A name in no folder: the crew still loads (one stale entry never stops the ticker) and the role says which; the crew
// check of an edit refuses it, naming the role, the kind and the name.
func TestAnUnknownKitNameFailsTheCrewCheck(t *testing.T) {
	path := kitCrew(t, `kit_from: [library]
roles:
  dispatcher: {}
  alex:
    kit: {skills: [review, ghost]}
`)

	c, err := Load(path)
	require.NoError(t, err)
	require.EqualError(t, c.Roles["alex"].KitErr(), "role alex: kit skills ghost: in none of kit_from (library)")

	_, err = LoadStrict(path)
	require.ErrorContains(t, err, "role alex: kit skills ghost: in none of kit_from (library)")
}

// What the file states wrongly is refused at load, as any key's error is.
func TestKitKeysAreChecked(t *testing.T) {
	for body, want := range map[string]string{
		"roles:\n  dispatcher: {}\n  alex: {kit: {skills: [review]}}\n":                       "role alex: kit: kit_from names no folder to take it from",
		"kit_from: [library]\nroles:\n  dispatcher: {}\n  alex: {kit: {skills: [../x]}}\n":    `role alex: kit.skills "../x": a plain name`,
		"kit_from: [library]\nkit_base: {rules: [a, a]}\nroles:\n  dispatcher: {}\n":          "kit_base.rules: a is listed twice",
		"kit_from: [library, library]\nroles:\n  dispatcher: {}\n":                            "kit_from: library is listed twice",
		"kit_from: [kits/x]\nroles:\n  dispatcher: {}\n":                                      "kit_from kits/x: ",
		"kit_from: ['']\nroles:\n  dispatcher: {}\n":                                          "kit_from: an empty folder",
		"kit_from: [library]\nroles:\n  dispatcher: {}\n  alex: {kit: {tools: [x]}}\n":        "",
		"kit_from: [library]\nroles:\n  dispatcher: {}\n  alex: {kit: {}}\n":                  "",
		"kit_from: [library]\nkit_base: {hooks: [recall]}\nroles:\n  dispatcher: {kit: {}}\n": "",
	} {
		_, err := LoadStrict(kitCrew(t, body))
		if want == "" {
			require.NoError(t, err, body)

			continue
		}

		require.ErrorContains(t, err, want, body)
	}
}

// An unknown key under kit: is a warning with its line, as anywhere in the file.
func TestAnUnknownKindIsAWarning(t *testing.T) {
	c, err := Load(kitCrew(t, "kit_from: [library]\nroles:\n  dispatcher: {}\n  alex: {kit: {tools: [x]}}\n"))
	require.NoError(t, err)
	require.Len(t, c.Warnings, 1)
	assert.Contains(t, c.Warnings[0], `unknown key "tools"`)
}

// A role placed on another node is that node's to resolve: its folders may be there only.
func TestAKitPlacedElsewhereIsNotResolvedHere(t *testing.T) {
	path := kitCrew(t, `home: alpha
nodes: {alpha: {}, beta: {}}
kit_from: [library]
roles:
  dispatcher: {}
  alex: {place: beta, kit: {skills: [ghost]}}
`)

	c, err := loadStrictFor(path, "alpha")
	require.NoError(t, err)
	assert.False(t, c.KitHere(c.Roles["alex"]))
	assert.NoError(t, c.Roles["alex"].KitErr())
}

func loadStrictFor(path, node string) (*Crew, error) {
	return load(path, true, func() (string, string) { return node, "" })
}

// A kit settings entry that sets a key the kit rule refuses: the crew still loads, the role says which entry and key
// (its start, kit show and doctor go by it), and the crew check of an edit refuses it. A crew whose kit sets only keys
// the rule takes, or a role without a kit, loads as before.
func TestARefusedKitSettingsKeyIsCheckedAtLoad(t *testing.T) {
	path := kitCrew(t, `kit_from: [library]
roles:
  dispatcher: {}
  alex:
    kit: {settings: [off]}
  sam:
    kit: {settings: [fine]}
`)
	dir := filepath.Dir(path)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "library", "settings"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "library", "settings", "off.json"), []byte(`{"disableAllHooks": true}`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "library", "settings", "fine.json"), []byte(`{"model": "opus"}`), 0o600))

	c, err := Load(path)
	require.NoError(t, err)
	require.EqualError(t, c.Roles["alex"].KitErr(), "role alex: kit settings off: sets disableAllHooks, which would switch "+
		"off zmina's hooks and status line")
	require.NoError(t, c.Roles["sam"].KitErr())
	require.NoError(t, c.Roles["dispatcher"].KitErr())

	_, err = LoadStrict(path)
	require.ErrorContains(t, err, "role alex: kit settings off: sets disableAllHooks")
}

// A Codex kit's agent file that sets a key the kit rule refuses, or a name other than its entry's, is checked at load
// as a settings key is: the role says which agent and key, and the crew check of an edit refuses it.
func TestARefusedCodexAgentKeyIsCheckedAtLoad(t *testing.T) {
	path := kitCrew(t, `kit_from: [library]
roles:
  dispatcher: {}
  pat:
    runtime: codex
    kit: {agents: [loose]}
  kim:
    runtime: codex
    kit: {agents: [renamed]}
  sam:
    runtime: codex
    kit: {agents: [fine]}
`)
	agents := filepath.Join(filepath.Dir(path), "library", "agents")
	require.NoError(t, os.MkdirAll(agents, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(agents, "loose.toml"), []byte("approval_policy = \"never\"\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(agents, "renamed.toml"), []byte("name = \"default\"\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(agents, "fine.toml"), []byte("name = \"fine\"\nmodel = \"gpt-5\"\n"), 0o600))

	c, err := Load(path)
	require.NoError(t, err)
	require.ErrorContains(t, c.Roles["pat"].KitErr(), "role pat: kit agents loose: "+filepath.Join(agents, "loose.toml")+
		" sets approval_policy, which a kit's agent file may not set")
	require.ErrorContains(t, c.Roles["kim"].KitErr(), "role kim: kit agents renamed: "+filepath.Join(agents, "renamed.toml")+
		" sets name default, which must be the entry's own, renamed")
	require.NoError(t, c.Roles["sam"].KitErr())

	_, err = LoadStrict(path)
	require.ErrorContains(t, err, "role kim: kit agents renamed: ")
}
