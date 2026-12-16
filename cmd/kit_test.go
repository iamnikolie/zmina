package cmd

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
)

// assertExitCode says err is the exit with code a zmina command ends with.
func assertExitCode(t *testing.T, err error, code int) {
	t.Helper()

	var ee *cli.ExitError
	require.True(t, errors.As(err, &ee), "an exit, not %v", err)
	assert.Equal(t, code, ee.Code)
}

// kitTestCrew is a crew whose library/ folder and namespace hold a few entries, with roles after the dispatcher.
func kitTestCrew(t *testing.T, roles string) string {
	t.Helper()

	crewFile := testCrew(t, roles)
	dir := filepath.Dir(crewFile)

	for rel, text := range map[string]string{
		"library/skills/review/SKILL.md": "x", "library/rules/house.md": "x",
		"library/hooks/recall.json":     `{"hooks": {"SessionStart": [{"hooks": [{"type": "command", "command": "echo recall"}]}]}}`,
		"library/hooks/broken.json":     `{"SessionStart": []}`,
		"library/mcp/tracker.json":      `{"mcpServers": {"tracker": {"command": "tracker-mcp"}}}`,
		"library/settings/quiet.json":   `{"effortLevel": "high", "alwaysThinkingEnabled": true}`,
		"library/settings/loud.json":    `{"effortLevel": "low", "bashOutputMaxChars": 9000}`,
		"library/settings/plugins.json": `{"enabledPlugins": {"expo@official": true}}`,
		"library/settings/off.json":     `{"disableAllHooks": true, "env": {"CLAUDE_CONFIG_DIR": "/elsewhere"}}`,
		"ns/skills/review/SKILL.md":     "x", "ns/agents/scout.md": "x",
	} {
		p := filepath.Join(dir, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, []byte(text), 0o600))
	}

	return crewFile
}

const kitRoles = `  alex:
    kit: {skills: [review], agents: [scout], rules: [house], mcp: [tracker]}
  sam: {}
kit_from: [library, namespace]
kit_base: {hooks: [recall]}
`

