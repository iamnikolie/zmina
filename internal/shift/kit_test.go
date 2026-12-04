package shift

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// kitLibrary is a kit_from folder holding two skills, two subagents, two rules and a hook.
func kitLibrary(t *testing.T) string {
	t.Helper()

	lib := t.TempDir()

	for rel, text := range map[string]string{
		"skills/review/SKILL.md": "review", "skills/notes/SKILL.md": "notes",
		"agents/scout.md": "scout", "agents/critic.md": "critic",
		"rules/house.md": "\nHouse rule.\n\n", "rules/tests.md": "Test rule.\n", "hooks/recall.json": "{}",
	} {
		p := filepath.Join(lib, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, []byte(text), 0o600))
	}

	return lib
}

// kitCrew is a crew with kit roles taking their kits from lib.
func kitCrew(lib string) string {
	return `namespace: /ns
claude: claude
kit_from: [` + lib + `]
roles:
  dispatcher:
    boot: read d and boot
  alex:
    args: [--dangerously-skip-permissions]
    kit: {skills: [review], agents: [scout], rules: [house, tests]}
    instances: 2
  sam:
    delivery: tmux
    kit: {skills: [notes]}
  pat:
    kit: {skills: [review], hooks: [recall]}
  lee:
    kit: {skills: [ghost]}
  kim:
    args: [--dangerously-skip-permissions]
`
}

// names lists a folder's entries.
func names(t *testing.T, dir string) []string {
	t.Helper()

	es, err := os.ReadDir(dir)
	require.NoError(t, err)

	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}

	return out
}

// settingsOf decodes the --settings a command carries.
func settingsOf(t *testing.T, argv []string) map[string]any {
	t.Helper()

	i := slices.Index(argv, "--settings")
	require.GreaterOrEqual(t, i, 0, "a --settings in %q", argv)

	var set map[string]any
	require.NoError(t, json.Unmarshal([]byte(argv[i+1]), &set))

	return set
}

// A Claude role with a kit starts on it: its dir under kits/ is built with exactly the entries named (a plugin named
// kit, links to the skill folders that won, copies of the subagent files, the rules joined), and its command carries the kit's
// flags and zmina's --settings, which tells a role that bypasses permission prompts not to ask about that.
func TestAKitRoleStartsOnItsKit(t *testing.T) {
	lib := kitLibrary(t)
	f, _ := nativeFixture(t, kitCrew(lib))

	require.NoError(t, f.s.Up("alex"))

	kit := f.s.Crew.Layout().Kit("alex")
	argv := f.tm.argv["alex"]
	want := []string{"--setting-sources", "project,local", "--plugin-dir", kit, "--append-system-prompt-file",
		filepath.Join(kit, "rules.md"), "--strict-mcp-config", "--settings"}
	i := slices.Index(argv, "--setting-sources")
	require.GreaterOrEqual(t, i, 0, "%q", argv)
	assert.Equal(t, want, argv[i:i+len(want)])
	assert.Equal(t, "--dangerously-skip-permissions", argv[i-1], "the kit's flags follow the role's args")
	assert.NotContains(t, argv, "--mcp-config")

	set := settingsOf(t, argv)
	assert.Equal(t, true, set["skipDangerousModePermissionPrompt"])
	assert.Equal(t, "accept", set["crossSessionInbound"], "zmina's own settings are still there")

	assert.Equal(t, []string{".claude-plugin", "agents", "rules.md", "skills"}, names(t, kit))
	assert.Equal(t, []string{"plugin.json"}, names(t, filepath.Join(kit, ".claude-plugin")))
	assert.Equal(t, []string{"review"}, names(t, filepath.Join(kit, "skills")))
	assert.Equal(t, []string{"scout.md"}, names(t, filepath.Join(kit, "agents")))

	link, err := os.Readlink(filepath.Join(kit, "skills", "review"))
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(lib, "skills", "review"), link)

	// A subagent is a copy of its file: Claude Code skips a plugin's subagent file that is a link.
	st, err := os.Lstat(filepath.Join(kit, "agents", "scout.md"))
	require.NoError(t, err)
	assert.True(t, st.Mode().IsRegular())

	raw, err := os.ReadFile(filepath.Join(kit, "agents", "scout.md"))
	require.NoError(t, err)
	assert.Equal(t, "scout", string(raw))

	raw, err = os.ReadFile(filepath.Join(kit, "rules.md"))
	require.NoError(t, err)
	assert.Equal(t, "House rule.\n\nTest rule.\n", string(raw))

	raw, err = os.ReadFile(filepath.Join(kit, ".claude-plugin", "plugin.json"))
	require.NoError(t, err)

	var manifest map[string]any
	require.NoError(t, json.Unmarshal(raw, &manifest))
	assert.Equal(t, "kit", manifest["name"])

	// The flags a kit show prints are the ones the start carries.
	r, err := f.s.Role("alex")
	require.NoError(t, err)
	assert.Equal(t, r.ResolvedKit().Flags(kit), argv[i:i+len(want)-1])
}

