package kit

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// initOf is a session's init message listing these skills and subagents, the kit plugin loaded from dir and a built-in
// one, as Claude Code prints it on a stream-json run.
func initOf(dir string, skills, agents []string) Init {
	return Init{
		Version: "2.1.336",
		Skills:  skills,
		Agents:  agents,
		Plugins: []Plugin{
			{Name: PluginName, Path: dir, Source: "kit@inline"},
			{Name: "cc-plugin-verbs", Path: "builtin", Source: "cc-plugin-verbs@builtin"},
		},
	}
}

var probeWant = Expect{
	Dir:       "/crew/probe/kit",
	Skills:    []string{"review"},
	Agents:    []string{"scout"},
	Namespace: Held{Skills: []string{"fibery-cli", "review"}, Agents: []string{"scout", "helper"}},
}

// A session that lists its kit and Claude Code's own passes, the built-ins kept as seen.
func TestComparePassesTheKitAndTheBuiltins(t *testing.T) {
	problems, seen := Compare(initOf(probeWant.Dir, []string{"simplify", "kit:review", "cc-plugin-verbs:design"},
		[]string{"Explore", "kit:scout"}), probeWant)

	assert.Empty(t, problems)
	assert.Equal(t, Seen{Skills: []string{"simplify", "cc-plugin-verbs:design"}, Agents: []string{"Explore"},
		Plugins: []string{"cc-plugin-verbs"}}, seen)
}

// A namespace skill or subagent, another plugin and its skills, an MCP server the kit does not name, a kit entry the
// kit does not name and one it names that is not listed: each fails the probe, named.
func TestCompareFailsWhatTheKitDoesNotGive(t *testing.T) {
	got := initOf(probeWant.Dir, []string{"simplify", "fibery-cli", "kit:review", "kit:stray", "expo:eas-update"},
		[]string{"Explore", "helper"})
	got.Plugins = append(got.Plugins, Plugin{Name: "expo", Path: "/ns/plugins/cache/expo", Source: "expo@official"})
	got.MCPServers = []MCPServer{{Name: "claude.ai Drive", Status: "connected"}}

	problems, _ := Compare(got, probeWant)

	assert.Equal(t, []string{
		"plugin expo (expo@official, /ns/plugins/cache/expo): not the kit's",
		"skill fibery-cli: the namespace's own",
		"skill kit:stray: the kit does not name it",
		"skill expo:eas-update: from plugin expo, not the kit",
		"agent helper: the namespace's own",
		"agent kit:scout: the kit names it, the session does not list it",
		"MCP server claude.ai Drive: the kit names none",
	}, problems)
}

// The kit plugin loaded from another dir, or not at all, fails; a kit naming MCP servers allows them.
func TestCompareWantsTheKitFromItsDir(t *testing.T) {
	problems, _ := Compare(initOf("/elsewhere", []string{"kit:review"}, []string{"kit:scout"}), probeWant)
	assert.Contains(t, problems, "plugin kit (kit@inline, /elsewhere): not the kit's")
	assert.Contains(t, problems, "plugin kit: not loaded from /crew/probe/kit")

	want := probeWant
	want.MCP = true
	got := initOf(want.Dir, []string{"kit:review"}, []string{"kit:scout"})
	got.MCPServers = []MCPServer{{Name: "tracker"}}

	problems, _ = Compare(got, want)
	assert.Empty(t, problems)
}

// ReadStream takes the init message and the result out of a stream-json run; output with no init is an error.
func TestReadStreamFindsTheInitAndTheResult(t *testing.T) {
	raw := []byte(`not json
{"type":"system","subtype":"hook_started"}
{"type":"system","subtype":"init","claude_code_version":"2.1.336","skills":["kit:review"],"agents":["Explore"],` +
		`"plugins":[{"name":"kit","path":"/k","source":"kit@inline"}],"mcp_servers":[{"name":"x","status":"failed"}]}
{"type":"assistant","message":{}}
{"type":"result","subtype":"success","is_error":false,"result":"OK"}
`)

	got, turn, err := ReadStream(raw)
	require.NoError(t, err)
	assert.Equal(t, Init{Version: "2.1.336", Skills: []string{"kit:review"}, Agents: []string{"Explore"},
		Plugins: []Plugin{{Name: "kit", Path: "/k", Source: "kit@inline"}}, MCPServers: []MCPServer{{Name: "x", Status: "failed"}}}, got)
	assert.Equal(t, Turn{Seen: true, Subtype: "success", Result: "OK"}, turn)

	_, _, err = ReadStream([]byte(`{"type":"result","subtype":"error_during_execution","is_error":true}` + "\n"))
	require.EqualError(t, err, "no init message in its output")
}

// The namespace's own set is its skill folders (and the names their SKILL.md gives), its commands and its subagents
// (and their front-matter names); a folder that is not there holds nothing.
func TestReadNamespaceListsItsOwnSet(t *testing.T) {
	ns := t.TempDir()

	put(t, ns, "skills/fibery-cli/SKILL.md")
	require.NoError(t, os.WriteFile(filepath.Join(ns, "skills", "fibery-cli", "SKILL.md"),
		[]byte("---\nname: work-with-fibery\ndescription: x\n---\nbody\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(ns, "skills", "no-skill-file"), 0o700))
	put(t, ns, "commands/q.md")
	put(t, ns, "agents/helper.md")
	require.NoError(t, os.WriteFile(filepath.Join(ns, "agents", "named.md"), []byte("---\nname: \"reviewer\"\n---\n"), 0o600))

	held, err := ReadNamespace(ns)
	require.NoError(t, err)
	assert.Equal(t, Held{Skills: []string{"fibery-cli", "work-with-fibery", "q"}, Agents: []string{"helper", "named", "reviewer"}}, held)

	held, err = ReadNamespace(filepath.Join(ns, "gone"))
	require.NoError(t, err)
	assert.Equal(t, Held{}, held)
}

// A record reads back as saved; one that is not there is nil with no error.
func TestRecordReadsBackAsSaved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kits", "claude-2.1.336.probe.json")

	rec, err := ReadRecord(path)
	require.NoError(t, err)
	assert.Nil(t, rec)

	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	want := &Record{Engine: "claude", Release: "2.1.336", Roles: map[string]Probe{
		"alex": {At: at, OK: false, Problems: []string{"skill q: the namespace's own"}, Builtins: Seen{Skills: []string{"simplify"}}},
	}}
	require.NoError(t, want.Save(path))

	rec, err = ReadRecord(path)
	require.NoError(t, err)
	assert.Equal(t, want, rec)
}
