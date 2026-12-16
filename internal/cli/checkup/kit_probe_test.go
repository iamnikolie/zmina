package checkup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/kit"
)

// probeClaude is a claude for the kit probe: logged in, release 2.1.336, and on -p a stream-json run whose init lists
// the kit plugin from the --plugin-dir it was given, its skill and subagent, the MCP server tracker, built-ins (the
// skill simplify and the command compact among the slash commands), and whatever the files leak, agentleak and
// cmdleak beside it add to the skills, the subagents and the slash commands (a namespace entry, for a probe that must
// fail). In a config dir
// named config (the probe's baseline) it lists the built-ins only and is not logged in, or prints nothing when the
// file nobaseline is beside it. It writes its cwd, CLAUDE_CONFIG_DIR and arguments to probe.args beside it (the run in
// the namespace, after the baseline's), and makes the empty project folder Claude Code makes in its config dir.
const probeClaude = `#!/bin/sh
here=$(dirname "$0")
if [ "$1" = auth ]; then echo '{"loggedIn": true}'; exit 0; fi
if [ "$1" = --version ]; then echo '2.1.336 (Claude Code)'; exit 0; fi
if [ "$1" = -p ]; then
  case $CLAUDE_CONFIG_DIR in */config)
    [ -e "$here/nobaseline" ] && exit 1
    echo '{"type":"system","subtype":"init","claude_code_version":"2.1.336","skills":["simplify"],"agents":["Explore"],"slash_commands":["simplify","compact"],"plugins":[],"mcp_servers":[]}'
    echo '{"type":"result","subtype":"success","is_error":true,"result":"Not logged in"}'
    exit 1;;
  esac
  printf '%s\n' "$(pwd -P)" "$CLAUDE_CONFIG_DIR" "$@" > "$here/probe.args"
  mkdir -p "$CLAUDE_CONFIG_DIR/projects/$(pwd -P | sed 's/[^A-Za-z0-9]/-/g')/memory"
  dir= prev=
  for a in "$@"; do [ "$prev" = --plugin-dir ] && dir=$a; prev=$a; done
  extra=$(cat "$here/leak" 2>/dev/null)
  agents=$(cat "$here/agentleak" 2>/dev/null)
  cmds=$(cat "$here/cmdleak" 2>/dev/null)
  printf '{"type":"system","subtype":"init","claude_code_version":"2.1.336","skills":["simplify","kit:review"%s],"agents":["Explore","kit:scout"%s],"slash_commands":["simplify","kit:review","compact"%s],"plugins":[{"name":"kit","path":"%s","source":"kit@inline"},{"name":"cc-plugin-verbs","path":"builtin","source":"cc-plugin-verbs@builtin"}],"mcp_servers":[{"name":"tracker","status":"failed"}]}\n' "$extra" "$agents" "$cmds" "$dir"
  echo '{"type":"result","subtype":"success","is_error":false,"result":"OK"}'
  exit 0
fi
echo '--name --resume --remote-control --model'
`

const probeTestRoles = `  alex:
    kit: {skills: [review], agents: [scout], rules: [house], mcp: [tracker], settings: [quiet]}
  sam:
    runtime: codex
    kit: {skills: [review]}
kit_from: [library, namespace]
`

// probeCrew is a kit crew whose claude is probeClaude.
func probeCrew(t *testing.T, roles string) string {
	t.Helper()

	crewFile := kitTestCrew(t, roles)
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(crewFile), "claude"), []byte(probeClaude), 0o700))

	return crewFile
}