// Each start builds the kit afresh: what the dir held before, a link a dropped entry left among it, goes.
func TestAKitIsBuiltAfreshAtEachStart(t *testing.T) {
	f, _ := nativeFixture(t, kitCrew(kitLibrary(t)))

	kit := f.s.Crew.Layout().Kit("alex")
	require.NoError(t, os.MkdirAll(filepath.Join(kit, "skills"), 0o700))
	require.NoError(t, os.Symlink("/gone", filepath.Join(kit, "skills", "dropped")))
	require.NoError(t, os.WriteFile(filepath.Join(kit, "stale.txt"), nil, 0o600))

	require.NoError(t, f.s.Up("alex"))
	assert.Equal(t, []string{"review"}, names(t, filepath.Join(kit, "skills")))
	assert.NoFileExists(t, filepath.Join(kit, "stale.txt"))
	assert.Equal(t, []string{"alex"}, names(t, f.s.Crew.Layout().Kits()), "no build dir is left beside it")
}

// An instance has a kit dir of its own; a role whose lines are typed still starts with zmina's --settings.
func TestAKitInstanceAndATypedRoleGetTheirKits(t *testing.T) {
	f, _ := nativeFixture(t, kitCrew(kitLibrary(t)))

	require.NoError(t, f.s.Up("alex#2"))
	kit := f.s.Crew.Layout().Kit("alex#2")
	assert.Contains(t, f.tm.argv["alex#2"], kit)
	assert.Equal(t, []string{"review"}, names(t, filepath.Join(kit, "skills")))

	require.NoError(t, f.s.Up("sam"))
	argv := f.tm.argv["sam"]
	assert.Contains(t, argv, f.s.Crew.Layout().Kit("sam"))
	assert.Equal(t, map[string]any{}, settingsOf(t, argv), "no prompt to skip: sam does not bypass")
	assert.Equal(t, []string{"notes"}, names(t, filepath.Join(f.s.Crew.Layout().Kit("sam"), "skills")))
}

// A kit naming what a start does not apply yet, or a name no folder holds, refuses the start: no session, no kit dir.
// A role with no kit starts as before.
func TestAKitThatCannotBeAppliedRefusesTheStart(t *testing.T) {
	f, _ := nativeFixture(t, kitCrew(kitLibrary(t)))

	require.ErrorContains(t, f.s.Up("pat"), "pat: not started: its kit names hooks, which this zmina does not apply yet")
	require.ErrorContains(t, f.s.Up("lee"), "lee: not started: role lee: kit skills ghost: in none of kit_from")

	for _, name := range []string{"pat", "lee"} {
		assert.NotContains(t, f.tm.argv, name)
		assert.NoDirExists(t, f.s.Crew.Layout().Kit(name))
	}

	require.NoError(t, f.s.Up("kim"))
	assert.NotContains(t, f.tm.argv["kim"], "--setting-sources")
	assert.NotContains(t, settingsOf(t, f.tm.argv["kim"]), "skipDangerousModePermissionPrompt")
}