// zmina kit show lists what each kind resolves to, from which folder, the clash, the dir and the start flags.
func TestKitShowListsTheKitAndItsFlags(t *testing.T) {
	crewFile := kitTestCrew(t, kitRoles)
	dir := filepath.Dir(crewFile)
	kitDir := filepath.Join(dir, "kits", "alex")

	out, _, err := zm(t, crewFile, "kit", "show", "alex")
	require.NoError(t, err)

	assert.Contains(t, out, "alex · kit from library ("+filepath.Join(dir, "library")+"), namespace ("+filepath.Join(dir, "ns")+")")
	assert.Regexp(t, `(?m)^skills\n +review +library \(also in namespace; the first wins\) +`+filepath.Join(dir, "library", "skills", "review")+`$`, out)
	assert.Regexp(t, `(?m)^agents\n +scout +namespace +`+filepath.Join(dir, "ns", "agents", "scout.md")+`$`, out)
	assert.Regexp(t, `(?m)^rules\n +house +library +`, out)
	assert.Regexp(t, `(?m)^hooks\n +recall +library +`, out)
	assert.Regexp(t, `(?m)^mcp\n +tracker +library +`, out)
	assert.Contains(t, out, "dir: "+kitDir+"\n")
	assert.Contains(t, out, "flags: --setting-sources project,local --plugin-dir "+kitDir+" --append-system-prompt-file "+
		filepath.Join(kitDir, "rules.md")+" --strict-mcp-config --mcp-config "+filepath.Join(kitDir, "mcp.json")+"\n")
	assert.Contains(t, out, "  and zmina's own --settings\n")
	assert.Contains(t, out, "applied: each start builds the dir afresh and passes these flags\n")

	raw, _, err := zm(t, crewFile, "kit", "show", "alex", "--json")
	require.NoError(t, err)

	var v struct {
		Kit     bool `json:"kit"`
		Entries []struct {
			Kind, Name, From string
		} `json:"entries"`
		Flags   []string `json:"flags"`
		Applied bool     `json:"applied"`
		Broken  string   `json:"broken"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &v))
	assert.True(t, v.Kit)
	assert.Len(t, v.Entries, 5)
	assert.Contains(t, v.Flags, "--strict-mcp-config")
	assert.True(t, v.Applied)
	assert.Empty(t, v.Broken)

	out, _, err = zm(t, crewFile, "kit", "show", "sam")
	require.NoError(t, err)
	assert.Contains(t, out, "sam has no kit")
}

// A name in no folder: kit show marks it and exits 1, doctor fails naming the role, the kind and the name, and a seat
// edit (the crew check) is refused.
func TestAnUnknownKitNameFailsDoctor(t *testing.T) {
	crewFile := kitTestCrew(t, `  alex:
    kit: {skills: [review, ghost]}
kit_from: [library]
`)

	out, _, err := zm(t, crewFile, "kit", "show", "alex")
	require.Error(t, err)
	assert.Regexp(t, `(?m)^ +ghost +missing +in no folder of kit_from$`, out)

	out, _, err = zm(t, crewFile, "doctor")
	require.Error(t, err)
	assert.Regexp(t, `fail +kit +role alex: kit skills ghost: in no folder of kit_from`, out)

	_, _, err = zm(t, crewFile, "seat", "set", "alex", "about=reviews")
	require.ErrorContains(t, err, "role alex: kit skills ghost: in none of kit_from (library)")
}

// doctor warns of a name two folders hold (the first gives it) and of a folder that is not there; a crew with no kit
// gets no kit line at all.
func TestDoctorWarnsOfAKitClash(t *testing.T) {
	out, _, _ := zm(t, kitTestCrew(t, strings.Replace(kitRoles, "[library, namespace]", "[library, namespace, gone]", 1)), "doctor")
	assert.Regexp(t, `warn +kit +role alex: kit skills review is in library and namespace; library gives it`, out)
	assert.Regexp(t, `warn +kit +kit_from gone: .*gone is not a directory`, out)

	out, _, _ = zm(t, testCrew(t, "  alex: {}\n"), "doctor")
	assert.NotRegexp(t, `(?m)^\S+ +kit `, out)
}

// A role of a crew over more nodes that names no place is home's: on another node kit show says it is placed there,
// never that it has an empty kit, in text and in JSON.
func TestKitShowNamesTheHomeOfARoleWithNoPlace(t *testing.T) {
	crewFile := kitTestCrew(t, `  alex:
    kit: {skills: [review]}
home: beta
nodes: {alpha: {}, beta: {}}
kit_from: [library]
`)

	c, err := crew.LoadFor(crewFile, "alpha")
	require.NoError(t, err)

	v := kitView(c, c.Roles["alex"], "alex")
	assert.Equal(t, "beta", v.Place)
	assert.Empty(t, v.Entries)

	var b strings.Builder
	writeKit(&b, v)
	assert.Contains(t, b.String(), "placed on beta: its kit is resolved there")
	assert.NotContains(t, b.String(), "an empty kit")

	raw, err := json.Marshal(v)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"place":"beta"`)
}

// kit probe with no role named takes every role with a kit, one placed on another node too, so it says why that one is
// not probed; with no kit resolved here it probes nothing and names where the kits are.
func TestKitProbeNamesARolePlacedElsewhere(t *testing.T) {
	crewFile := kitTestCrew(t, `  alex:
    kit: {skills: [review]}
  sam:
    place: [beta]
    kit: {skills: [review]}
home: alpha
nodes: {alpha: {}, beta: {}}
kit_from: [library]
`)

	c, err := crew.LoadFor(crewFile, "alpha")
	require.NoError(t, err)

	roles, err := probeRoles(c, nil)
	require.NoError(t, err)
	require.Len(t, roles, 2)
	assert.Equal(t, "", unprobable(c, roles[0]))
	assert.Equal(t, "it is placed on beta: its kit is probed there", unprobable(c, roles[1]))

	c, err = crew.LoadFor(crewFile, "beta")
	require.NoError(t, err)

	roles, err = probeRoles(c, nil)
	require.NoError(t, err)
	require.Len(t, roles, 2)
	assert.Equal(t, "it is placed on alpha: its kit is probed there", unprobable(c, roles[0]))
	assert.Equal(t, "", unprobable(c, roles[1]))

	only := kitTestCrew(t, `  alex:
    kit: {skills: [review]}
home: alpha
nodes: {alpha: {}, beta: {}}
kit_from: [library]
`)

	c, err = crew.LoadFor(only, "beta")
	require.NoError(t, err)

	_, err = probeRoles(c, nil)
	require.EqualError(t, err, "no role here has a kit: nothing to probe (alex is placed on alpha: its kit is probed there)")
}

