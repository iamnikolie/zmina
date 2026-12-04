package kit

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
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

	want := probeWant
	want.Baseline = &Seen{Skills: []string{"simplify"}, Agents: []string{"Explore"}}

	problems, _ := Compare(got, want)

	assert.Equal(t, []string{
		"plugin expo (expo@official, /ns/plugins/cache/expo): not the kit's",
		"skill fibery-cli: the namespace's own",
		"skill kit:stray: the kit does not name it",
		"skill expo:eas-update: from plugin expo, not the kit",
		"agent helper: the namespace's own",
		"agent kit:scout: the kit names it, the session does not list it",
		"MCP server claude.ai Drive: not the kit's",
	}, problems)
}

// The kit plugin loaded from another dir, or not at all, fails; a kit naming MCP servers allows them.
func TestCompareWantsTheKitFromItsDir(t *testing.T) {
	problems, _ := Compare(initOf("/elsewhere", []string{"kit:review"}, []string{"kit:scout"}), probeWant)
	assert.Contains(t, problems, "plugin kit (kit@inline, /elsewhere): not the kit's")
	assert.Contains(t, problems, "plugin kit: not loaded from /crew/probe/kit")

	want := probeWant
	want.MCPServers = []string{"tracker"}
	got := initOf(want.Dir, []string{"kit:review"}, []string{"kit:scout"})
	got.MCPServers = []MCPServer{{Name: "tracker"}, {Name: "drive"}}

	problems, _ = Compare(got, want)
	assert.Equal(t, []string{"MCP server drive: not the kit's"}, problems)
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

// The namespace's own set is its skill folders (and the names their SKILL.md gives), its subagents (and their
// front-matter names) and its commands; a folder that is not there holds nothing.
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
	assert.Equal(t, Held{Skills: []string{"fibery-cli", "work-with-fibery"}, Agents: []string{"helper", "named", "reviewer"},
		Commands: []string{"q"}}, held)

	held, err = ReadNamespace(filepath.Join(ns, "gone"))
	require.NoError(t, err)
	assert.Equal(t, Held{}, held)
}

// Subagents are found as Claude Code finds them: in subfolders at any depth, hidden ones too, through a link to a
// folder or a file, and with agents/ itself a link; a link back up is read once. A skill is only a folder right under
// skills/, so a SKILL.md deeper down names nothing.
func TestReadNamespaceFindsNestedSubagents(t *testing.T) {
	ns, elsewhere := t.TempDir(), t.TempDir()
	agent := func(dir, rel, name string) {
		t.Helper()
		p := filepath.Join(dir, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, []byte("---\nname: "+name+"\ndescription: x\n---\nbody\n"), 0o600))
	}

	agent(ns, "agents/nested/helper.md", "hidden-marker")
	agent(ns, "agents/a/b/deep.md", "deep-agent")
	agent(ns, "agents/.private/p.md", "private-agent")
	agent(ns, "agents/nested/notes.txt", "not-an-agent")
	agent(elsewhere, "shared/s.md", "linked-dir-agent")
	agent(elsewhere, "one.md", "linked-file-agent")
	require.NoError(t, os.Symlink(filepath.Join(elsewhere, "shared"), filepath.Join(ns, "agents", "shared")))
	require.NoError(t, os.Symlink(filepath.Join(elsewhere, "one.md"), filepath.Join(ns, "agents", "one.md")))
	require.NoError(t, os.Symlink(filepath.Join(ns, "agents"), filepath.Join(ns, "agents", "a", "loop")))
	require.NoError(t, os.Symlink(filepath.Join(ns, "gone"), filepath.Join(ns, "agents", "dangling")))
	agent(ns, "skills/group/inner/SKILL.md", "nested-skill")

	held, err := ReadNamespace(ns)
	require.NoError(t, err)
	assert.Empty(t, held.Skills)
	assert.ElementsMatch(t, []string{"p", "private-agent", "deep", "deep-agent", "helper", "hidden-marker", "one",
		"linked-file-agent", "s", "linked-dir-agent"}, held.Agents)

	linked := t.TempDir()
	require.NoError(t, os.Symlink(filepath.Join(ns, "agents"), filepath.Join(linked, "agents")))

	held, err = ReadNamespace(linked)
	require.NoError(t, err)
	assert.Contains(t, held.Agents, "hidden-marker")
}