// A Codex role with a kit starts on it: its kit dir holds the thread config built from its Codex home (whose skills and
// enabled plugins it switches off) and the user's ~/.agents/skills, and its bridge is told of it (--kit-config) right
// after its profile; the rest of its bridge's line is as it was. A Codex kit naming skills, not applied yet, refuses
// the start; a Codex role without a kit is not told of one.
func TestACodexKitRoleStartsOnItsThreadConfig(t *testing.T) {
	lib := kitLibrary(t)
	require.NoError(t, os.WriteFile(filepath.Join(lib, "agents", "scout.toml"), []byte("description = \"Scouts.\"\n"), 0o600))

	home := t.TempDir()
	t.Setenv("HOME", home)
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".agents", "skills", "atlas"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home, ".agents", "skills", "atlas", "SKILL.md"), []byte("x"), 0o600))

	cx := filepath.Join(t.TempDir(), "cx")
	require.NoError(t, os.MkdirAll(filepath.Join(cx, "skills", "notes"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(cx, "skills", "notes", "SKILL.md"), []byte("x"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(cx, "config.toml"), []byte("[plugins.\"docs@acme.market\"]\nenabled = true\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(cx, "review.config.toml"), []byte("model = \"gpt-5\"\n"), 0o600))

	f, _ := nativeFixture(t, `namespace: /ns
claude: claude
kit_from: [`+lib+`]
roles:
  dispatcher:
    boot: read d and boot
  pat:
    runtime: codex
    codex_home: `+cx+`
    profile: review
    model: gpt-5
    kit: {agents: [scout], rules: [house]}
  lee:
    runtime: codex
    kit: {skills: [review]}
  kim:
    runtime: codex
    codex_home: `+cx+`
    profile: review
`)

	require.NoError(t, f.s.Up("pat"))

	dir := f.s.Crew.Layout().Kit("pat")
	argv := f.tm.argv["pat"]
	i := slices.Index(argv, "--kit-config")
	require.GreaterOrEqual(t, i, 0, "%q", argv)
	assert.Equal(t, []string{"--profile", "review", "--kit-config", filepath.Join(dir, "codex-config.json")}, argv[i-2:i+2])

	pat := f.s.Crew.Roles["pat"]
	pat.Kit = nil
	assert.Equal(t, slices.Delete(slices.Clone(argv), i, i+2), f.s.Command(pat, ""), "the kit adds its flag and nothing else")

	assert.Equal(t, []string{"agents", "codex-config.json", "rules.md"}, names(t, dir))

	raw, err := os.ReadFile(filepath.Join(dir, "codex-config.json"))
	require.NoError(t, err)

	var cfg map[string]any
	require.NoError(t, json.Unmarshal(raw, &cfg))
	assert.Equal(t, []any{map[string]any{"name": "atlas", "enabled": false}, map[string]any{"name": "notes", "enabled": false}},
		cfg["skills"].(map[string]any)["config"])
	assert.Equal(t, map[string]any{"_default": map[string]any{"enabled": false}, "docs@acme.market": map[string]any{"enabled": false}},
		cfg["plugins"])
	assert.Equal(t, "House rule.", cfg["developer_instructions"])
	assert.Equal(t, map[string]any{"scout": map[string]any{"config_file": filepath.Join(dir, "agents", "scout.toml"), "description": "Scouts."}},
		cfg["agents"])

	require.ErrorContains(t, f.s.Up("lee"), "lee: not started: its kit names skills, which this zmina does not apply yet")
	assert.NotContains(t, f.tm.argv, "lee")
	assert.NoDirExists(t, f.s.Crew.Layout().Kit("lee"))

	require.NoError(t, f.s.Up("kim"))
	assert.NotContains(t, f.tm.argv["kim"], "--kit-config")
	assert.NoDirExists(t, f.s.Crew.Layout().Kit("kim"))
}