// A dispatcher with a kit, seen from a node of the crew that holds no role, runs on its own nodes: kit show says it is
// placed there, never that it has an empty kit, in text and in JSON.
func TestKitShowNamesTheNodesOfADispatcherPlacedElsewhere(t *testing.T) {
	crewFile := kitTestCrew(t, `  lead:
    kit: {skills: [review]}
dispatcher: lead
home: alpha
nodes: {alpha: {}, beta: {}}
kit_from: [library]
`)

	c, err := crew.LoadFor(crewFile, "beta")
	require.NoError(t, err)

	v := kitView(c, c.Roles["lead"], "lead")
	assert.Equal(t, "alpha", v.Place)
	assert.Empty(t, v.Entries)

	var b strings.Builder
	writeKit(&b, v)
	assert.Contains(t, b.String(), "placed on alpha: its kit is resolved there")
	assert.NotContains(t, b.String(), "an empty kit")

	raw, err := json.Marshal(v)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"place":"alpha"`)
}

// A kit is applied: kit show says each start passes it, with the settings a role that bypasses permission prompts gets
// and the kit's settings under zmina's, and doctor passes it.
func TestKitShowSaysAKitIsApplied(t *testing.T) {
	crewFile := kitTestCrew(t, `  alex:
    args: [--dangerously-skip-permissions]
    kit: {skills: [review], agents: [scout], rules: [house], settings: [quiet]}
  sam:
    kit: {mcp: [tracker], hooks: [recall]}
kit_from: [library, namespace]
`)

	out, _, err := zm(t, crewFile, "kit", "show", "alex")
	require.NoError(t, err)
	assert.NotContains(t, out, "--mcp-config")
	assert.Contains(t, out, "  and zmina's own --settings, with skipDangerousModePermissionPrompt (the role bypasses "+
		"permission prompts), the kit's settings under it (zmina's keys win)\n")
	assert.Contains(t, out, "applied: each start builds the dir afresh and passes these flags\n")

	raw, _, err := zm(t, crewFile, "kit", "show", "alex", "--json")
	require.NoError(t, err)
	var v struct {
		Applied  bool `json:"applied"`
		Bypasses bool `json:"bypasses"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &v))
	assert.True(t, v.Applied)
	assert.True(t, v.Bypasses)

	out, _, err = zm(t, crewFile, "kit", "show", "sam")
	require.NoError(t, err)
	assert.Contains(t, out, "--mcp-config")
	assert.Contains(t, out, "applied: each start builds the dir afresh and passes these flags\n")

	out, _, _ = zm(t, crewFile, "doctor")
	assert.NotRegexp(t, `fail +kit `, out)
	assert.Regexp(t, `ok +kit +2 role\(s\) with a kit, every name found`, out)
}

// A hooks file that names no hook refuses the start: kit show says so and exits 1, doctor fails naming the role, the
// kind and the name. Two kit settings that set one key, and a kit setting zmina sets itself, are doctor warnings; the
// keys of the namespace's user settings a kit role no longer gets are listed, hooks among them.
func TestDoctorChecksAKitsHooksAndSettings(t *testing.T) {
	crewFile := kitTestCrew(t, `  alex:
    kit: {settings: [quiet, loud]}
  sam:
    kit: {hooks: [broken]}
kit_from: [library]
output_cap: {bash: 12k}
`)

	dir := filepath.Dir(crewFile)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ns", "settings.json"), []byte(`{"theme": "dark", "effortLevel": "medium", `+
		`"env": {"A": "1"}, "hooks": {}, "statusLine": {"type": "command", "command": "line"}}`), 0o600))

	out, _, err := zm(t, crewFile, "kit", "show", "sam")
	require.Error(t, err)
	assert.Contains(t, out, "not started: kit hooks broken: "+filepath.Join(dir, "library", "hooks", "broken.json")+" names no hook")

	out, _, err = zm(t, crewFile, "doctor")
	require.Error(t, err)
	assert.Regexp(t, `fail +kit +role sam: kit hooks broken: .* names no hook: .*: its start is refused`, out)
	assert.Regexp(t, `warn +kit +role alex: kit settings quiet, loud all set effortLevel; loud gives it \(the last in the kit\)`, out)
	assert.Regexp(t, `warn +kit +role alex: kit settings loud sets bashOutputMaxChars, which zmina sets itself: zmina's is the one it starts with`, out)
	assert.Regexp(t, `ok +kit +role\(s\) alex no longer get these keys of .*settings.json, as they start on their kit: env, hooks, theme \(`, out)
	assert.Regexp(t, `ok +kit +role\(s\) sam no longer get these keys of .*settings.json, as they start on their kit: effortLevel, env, hooks, theme \(`, out)
	assert.NotRegexp(t, `no longer get these keys .*statusLine`, out, "the tap keeps the owner's status line")
	assert.Regexp(t, `ok +kit +role\(s\) alex get these keys of .*settings.json with another value, their kit's or zmina's: effortLevel\n`, out)
	assert.NotRegexp(t, `role\(s\) sam get these keys`, out)
}