// The probe passes on a session that lists the kit, its MCP server and the built-ins: one print-mode turn on haiku with
// the kit's flags and settings and no hooks, no session kept, in a temp dir of its own on the crew's namespace,
// recorded for the release; the role's own kit dir is not touched, nor is anything left in the namespace. A Codex role
// is named and not probed. doctor passes the crew on it.
func TestKitProbePassesAndIsRecorded(t *testing.T) {
	crewFile := probeCrew(t, probeTestRoles)
	dir := filepath.Dir(crewFile)

	out, _, err := zm(t, crewFile, "doctor")
	require.Error(t, err)
	assert.Regexp(t, `fail +kit +Claude Code 2\.1\.336: no kit probe on this release`, out)

	out, _, err = zm(t, crewFile, "kit", "probe")
	require.NoError(t, err, out)
	assert.Contains(t, out, "alex · Claude Code 2.1.336 · passed: kit skills review; subagents scout, 1 built-in skill(s) "+
		"and 1 subagent(s), nothing of the namespace\n")
	assert.Contains(t, out, "  recorded in "+filepath.Join(dir, "kits", "claude-2.1.336.probe.json")+"\n")
	assert.Contains(t, out, "sam · not probed: a Codex role: the probe runs Claude Code only\n")

	raw, err := os.ReadFile(filepath.Join(dir, "probe.args"))
	require.NoError(t, err)

	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	cwd, ns, argv := lines[0], lines[1], strings.Join(lines[2:], " ")

	assert.Equal(t, "work", filepath.Base(cwd))
	assert.Contains(t, cwd, "zmina-kit-probe-")
	assert.NoDirExists(t, filepath.Dir(cwd), "the temp dir goes with the probe")
	assert.Equal(t, filepath.Join(dir, "ns"), ns)
	assert.Contains(t, argv, "-p Reply with the single word OK. --output-format stream-json --verbose --model haiku "+
		"--no-session-persistence --setting-sources project,local --plugin-dir "+filepath.Join(filepath.Dir(cwd), "kit"))
	assert.Contains(t, argv, `"disableAllHooks":true`)
	assert.Contains(t, argv, `"effortLevel":"high"`, "the kit's settings go with the probe")
	assert.NoDirExists(t, filepath.Join(dir, "kits", "alex"), "the role's own kit dir is not the probe's")

	left, err := os.ReadDir(filepath.Join(dir, "ns", "projects"))
	require.NoError(t, err)
	assert.Empty(t, left, "the empty project folder of the probe's temp dir is taken away")

	rec, err := kit.ReadRecord(filepath.Join(dir, "kits", "claude-2.1.336.probe.json"))
	require.NoError(t, err)
	require.NotNil(t, rec)
	assert.Equal(t, "2.1.336", rec.Release)
	assert.True(t, rec.Roles["alex"].OK)
	assert.Equal(t, []string{"simplify"}, rec.Roles["alex"].Builtins.Skills)
	assert.Equal(t, []string{"compact"}, rec.Roles["alex"].Builtins.Commands)
	assert.NotContains(t, rec.Roles, "sam")

	out, _, _ = zm(t, crewFile, "doctor")
	assert.Regexp(t, `ok +kit +Claude Code 2\.1\.336: the kit probe passed for alex\n`, out)
	assert.NotRegexp(t, `fail +kit +Claude Code`, out)
}

// A session that lists a skill of the namespace fails the probe, named, exits 1 and is recorded: doctor fails the
// crew on that release, naming the role, until a probe passes.
func TestKitProbeFailsOnANamespaceSkill(t *testing.T) {
	crewFile := probeCrew(t, probeTestRoles)
	dir := filepath.Dir(crewFile)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "leak"), []byte(`,"review"`), 0o600))

	out, _, err := zm(t, crewFile, "kit", "probe", "alex")
	require.ErrorContains(t, err, "zmina kit probe: failed: alex")
	assert.Contains(t, out, "alex · Claude Code 2.1.336 · failed:\n  skill review: the namespace's own\n")

	raw, _, _ := zm(t, crewFile, "kit", "probe", "alex", "--json")

	var rows []struct {
		Role   string `json:"role"`
		Probed bool   `json:"probed"`
		Probe  struct {
			OK       bool     `json:"ok"`
			Problems []string `json:"problems"`
		} `json:"probe"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &rows))
	require.Len(t, rows, 1)
	assert.True(t, rows[0].Probed)
	assert.False(t, rows[0].Probe.OK)
	assert.Equal(t, []string{"skill review: the namespace's own"}, rows[0].Probe.Problems)

	out, _, err = zm(t, crewFile, "doctor")
	require.Error(t, err)
	assert.Regexp(t, `fail +kit +Claude Code 2\.1\.336: the kit probe of role alex failed .*: skill review: the namespace's own \(zmina kit probe alex\)`, out)

	require.NoError(t, os.Remove(filepath.Join(dir, "leak")))
	_, _, err = zm(t, crewFile, "kit", "probe", "alex")
	require.NoError(t, err)

	out, _, _ = zm(t, crewFile, "doctor")
	assert.NotRegexp(t, `fail +kit +Claude Code`, out)
}

