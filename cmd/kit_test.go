package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/crew"
)

// kitTestCrew is a crew whose library/ folder and namespace hold a few entries, with roles after the dispatcher.
func kitTestCrew(t *testing.T, roles string) string {
	t.Helper()

	crewFile := testCrew(t, roles)
	dir := filepath.Dir(crewFile)

	for _, rel := range []string{"library/skills/review/SKILL.md", "library/rules/house.md", "library/hooks/recall.json",
		"library/mcp/tracker.json", "ns/skills/review/SKILL.md", "ns/agents/scout.md"} {
		p := filepath.Join(dir, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, []byte("x"), 0o600))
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
	assert.Contains(t, out, "not started: this zmina does not apply kit hooks, mcp yet, and refuses to start the role without them\n")

	raw, _, err := zm(t, crewFile, "kit", "show", "alex", "--json")
	require.NoError(t, err)

	var v struct {
		Kit     bool `json:"kit"`
		Entries []struct {
			Kind, Name, From string
		} `json:"entries"`
		Flags   []string `json:"flags"`
		Applied bool     `json:"applied"`
		Unbuilt []string `json:"unbuilt"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &v))
	assert.True(t, v.Kit)
	assert.Len(t, v.Entries, 5)
	assert.Contains(t, v.Flags, "--strict-mcp-config")
	assert.False(t, v.Applied)
	assert.Equal(t, []string{"hooks", "mcp"}, v.Unbuilt)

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

// A kit of skills, subagents and rules is applied: kit show says each start passes it, with the settings a role that
// bypasses permission prompts gets, and doctor passes it; a kit naming hooks or an MCP server fails doctor, its start
// refused.
func TestKitShowSaysAKitOfSkillsAgentsAndRulesIsApplied(t *testing.T) {
	crewFile := kitTestCrew(t, `  alex:
    args: [--dangerously-skip-permissions]
    kit: {skills: [review], agents: [scout], rules: [house]}
  sam:
    kit: {mcp: [tracker]}
kit_from: [library, namespace]
`)

	out, _, err := zm(t, crewFile, "kit", "show", "alex")
	require.NoError(t, err)
	assert.NotContains(t, out, "--mcp-config")
	assert.Contains(t, out, "  and zmina's own --settings, with skipDangerousModePermissionPrompt (the role bypasses permission prompts)\n")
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

	out, _, _ = zm(t, crewFile, "doctor")
	assert.Regexp(t, `fail +kit +role sam: kit names mcp, which this zmina does not apply yet: its start is refused`, out)
	assert.NotRegexp(t, `fail +kit +role alex`, out)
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
// names the file and says each start passes it; a Codex kit naming skills fails doctor, its start refused.
func TestKitShowOfACodexRole(t *testing.T) {
	crewFile := kitTestCrew(t, `  pat:
    runtime: codex
    kit: {agents: [critic], rules: [house]}
  lee:
    runtime: codex
    kit: {skills: [review]}
kit_from: [library]
`)
	dir := filepath.Dir(crewFile)
	p := filepath.Join(dir, "library", "agents", "critic.toml")
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
	require.NoError(t, os.WriteFile(p, []byte("description = \"Critique.\"\n"), 0o600))

	kitDir := filepath.Join(dir, "kits", "pat")

	out, _, err := zm(t, crewFile, "kit", "show", "pat")
	require.NoError(t, err)
	assert.Regexp(t, `(?m)^agents\n +critic +library +`+p+`$`, out)
	assert.Contains(t, out, "flags: --kit-config "+filepath.Join(kitDir, "codex-config.json")+"\n")
	assert.Contains(t, out, "  to its bridge, which lays that thread config over the profile's at each thread start and resume\n")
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

	out, _, _ = zm(t, crewFile, "kit", "show", "lee")
	assert.Contains(t, out, "not started: this zmina does not apply kit skills yet, and refuses to start the role without them\n")

	out, _, _ = zm(t, crewFile, "doctor")
	assert.Regexp(t, `fail +kit +role lee: kit names skills, which this zmina does not apply yet: its start is refused`, out)
	assert.NotRegexp(t, `fail +kit +role pat`, out)
}