// A kit settings entry that sets enabledPlugins would load the namespace's plugins into the role: its start is refused,
// kit show says not started, doctor fails it naming the role and the entry.
func TestAKitSettingsEntryMayNotEnablePlugins(t *testing.T) {
	crewFile := kitTestCrew(t, `  alex:
    kit: {settings: [quiet, plugins]}
kit_from: [library]
`)

	out, _, err := zm(t, crewFile, "kit", "show", "alex")
	require.Error(t, err)
	assert.Contains(t, out, "not started: kit settings plugins: sets enabledPlugins")

	out, _, err = zm(t, crewFile, "doctor")
	require.Error(t, err)
	assert.Regexp(t, `fail +kit +role alex: kit settings plugins: sets enabledPlugins, which would load plugins of the namespace into a kit role: a kit names no plugin: its start is refused`, out)
}

// A kit settings entry that would switch zmina's hooks off, or redirect what zmina relies on, refuses the start: kit
// show says not started and exits 1, doctor fails it naming the role, the entry and each key; the crew still loads
// and its other roles are as they were.
func TestAKitSettingsEntryMayNotSwitchOffZminasHooks(t *testing.T) {
	crewFile := kitTestCrew(t, `  alex:
    kit: {settings: [quiet, off]}
  sam:
    kit: {settings: [quiet]}
kit_from: [library]
`)

	out, _, err := zm(t, crewFile, "kit", "show", "alex")
	require.Error(t, err)
	assert.Contains(t, out, "not started: kit settings off: sets disableAllHooks, which would switch off zmina's hooks and status line")

	out, _, err = zm(t, crewFile, "kit", "show", "sam")
	require.NoError(t, err, out)
	assert.Contains(t, out, "applied")

	out, _, err = zm(t, crewFile, "doctor")
	require.Error(t, err)
	assert.Regexp(t, `fail +kit +role alex: kit settings off: sets disableAllHooks, which would switch off zmina's hooks and status line: its start is refused`, out)
	assert.Regexp(t, `fail +kit +role alex: kit settings off: sets env.CLAUDE_CONFIG_DIR, which a kit's settings may not set \(only .*\): its start is refused`, out)
	assert.NotRegexp(t, `fail +kit +role sam`, out)
}

// A Claude role with a kit cannot pass in its args a flag zmina passes for the kit itself: the crew does not load.
func TestAKitRoleCannotPassTheKitFlagsInItsArgs(t *testing.T) {
	for _, arg := range []string{"--settings", "--setting-sources=user", "--plugin-dir", "--strict-mcp-config"} {
		crewFile := kitTestCrew(t, `  alex:
    args: [`+arg+`]
    kit: {skills: [review]}
kit_from: [library]
`)

		_, err := crew.Load(crewFile)
		flag, _, _ := strings.Cut(arg, "=")
		require.ErrorContains(t, err, "role alex: args pass "+flag+", which zmina passes itself for a role with a kit", arg)
	}
}