// Commands are found as Claude Code finds them and named as it lists them: a .md file under commands/ at any depth,
// its folders joined by ':' (sub/deeper/x.md is sub:deeper:x), hidden ones too, through a link to a folder (named by
// the link) or a file; a link back up is read once. A folder a link beside it names too is listed by both paths, the
// link's first in the folder's order, as Claude Code may list either. A command's name is its path, whatever its front
// matter says.
func TestReadNamespaceFindsNestedCommands(t *testing.T) {
	ns, elsewhere := t.TempDir(), t.TempDir()

	for _, rel := range []string{"commands/top.md", "commands/sub/nested.md", "commands/sub/deeper/deep.md",
		"commands/.hid/h.md", "commands/.dot.md", "commands/a/x.y.md", "commands/notes.txt", "commands/z-real/marker.md"} {
		put(t, ns, rel)
	}

	require.NoError(t, os.WriteFile(filepath.Join(ns, "commands", "front.md"), []byte("---\nname: other\n---\n"), 0o600))
	put(t, elsewhere, "shared/s.md")
	put(t, elsewhere, "one.md")
	require.NoError(t, os.Symlink(filepath.Join(elsewhere, "shared"), filepath.Join(ns, "commands", "lnk")))
	require.NoError(t, os.Symlink(filepath.Join(elsewhere, "one.md"), filepath.Join(ns, "commands", "filelink.md")))
	require.NoError(t, os.Symlink(filepath.Join(ns, "commands"), filepath.Join(ns, "commands", "a", "loop")))
	require.NoError(t, os.Symlink(filepath.Join(ns, "commands", "z-real"), filepath.Join(ns, "commands", "a-alias")))

	held, err := ReadNamespace(ns)
	require.NoError(t, err)
	assert.Empty(t, held.Skills)
	assert.ElementsMatch(t, []string{"top", "sub:nested", "sub:deeper:deep", ".hid:h", ".dot", "a:x.y", "front", "lnk:s",
		"filelink", "a-alias:marker", "z-real:marker"}, held.Commands)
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

// A namespace entry with a built-in's name proves nothing leaked when the baseline lists the name too: it is a built-in,
// named as shadowed; a namespace entry the baseline does not list is a leak; with no baseline a shared name fails.
func TestCompareTellsABuiltinFromANamespaceEntryByTheBaseline(t *testing.T) {
	want := probeWant
	want.Namespace = Held{Skills: []string{"simplify", "fibery-cli"}, Agents: []string{"Explore"}}
	got := initOf(want.Dir, []string{"simplify", "kit:review"}, []string{"Explore", "kit:scout"})

	want.Baseline = &Seen{Skills: []string{"simplify"}, Agents: []string{"Explore"}}
	problems, seen := Compare(got, want)
	assert.Empty(t, problems)
	assert.Equal(t, []string{"skill:simplify", "agent:Explore"}, seen.Shadowed)
	assert.Equal(t, []string{"simplify"}, seen.Skills)

	got.Skills = append(got.Skills, "fibery-cli")
	problems, _ = Compare(got, want)
	assert.Equal(t, []string{"skill fibery-cli: the namespace's own"}, problems)

	want.Baseline = nil
	problems, _ = Compare(initOf(want.Dir, []string{"simplify", "kit:review"}, []string{"kit:scout"}), want)
	assert.Equal(t, []string{"skill simplify: the namespace's own (or a built-in of its name: no baseline to tell)"}, problems)
}

// A command of the namespace, nested ones too, fails the probe when the session lists it among its slash commands, the
// only place Claude Code lists it. Built-in commands, the skills listed there too (the kit's as kit:<name>, a nested
// namespace command of that name included), a command of the project's and a namespace command named as a built-in the
// baseline lists cause no failure; with no baseline that shared name fails.
func TestCompareFailsANamespaceCommand(t *testing.T) {
	want := probeWant
	want.Namespace = Held{Skills: []string{"fibery-cli"}, Commands: []string{"q", "sub:x", "compact", "kit:review",
		"simplify"}}
	want.Baseline = &Seen{Skills: []string{"simplify"}, Agents: []string{"Explore"}, Commands: []string{"compact", "init"}}

	got := initOf(want.Dir, []string{"simplify", "kit:review"}, []string{"Explore", "kit:scout"})
	got.SlashCommands = []string{"simplify", "kit:review", "compact", "init", "project-cmd"}

	problems, seen := Compare(got, want)
	assert.Empty(t, problems)
	assert.Equal(t, []string{"compact", "init", "project-cmd"}, seen.Commands)
	assert.Equal(t, []string{"command:simplify", "command:compact"}, seen.Shadowed)

	got.SlashCommands = append(got.SlashCommands, "q", "sub:x")
	problems, _ = Compare(got, want)
	assert.Equal(t, []string{"command q: the namespace's own", "command sub:x: the namespace's own"}, problems)

	want.Baseline = nil
	got.SlashCommands = []string{"simplify", "kit:review", "compact", "init"}
	problems, _ = Compare(got, want)
	assert.Equal(t, []string{
		"command simplify: the namespace's own (or a built-in of its name: no baseline to tell)",
		"command compact: the namespace's own (or a built-in of its name: no baseline to tell)",
	}, problems)
}

// Probes that end at once each keep their role's verdict: the record is read and written under its lock.
func TestUpdateRecordKeepsEveryConcurrentVerdict(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kits", "claude-2.1.336.probe.json")

	var wg sync.WaitGroup

	for i := range 24 {
		wg.Go(func() {
			assert.NoError(t, UpdateRecord(path, "claude", "2.1.336", fmt.Sprintf("r%d", i), Probe{OK: i%2 == 0}))
		})
	}

	wg.Wait()

	rec, err := ReadRecord(path)
	require.NoError(t, err)
	require.Len(t, rec.Roles, 24)
	assert.False(t, rec.Roles["r7"].OK, "a failed verdict is kept beside the passing ones")
	assert.True(t, rec.Roles["r8"].OK)
}