// A subagent the namespace holds in a subfolder, under the name its front matter gives, is the namespace's own when a
// session lists it: Claude Code finds subagents at any depth, and the baseline does not list it, so it is no built-in.
// The probe fails, exits 1 and records the failure.
func TestKitProbeFailsOnANestedNamespaceSubagent(t *testing.T) {
	crewFile := probeCrew(t, probeTestRoles)
	dir := filepath.Dir(crewFile)
	nested := filepath.Join(dir, "ns", "agents", "nested")
	require.NoError(t, os.MkdirAll(nested, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(nested, "helper.md"),
		[]byte("---\nname: hidden-marker\ndescription: x\n---\nbody\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "agentleak"), []byte(`,"hidden-marker"`), 0o600))

	out, _, err := zm(t, crewFile, "kit", "probe", "alex")
	require.ErrorContains(t, err, "zmina kit probe: failed: alex")
	assert.Contains(t, out, "alex · Claude Code 2.1.336 · failed:\n  agent hidden-marker: the namespace's own\n")

	rec, err := kit.ReadRecord(filepath.Join(dir, "kits", "claude-2.1.336.probe.json"))
	require.NoError(t, err)
	require.NotNil(t, rec)

	got := rec.Roles["alex"]
	assert.False(t, got.OK)
	assert.True(t, got.Baseline)
	assert.Equal(t, []string{"agent hidden-marker: the namespace's own"}, got.Problems)
	assert.NotContains(t, got.Builtins.Agents, "hidden-marker")
}

// A command the namespace holds, at the top of commands/ or in a subfolder, is the namespace's own when a session lists
// it among its slash commands, under the name Claude Code gives it (sub/nested.md is sub:nested; a folder a link beside
// it names too, by its own path): the probe fails, exits 1 and records the failure. A namespace command named as a
// built-in command the baseline lists is Claude Code's own.
func TestKitProbeFailsOnANamespaceCommand(t *testing.T) {
	crewFile := probeCrew(t, probeTestRoles)
	dir := filepath.Dir(crewFile)

	for _, rel := range []string{"top.md", "sub/nested.md", "compact.md", "z-real/marker.md"} {
		p := filepath.Join(dir, "ns", "commands", rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, []byte("Say hi.\n"), 0o600))
	}

	// The link sorts first: the folder is still known by its own name, the one Claude Code lists.
	require.NoError(t, os.Symlink(filepath.Join(dir, "ns", "commands", "z-real"), filepath.Join(dir, "ns", "commands", "a-alias")))

	out, _, err := zm(t, crewFile, "kit", "probe", "alex")
	require.NoError(t, err, out)
	assert.Contains(t, out, "  built-in, though the namespace holds one of the name too: command:compact\n")

	require.NoError(t, os.WriteFile(filepath.Join(dir, "cmdleak"), []byte(`,"top","sub:nested","z-real:marker"`), 0o600))

	out, _, err = zm(t, crewFile, "kit", "probe", "alex")
	require.ErrorContains(t, err, "zmina kit probe: failed: alex")
	assert.Contains(t, out, "alex · Claude Code 2.1.336 · failed:\n  command top: the namespace's own\n"+
		"  command sub:nested: the namespace's own\n  command z-real:marker: the namespace's own\n")

	rec, err := kit.ReadRecord(filepath.Join(dir, "kits", "claude-2.1.336.probe.json"))
	require.NoError(t, err)
	require.NotNil(t, rec)

	got := rec.Roles["alex"]
	assert.False(t, got.OK)
	assert.True(t, got.Baseline)
	assert.Equal(t, []string{"command top: the namespace's own", "command sub:nested: the namespace's own",
		"command z-real:marker: the namespace's own"}, got.Problems)
	assert.Equal(t, []string{"command:compact"}, got.Builtins.Shadowed)
}

// A run that prints no init message comes to no verdict: nothing is recorded and the probe exits 1; a role named that
// cannot be probed exits 1 with why.
func TestKitProbeWithNoVerdictRecordsNothing(t *testing.T) {
	crewFile := probeCrew(t, probeTestRoles)
	dir := filepath.Dir(crewFile)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "claude"), []byte(`#!/bin/sh
if [ "$1" = --version ]; then echo '2.1.336 (Claude Code)'; exit 0; fi
echo 'Invalid API key' >&2
exit 1
`), 0o700))

	out, _, err := zm(t, crewFile, "kit", "probe", "alex")
	require.ErrorContains(t, err, "no verdict: alex")
	assert.Contains(t, out, "alex · Claude Code 2.1.336 · no verdict: claude -p: no init message in its output (exit status 1: Invalid API key)\n")
	assert.NoFileExists(t, filepath.Join(dir, "kits", "claude-2.1.336.probe.json"))

	out, _, err = zm(t, crewFile, "kit", "probe", "sam")
	require.ErrorContains(t, err, "nothing was probed")
	assert.Contains(t, out, "sam · not probed: a Codex role")
}

// A namespace skill named as a built-in is no leak when the baseline, a session in an empty config dir, lists the name
// too: the probe passes and names it. With no baseline nothing tells the two apart, and the probe fails on it.
func TestKitProbeTellsABuiltinFromANamespaceSkillOfItsName(t *testing.T) {
	crewFile := probeCrew(t, probeTestRoles)
	dir := filepath.Dir(crewFile)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "ns", "skills", "simplify"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ns", "skills", "simplify", "SKILL.md"), []byte("x"), 0o600))

	out, _, err := zm(t, crewFile, "kit", "probe", "alex")
	require.NoError(t, err, out)
	assert.Contains(t, out, "alex · Claude Code 2.1.336 · passed:")
	assert.Contains(t, out, "  built-in, though the namespace holds one of the name too: skill:simplify\n")

	require.NoError(t, os.WriteFile(filepath.Join(dir, "nobaseline"), nil, 0o600))

	out, _, err = zm(t, crewFile, "kit", "probe", "alex")
	require.ErrorContains(t, err, "failed: alex")
	assert.Contains(t, out, "  skill simplify: the namespace's own (or a built-in of its name: no baseline to tell)\n")
}