// A Codex role's kit takes Codex agent files (agents/<name>.toml) and goes to its bridge as a thread config: kit show
// names the file and says each start passes it, and that its skills are linked into the dir it starts in; a Codex kit
// naming MCP servers, or an agent file that is no TOML, is not applied: kit show exits 1, with --json too, and doctor
// fails, the start refused.
func TestKitShowOfACodexRole(t *testing.T) {
	crewFile := kitTestCrew(t, `  pat:
    runtime: codex
    kit: {skills: [review], agents: [critic], rules: [house]}
  lee:
    runtime: codex
    kit: {mcp: [tracker]}
  kim:
    runtime: codex
    kit: {agents: [broken]}
  max:
    runtime: codex
    kit: {agents: [loose]}
kit_from: [library]
`)
	dir := filepath.Dir(crewFile)
	p := filepath.Join(dir, "library", "agents", "critic.toml")
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
	require.NoError(t, os.WriteFile(p, []byte("description = \"Critique.\"\n"), 0o600))
	broken := filepath.Join(dir, "library", "agents", "broken.toml")
	require.NoError(t, os.WriteFile(broken, []byte("name = \n"), 0o600))
	loose := filepath.Join(dir, "library", "agents", "loose.toml")
	require.NoError(t, os.WriteFile(loose, []byte("name = \"default\"\napproval_policy = \"never\"\n"), 0o600))

	kitDir := filepath.Join(dir, "kits", "pat")

	out, _, err := zm(t, crewFile, "kit", "show", "pat")
	require.NoError(t, err)
	assert.Regexp(t, `(?m)^agents\n +critic +library +`+p+`$`, out)
	assert.Contains(t, out, "flags: --kit-config "+filepath.Join(kitDir, "codex-config.json")+"\n")
	assert.Contains(t, out, "  to its bridge, which lays that thread config over the profile's at each thread start and resume\n")
	assert.Contains(t, out, "skills: linked at each start into .agents/skills of the dir it starts in, their paths in the "+
		"repo's info/exclude\n")
	assert.Contains(t, out, "applied: each start builds the dir afresh and passes these flags\n")

	raw, _, err := zm(t, crewFile, "kit", "show", "pat", "--json")
	require.NoError(t, err)

	var v struct {
		Runtime string   `json:"runtime"`
		Flags   []string `json:"flags"`
		Applied bool     `json:"applied"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &v))
	assert.Equal(t, "codex", v.Runtime)
	assert.Equal(t, []string{"--kit-config", filepath.Join(kitDir, "codex-config.json")}, v.Flags)
	assert.True(t, v.Applied)

	out, _, err = zm(t, crewFile, "kit", "show", "lee")
	assert.Contains(t, out, "not started: this zmina does not apply kit mcp to a Codex role yet, and refuses to start it without them\n")
	assertExitCode(t, err, 1)

	raw, _, err = zm(t, crewFile, "kit", "show", "lee", "--json")
	assertExitCode(t, err, 1)
	require.NoError(t, json.Unmarshal([]byte(raw), &v))
	assert.False(t, v.Applied)

	// An agent file that is no TOML: kit show says so and exits 1, as a start refuses it.
	out, _, err = zm(t, crewFile, "kit", "show", "kim")
	assert.Contains(t, out, "not started: kit agents broken: "+broken+" is not a Codex agent file (TOML)")
	assertExitCode(t, err, 1)

	raw, _, err = zm(t, crewFile, "kit", "show", "kim", "--json")
	assertExitCode(t, err, 1)
	require.NoError(t, json.Unmarshal([]byte(raw), &v))
	assert.False(t, v.Applied)

	// An agent file that sets a key the rule refuses, or another name than its entry's: the same.
	out, _, err = zm(t, crewFile, "kit", "show", "max")
	assert.Contains(t, out, "kit agents loose: "+loose+" sets approval_policy, which a kit's agent file may not set")
	assert.Contains(t, out, "kit agents loose: "+loose+" sets name default, which must be the entry's own, loose")
	assertExitCode(t, err, 1)

	out, _, err = zm(t, crewFile, "doctor")
	require.Error(t, err)
	assert.Regexp(t, `fail +kit +role max: kit agents loose: .*loose.toml sets approval_policy, .*: its start is refused`, out)
	assert.Regexp(t, `fail +kit +role max: kit agents loose: .*loose.toml sets name default, .*: its start is refused`, out)
	assert.Regexp(t, `fail +kit +role lee: kit names mcp, which this zmina does not apply to a Codex role yet: its start is refused`, out)
	assert.Regexp(t, `fail +kit +role kim: kit agents broken: .*broken.toml is not a Codex agent file \(TOML\).*: its start is refused`, out)
	assert.NotRegexp(t, `fail +kit +role pat`, out)
}

// An Antigravity role's kit goes to its bridge as a session config: kit show names the file, says what the bridge does
// with it, that its skills are linked and its hooks copied into the dir it starts in, and that agy's own customizations
// stay; a kit naming settings, an MCP server agy acp cannot be given, are not applied: kit show exits 1 and doctor
// fails, the start refused.
func TestKitShowOfAnAntigravityRole(t *testing.T) {
	crewFile := kitTestCrew(t, `  pat:
    runtime: antigravity
    kit: {skills: [review], rules: [house], mcp: [tracker], hooks: [recall]}
  lee:
    runtime: antigravity
    kit: {hooks: [recall], settings: [quiet]}
  kim:
    runtime: antigravity
    kit: {mcp: [stream]}
kit_from: [library]
`)
	dir := filepath.Dir(crewFile)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "library", "mcp", "stream.json"),
		[]byte(`{"mcpServers": {"stream": {"type": "sse", "url": "https://stream.example"}}}`), 0o600))

	kitDir := filepath.Join(dir, "kits", "pat")

	out, _, err := zm(t, crewFile, "kit", "show", "pat")
	require.NoError(t, err)
	assert.Contains(t, out, "flags: --kit-config "+filepath.Join(kitDir, "antigravity-config.json")+"\n")
	assert.Contains(t, out, "  to its bridge, which appends its rules to the session's system prompt and opens the session "+
		"with its MCP servers, at each start and resume\n")
	assert.Contains(t, out, "skills: linked at each start into .agents/skills of the dir it starts in")
	assert.Contains(t, out, "hooks: translated into agy's ("+filepath.Join(kitDir, "hooks.json")+"), copied at each start "+
		"to .agents/hooks.json of the dir it starts in, each run through zmina's adapter\n")
	assert.Contains(t, out, "not switched off: agy's built-in skills and the user's own (~/.gemini/config) stay beside the kit's\n")
	assert.Contains(t, out, "applied: each start builds the dir afresh and passes these flags\n")

	raw, _, err := zm(t, crewFile, "kit", "show", "pat", "--json")
	require.NoError(t, err)

	var v struct {
		Runtime string   `json:"runtime"`
		Flags   []string `json:"flags"`
		Applied bool     `json:"applied"`
		Unbuilt []string `json:"unbuilt"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &v))
	assert.Equal(t, "antigravity", v.Runtime)
	assert.Equal(t, []string{"--kit-config", filepath.Join(kitDir, "antigravity-config.json")}, v.Flags)
	assert.True(t, v.Applied)

	out, _, err = zm(t, crewFile, "kit", "show", "lee")
	assert.Contains(t, out, "not started: this zmina does not apply kit settings to an Antigravity role yet, and refuses to "+
		"start it without them\n")
	assertExitCode(t, err, 1)

	raw, _, err = zm(t, crewFile, "kit", "show", "lee", "--json")
	assertExitCode(t, err, 1)
	require.NoError(t, json.Unmarshal([]byte(raw), &v))
	assert.Equal(t, []string{"settings"}, v.Unbuilt)
	assert.False(t, v.Applied)

	out, _, err = zm(t, crewFile, "kit", "show", "kim")
	assert.Contains(t, out, "not started: kit mcp server stream: type sse, which an Antigravity role is not given")
	assertExitCode(t, err, 1)

	out, _, err = zm(t, crewFile, "doctor")
	require.Error(t, err)
	assert.Regexp(t, `fail +kit +role lee: kit names settings, which this zmina does not apply to an Antigravity role yet: its start is refused`, out)
	assert.Regexp(t, `fail +kit +role kim: kit mcp server stream: type sse, .*: its start is refused`, out)
	assert.NotRegexp(t, `fail +kit +role pat`, out)
}

// doctor looks at the dir a Codex kit role starts in: a skill of its kit that the dir's own .agents/skills holds wins
// over the kit's, a warning naming it; two Codex kit roles that start in one dir take each other's skill links away, a
// warning naming both; a dir whose .agents/skills is a link fails the role whose kit has skills.
func TestDoctorLooksAtTheDirACodexKitRoleStartsIn(t *testing.T) {
	work := t.TempDir()
	crewFile := kitTestCrew(t, `  pat:
    runtime: codex
    dir: `+work+`
    kit: {skills: [review]}
  lee:
    runtime: codex
    dir: `+work+`
    kit: {rules: [house]}
kit_from: [library]
`)
	require.NoError(t, os.MkdirAll(filepath.Join(work, ".agents", "skills", "review"), 0o700))

	out, _, _ := zm(t, crewFile, "doctor")
	assert.Regexp(t, `warn +kit +role pat: `+regexp.QuoteMeta(filepath.Join(work, ".agents", "skills", "review"))+
		` is the dir's own, not zmina's link: it wins over the kit's skill review`, out)
	assert.Regexp(t, `warn +kit +roles (lee, pat|pat, lee) are Codex or Antigravity roles with a kit that start in one dir`, out)

	require.NoError(t, os.Remove(filepath.Join(work, ".agents", "skills", "review")))
	require.NoError(t, os.Symlink(filepath.Join(filepath.Dir(crewFile), "kits", "pat", "skills", "review"),
		filepath.Join(work, ".agents", "skills", "review")))

	out, _, _ = zm(t, crewFile, "doctor")
	assert.NotContains(t, out, "the dir's own", "zmina's own link is not the dir's")

	// .agents/skills a link out of the dir (to a global skills folder, say): pat's start is refused, doctor fails it.
	global := t.TempDir()
	require.NoError(t, os.RemoveAll(filepath.Join(work, ".agents", "skills")))
	require.NoError(t, os.Symlink(global, filepath.Join(work, ".agents", "skills")))

	out, _, _ = zm(t, crewFile, "doctor")
	assert.Regexp(t, `fail +kit +role pat: `+regexp.QuoteMeta(filepath.Join(work, ".agents", "skills"))+` is a link to `+
		regexp.QuoteMeta(global)+`, not a folder: .*: its start is refused`, out)
	assert.NotRegexp(t, `fail +kit +role lee`, out, "lee's kit has no skills")
	assert.NotContains(t, out, "every name found")
}

// A Codex role's kit applies its hooks, and its thread switches off the hooks its Codex home gives every thread: kit
// show lists their keys. A Codex home whose hooks.json does not read would leave them running: kit show says the role
// is not started and exits 1, and doctor fails it; so does a kit hook Codex would not run.
func TestKitShowOfACodexRoleWithHooks(t *testing.T) {
	crewFile := kitTestCrew(t, `  pat:
    runtime: codex
    codex_home: cx
    kit: {hooks: [recall]}
  lee:
    runtime: codex
    codex_home: bad
    kit: {rules: [house]}
  kim:
    runtime: codex
    codex_home: cx
    kit: {hooks: [tool]}
kit_from: [library]
`)
	dir := filepath.Dir(crewFile)

	for rel, text := range map[string]string{
		"cx/hooks.json":           `{"hooks": {"UserPromptSubmit": [{"hooks": [{"type": "command", "command": "picks"}]}]}}`,
		"bad/hooks.json":          `{"hooks": `,
		"library/hooks/tool.json": `{"hooks": {"PreToolUse": [{"hooks": [{"type": "mcp_tool", "server": "s", "tool": "t"}]}]}}`,
	} {
		p := filepath.Join(dir, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, []byte(text), 0o600))
	}

	cx, err := filepath.EvalSymlinks(filepath.Join(dir, "cx"))
	require.NoError(t, err)

	out, _, err := zm(t, crewFile, "kit", "show", "pat")
	require.NoError(t, err, out)
	assert.Regexp(t, `(?m)^hooks\n +recall +library +`, out)
	assert.Contains(t, out, cx+"/hooks.json:user_prompt_submit:0:0")
	assert.Contains(t, out, "applied: each start builds the dir afresh and passes these flags\n")

	out, _, err = zm(t, crewFile, "kit", "show", "lee")
	assert.Contains(t, out, "not started: codex hooks "+filepath.Join(dir, "bad", "hooks.json")+": not a hooks file")
	assertExitCode(t, err, 1)

	out, _, err = zm(t, crewFile, "doctor")
	require.Error(t, err)
	assert.Regexp(t, `fail +kit +role lee: codex hooks .*bad/hooks.json: not a hooks file.*: its start is refused`, out)
	assert.Regexp(t, `fail +kit +role kim: kit hooks tool: .*tool.json: PreToolUse: group 0 hook 0: a hook of type mcp_tool.*: its start is refused`, out)
	assert.NotRegexp(t, `fail +kit +role pat`, out)
}
