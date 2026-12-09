package shift

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/kit"
	"github.com/iamnikolie/zmina/internal/registry"
)

// kitLibrary is a kit_from folder holding two skills, two subagents, two rules, hooks, MCP servers and settings, some
// of them not well formed.
func kitLibrary(t *testing.T) string {
	t.Helper()

	lib := t.TempDir()

	for rel, text := range map[string]string{
		"skills/review/SKILL.md": "review", "skills/notes/SKILL.md": "notes",
		"agents/scout.md": "scout", "agents/critic.md": "critic",
		"rules/house.md": "\nHouse rule.\n\n", "rules/tests.md": "Test rule.\n",
		"hooks/recall.json": `{"hooks": {"SessionStart": [{"hooks": [{"type": "command", "command": "echo recall"}]}]}}`,
		"hooks/guard.json": `{"description": "a guard", "hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "echo guard"}]}],
			"SessionStart": [{"matcher": "startup", "hooks": [{"type": "command", "command": "echo guard-start"}]}]}}`,
		"hooks/empty.json":    `{"hooks": {}}`,
		"mcp/tracker.json":    `{"mcpServers": {"tracker": {"command": "tracker-mcp", "args": ["--quiet"]}}}`,
		"mcp/tracker2.json":   `{"mcpServers": {"tracker": {"command": "other"}}}`,
		"mcp/docs.json":       `{"mcpServers": {"docs": {"type": "http", "url": "https://docs.example.com/mcp"}}}`,
		"settings/quiet.json": `{"effortLevel": "high", "bashOutputMaxChars": 9000, "env": {"TZ": "UTC"}}`,
		"settings/bad.json":   `["not", "an", "object"]`,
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
    kit: {skills: [review], hooks: [empty]}
  lee:
    kit: {skills: [ghost]}
  max:
    kit: {mcp: [tracker, tracker2]}
  ned:
    kit: {settings: [bad]}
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

// A kit whose hooks, MCP server or settings file is not well formed, or a name no folder holds, refuses the start: no
// session, no kit dir. A role with no kit starts as before.
func TestAKitThatCannotBeAppliedRefusesTheStart(t *testing.T) {
	lib := kitLibrary(t)
	f, _ := nativeFixture(t, kitCrew(lib))

	require.ErrorContains(t, f.s.Up("pat"), "pat: not started: its kit could not be built: kit hooks empty: "+
		filepath.Join(lib, "hooks", "empty.json")+" names no hook")
	require.ErrorContains(t, f.s.Up("lee"), "lee: not started: role lee: kit skills ghost: in none of kit_from")
	require.ErrorContains(t, f.s.Up("max"), "max: not started: its kit could not be built: kit mcp tracker2: server "+
		"tracker is in kit mcp tracker too")
	require.ErrorContains(t, f.s.Up("ned"), "ned: not started: its kit could not be built: kit settings bad: "+
		filepath.Join(lib, "settings", "bad.json")+" is not a JSON object")

	for _, name := range []string{"pat", "lee", "max", "ned"} {
		assert.NotContains(t, f.tm.argv, name)
		assert.NoDirExists(t, f.s.Crew.Layout().Kit(name))
	}

	require.NoError(t, f.s.Up("kim"))
	assert.NotContains(t, f.tm.argv["kim"], "--setting-sources")
	assert.NotContains(t, settingsOf(t, f.tm.argv["kim"]), "skipDangerousModePermissionPrompt")
}

// A Codex role with a kit starts on it: its kit dir holds the thread config built from its Codex home (whose skills,
// enabled plugins and hooks it switches off), its profile (whose hooks its own follow) and the user's
// ~/.agents/skills, and its bridge is told of it (--kit-config) right after its profile; the rest of its bridge's line
// is as it was. A Codex kit naming MCP servers, not applied yet, refuses the start; a Codex role without a kit is not
// told of one.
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
	require.NoError(t, os.WriteFile(filepath.Join(cx, "review.config.toml"), []byte("model = \"gpt-5\"\n"+
		"[[hooks.SessionStart]]\n[[hooks.SessionStart.hooks]]\ntype = \"command\"\ncommand = \"profile-hook\"\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(cx, "hooks.json"),
		[]byte(`{"hooks": {"UserPromptSubmit": [{"hooks": [{"type": "command", "command": "picks"}]}]}}`), 0o600))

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
    kit: {agents: [scout], rules: [house], hooks: [recall]}
  lee:
    runtime: codex
    kit: {mcp: [tracker]}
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

	// Its kit hook comes after the profile's own SessionStart group and is trusted by its hash; the Codex home's
	// hooks.json hook is switched off.
	hooks := cfg["hooks"].(map[string]any)
	assert.Equal(t, []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": "echo recall"}}}},
		hooks["SessionStart"])
	state := hooks["state"].(map[string]any)
	assert.Contains(t, state, "/<session-flags>/config.toml:session_start:1:0")
	assert.Equal(t, map[string]any{"enabled": false}, state[filepath.Join(cx, "hooks.json")+":user_prompt_submit:0:0"])

	require.ErrorContains(t, f.s.Up("lee"), "lee: not started: its kit names mcp, which this zmina does not apply to a Codex role yet")
	assert.NotContains(t, f.tm.argv, "lee")
	assert.NoDirExists(t, f.s.Crew.Layout().Kit("lee"))

	require.NoError(t, f.s.Up("kim"))
	assert.NotContains(t, f.tm.argv["kim"], "--kit-config")
	assert.NoDirExists(t, f.s.Crew.Layout().Kit("kim"))
}

// gitIn runs git in dir, failing the test on an error, and gives its output.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()

	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=t@t", "-c", "user.name=t"}, args...)...).CombinedOutput()
	require.NoError(t, err, string(out))

	return string(out)
}

// A Codex role's kit skills are linked into the dir its session starts in, its own or a task's worktree, each a link to
// the skill in its kit dir, and its thread config leaves them on; their paths go into zmina's block of the repo's
// info/exclude, so git status of the worktree and of the main checkout stays clean. A skill dropped from the kit loses
// its link at the next start; the repo's own .agents/skills/<name> wins over the kit's skill of that name, untouched and
// logged. A Codex role without a kit, started in that repo, writes nothing in any dir or exclude file.
func TestACodexKitRoleGetsItsSkillsInTheDirItStartsIn(t *testing.T) {
	lib := kitLibrary(t)
	t.Setenv("HOME", t.TempDir())

	admin := filepath.Join(t.TempDir(), "admin")
	require.NoError(t, os.MkdirAll(filepath.Join(admin, "policy"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(admin, "policy", "SKILL.md"), []byte("x"), 0o600))

	was := codexAdminSkills
	codexAdminSkills = admin

	t.Cleanup(func() { codexAdminSkills = was })

	repo := t.TempDir()
	gitIn(t, repo, "init", "-q", "-b", "main")
	require.NoError(t, os.MkdirAll(filepath.Join(repo, ".agents", "skills", "notes"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(repo, ".agents", "skills", "notes", "SKILL.md"), []byte("own"), 0o600))
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-q", "-m", "a")

	wt := filepath.Join(t.TempDir(), "repo-T-1")
	gitIn(t, repo, "worktree", "add", "-q", "-b", "zmina/t-1", wt)

	exclude := filepath.Join(strings.TrimSpace(gitIn(t, repo, "rev-parse", "--path-format=absolute", "--git-common-dir")),
		"info", "exclude")
	before, _ := os.ReadFile(exclude)

	body := `namespace: /ns
claude: claude
kit_from: [` + lib + `]
roles:
  dispatcher:
    boot: read d and boot
  pat:
    runtime: codex
    dir: ` + repo + `
    kit: {skills: [review, notes], rules: [house]}
  kim:
    runtime: codex
    dir: ` + repo + `
`
	f, _ := nativeFixture(t, body)

	require.NoError(t, f.s.UpWith("kim", UpOptions{Dir: wt}))
	after, _ := os.ReadFile(exclude)
	assert.Equal(t, string(before), string(after), "a role without a kit writes no exclude line")
	assert.NoDirExists(t, filepath.Join(wt, ".agents", "skills", "review"))

	require.NoError(t, f.s.UpWith("pat", UpOptions{Dir: wt}))

	kitDir := f.s.Crew.Layout().Kit("pat")
	link, err := os.Readlink(filepath.Join(wt, ".agents", "skills", "review"))
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(kitDir, "skills", "review"), link)

	st, err := os.Lstat(filepath.Join(wt, ".agents", "skills", "notes"))
	require.NoError(t, err)
	assert.True(t, st.IsDir(), "the repo's own notes wins and is left as it is")
	assert.True(t, f.ev.has("pat", "kit-skill-kept"))

	raw, err := os.ReadFile(filepath.Join(kitDir, "codex-config.json"))
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"name": "policy"`, "the admin root's skills are switched off too")
	assert.NotContains(t, string(raw), `"name": "review"`, "the kit's own skill is left on")

	raw, err = os.ReadFile(exclude)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "\n/.agents/skills/review\n")
	assert.NotContains(t, string(raw), "/.agents/skills/notes")
	assert.Empty(t, gitIn(t, wt, "status", "--porcelain", "--untracked-files=all"), "the worktree stays clean")
	assert.Empty(t, gitIn(t, repo, "status", "--porcelain", "--untracked-files=all"), "the main checkout stays clean")

	// review dropped from the kit: its link goes at the next start.
	require.NoError(t, f.s.Down("pat", DownOptions{}))

	raw, err = os.ReadFile(f.s.Crew.Path)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f.s.Crew.Path, []byte(strings.Replace(string(raw), "skills: [review, notes]", "skills: [notes]", 1)), 0o600))
	f.s.Crew, err = crew.Load(f.s.Crew.Path)
	require.NoError(t, err)

	require.NoError(t, f.s.UpWith("pat", UpOptions{Dir: wt}))
	_, err = os.Lstat(filepath.Join(wt, ".agents", "skills", "review"))
	assert.ErrorIs(t, err, os.ErrNotExist)
	assert.True(t, f.ev.has("pat", "kit-skill-unlinked"))
	assert.FileExists(t, filepath.Join(wt, ".agents", "skills", "notes", "SKILL.md"))
	assert.Empty(t, gitIn(t, wt, "status", "--porcelain", "--untracked-files=all"))
}

// An Antigravity role's kit is built at its start: its session config holds the rules and the MCP servers as ACP's
// list, its bridge's command line points at it, and its skills are linked into the dir it starts in, their paths in
// the repo's info/exclude. A kit naming hooks or subagents, not applied to it, refuses the start and builds nothing.
func TestAnAntigravityKitRoleGetsItsSessionConfigAndSkills(t *testing.T) {
	lib := kitLibrary(t)

	repo := t.TempDir()
	gitIn(t, repo, "init", "-q", "-b", "main")
	gitIn(t, repo, "commit", "-q", "--allow-empty", "-m", "a")

	f, _ := nativeFixture(t, `namespace: /ns
claude: claude
kit_from: [`+lib+`]
roles:
  dispatcher:
    boot: read d and boot
  pat:
    runtime: antigravity
    dir: `+repo+`
    kit: {skills: [review], rules: [house], mcp: [tracker, docs]}
  lee:
    runtime: antigravity
    kit: {hooks: [recall], agents: [scout], skills: [notes]}
`)

	require.NoError(t, f.s.Up("pat"))

	dir := f.s.Crew.Layout().Kit("pat")
	assert.Subset(t, f.tm.argv["pat"], []string{"_agy", "--kit-config", filepath.Join(dir, "antigravity-config.json")})
	assert.Equal(t, []string{"antigravity-config.json", "rules.md", "skills"}, names(t, dir))

	raw, err := os.ReadFile(filepath.Join(dir, "antigravity-config.json"))
	require.NoError(t, err)
	assert.JSONEq(t, `{"rules": "House rule.\n", "mcpServers": [
		{"type": "http", "name": "docs", "url": "https://docs.example.com/mcp", "headers": []},
		{"name": "tracker", "command": "tracker-mcp", "args": ["--quiet"], "env": []}]}`, string(raw))

	link, err := os.Readlink(filepath.Join(repo, ".agents", "skills", "review"))
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, "skills", "review"), link)

	exclude, err := os.ReadFile(filepath.Join(repo, ".git", "info", "exclude"))
	require.NoError(t, err)
	assert.Contains(t, string(exclude), "\n/.agents/skills/review\n")
	assert.Empty(t, gitIn(t, repo, "status", "--porcelain", "--untracked-files=all"), "the checkout stays clean")

	require.ErrorContains(t, f.s.buildKit(f.s.Crew.Roles["lee"]), "its kit names agents, which this zmina does "+
		"not apply to an Antigravity role yet; a start without them is refused")
	assert.NoDirExists(t, f.s.Crew.Layout().Kit("lee"))
}

// An Antigravity role's kit hooks are built into agy's hooks file in its kit dir and copied to .agents/hooks.json of
// the dir it starts in (agy reads no link there), its path in info/exclude; at a start whose kit names no hooks zmina's
// copy goes, and a dir's own hooks file refuses a start with kit hooks and is left as it is.
func TestAnAntigravityKitRoleGetsItsHooksInItsDir(t *testing.T) {
	lib := kitLibrary(t)

	repo := t.TempDir()
	gitIn(t, repo, "init", "-q", "-b", "main")
	gitIn(t, repo, "commit", "-q", "--allow-empty", "-m", "a")

	defer func(old func() string) { hookBin = old }(hookBin)
	hookBin = func() string { return "/bin/zmina" }

	crewFile := func(kit string) string {
		return `namespace: /ns
claude: claude
kit_from: [` + lib + `]
roles:
  dispatcher:
    boot: read d and boot
  pat:
    runtime: antigravity
    dir: ` + repo + `
    kit: ` + kit + `
`
	}

	f, _ := nativeFixture(t, crewFile(`{hooks: [guard]}`))
	pat := f.s.Crew.Roles["pat"]
	require.NoError(t, f.s.buildKit(pat))
	require.NoError(t, f.s.placeKitHooks(pat, repo))

	dir := f.s.Crew.Layout().Kit("pat")
	built, err := os.ReadFile(filepath.Join(dir, "hooks.json"))
	require.NoError(t, err)

	placed := filepath.Join(repo, ".agents", "hooks.json")
	st, err := os.Lstat(placed)
	require.NoError(t, err)
	assert.True(t, st.Mode().IsRegular(), "a copy: agy does not read a linked hooks file")

	raw, err := os.ReadFile(placed)
	require.NoError(t, err)
	assert.Equal(t, string(built), string(raw))

	run := func(event string) string {
		return "'/bin/zmina' _agyhook --event " + event + " --kit '" + dir + "' --timeout 600 -- "
	}

	assert.JSONEq(t, `{"zmina-kit:pat": {
		"PreToolUse": [{"matcher": "run_command", "hooks": [{"type": "command", "timeout": 605,
			"command": "`+run("PreToolUse")+`'echo guard'"}]}],
		"SessionStart": [{"type": "command", "timeout": 605, "command": "`+run("SessionStart")+`'echo guard-start'"}]}}`,
		string(raw))

	exclude, err := os.ReadFile(filepath.Join(repo, ".git", "info", "exclude"))
	require.NoError(t, err)
	assert.Contains(t, string(exclude), "\n/.agents/hooks.json\n")
	assert.Empty(t, gitIn(t, repo, "status", "--porcelain", "--untracked-files=all"), "the checkout stays clean")

	f, _ = nativeFixture(t, crewFile(`{rules: [house]}`))
	pat = f.s.Crew.Roles["pat"]
	require.NoError(t, f.s.buildKit(pat))
	require.NoError(t, f.s.placeKitHooks(pat, repo))
	assert.NoFileExists(t, placed, "zmina's copy goes with the kit's hooks")
	assert.True(t, f.ev.has("pat", "kit-hooks-removed"))

	require.NoError(t, os.WriteFile(placed, []byte(`{"own": {"Stop": []}}`), 0o600))
	require.NoError(t, f.s.placeKitHooks(pat, repo), "a dir's own file is left to it")

	f, _ = nativeFixture(t, crewFile(`{hooks: [guard]}`))
	pat = f.s.Crew.Roles["pat"]
	require.NoError(t, f.s.buildKit(pat))
	require.ErrorContains(t, f.s.placeKitHooks(pat, repo), "is the dir's own hooks file")

	raw, err = os.ReadFile(placed)
	require.NoError(t, err)
	assert.JSONEq(t, `{"own": {"Stop": []}}`, string(raw))
}

// A Codex role whose kit is gone loses zmina's links of its old kit skills at its next start, and only those: a role
// without a kit starting in the same dir leaves another role's links where they are.
func TestACodexRoleThatLostItsKitLosesItsSkillLinks(t *testing.T) {
	lib := kitLibrary(t)
	dir := t.TempDir()

	f, _ := nativeFixture(t, `namespace: /ns
claude: claude
kit_from: [`+lib+`]
roles:
  dispatcher:
    boot: read d and boot
  pat:
    runtime: codex
    dir: `+dir+`
    kit: {skills: [review]}
  kim:
    runtime: codex
    dir: `+dir+`
`)

	link := filepath.Join(dir, ".agents", "skills", "review")

	require.NoError(t, f.s.Up("pat"))
	require.NoError(t, f.s.Up("kim"))

	target, err := os.Readlink(link)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(f.s.Crew.Layout().Kit("pat"), "skills", "review"), target,
		"a role without a kit leaves another role's links")
	require.NoError(t, f.s.Down("pat", DownOptions{}))

	raw, err := os.ReadFile(f.s.Crew.Path)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f.s.Crew.Path, []byte(strings.Replace(string(raw), "    kit: {skills: [review]}\n", "", 1)), 0o600))
	f.s.Crew, err = crew.Load(f.s.Crew.Path)
	require.NoError(t, err)

	require.NoError(t, f.s.Up("pat"))
	_, err = os.Lstat(link)
	assert.ErrorIs(t, err, os.ErrNotExist)
	assert.True(t, f.ev.has("pat", "kit-skill-unlinked"))
}

// A kit's hooks (kit_base's first), MCP servers and settings are applied: the hooks files joined event by event into
// the plugin's hooks/hooks.json, the servers into mcp.json passed with --mcp-config, the settings under zmina's own in
// its --settings, where zmina's hooks and status line tap stay and a key zmina sets is zmina's.
func TestAKitRoleGetsItsHooksServersAndSettings(t *testing.T) {
	lib := kitLibrary(t)
	f, _ := nativeFixture(t, `namespace: /ns
claude: claude
kit_from: [`+lib+`]
kit_base: {hooks: [recall]}
output_cap: {bash: 12k}
roles:
  dispatcher:
    boot: read d and boot
  alex:
    kit: {hooks: [guard], mcp: [tracker, docs], settings: [quiet]}
`)
	f.s.Self = "/opt/zmina"

	require.NoError(t, f.s.Up("alex"))

	kit := f.s.Crew.Layout().Kit("alex")
	assert.Equal(t, []string{".claude-plugin", "hooks", "mcp.json", "rules.md"}, names(t, kit))

	var hooks struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}

	raw, err := os.ReadFile(filepath.Join(kit, "hooks", "hooks.json"))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &hooks))
	require.Len(t, hooks.Hooks["SessionStart"], 2)
	assert.Equal(t, "echo recall", hooks.Hooks["SessionStart"][0].Hooks[0].Command, "kit_base's first")
	assert.Equal(t, "startup", hooks.Hooks["SessionStart"][1].Matcher)
	assert.Equal(t, "echo guard-start", hooks.Hooks["SessionStart"][1].Hooks[0].Command)
	require.Len(t, hooks.Hooks["PreToolUse"], 1)
	assert.Equal(t, "Bash", hooks.Hooks["PreToolUse"][0].Matcher)

	var mcp struct {
		MCPServers map[string]map[string]any `json:"mcpServers"`
	}

	raw, err = os.ReadFile(filepath.Join(kit, "mcp.json"))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &mcp))
	assert.Equal(t, []string{"docs", "tracker"}, slices.Sorted(maps.Keys(mcp.MCPServers)))
	assert.Equal(t, "tracker-mcp", mcp.MCPServers["tracker"]["command"])

	argv := f.tm.argv["alex"]
	i := slices.Index(argv, "--mcp-config")
	require.GreaterOrEqual(t, i, 0, "%q", argv)
	assert.Equal(t, filepath.Join(kit, "mcp.json"), argv[i+1])

	set := settingsOf(t, argv)
	assert.Equal(t, "high", set["effortLevel"], "the kit's settings are in")
	assert.Equal(t, map[string]any{"TZ": "UTC"}, set["env"])
	assert.EqualValues(t, 12000, set["bashOutputMaxChars"], "a key zmina sets is zmina's")
	assert.Equal(t, "accept", set["crossSessionInbound"])
	assert.Contains(t, set["hooks"], "SessionStart", "zmina's own hooks stay")
	assert.Contains(t, set["statusLine"].(map[string]any)["command"], "_limits-tap", "and its status line tap")

	r, err := f.s.Role("alex")
	require.NoError(t, err)
	assert.Equal(t, []KitClash{{Key: "bashOutputMaxChars", Fragment: "quiet"}}, f.s.KitSettingsClashes(r))
}

// A kit's env may set BASH_MAX_OUTPUT_LENGTH, Claude Code's own cap on a Bash result; under the crew's output_cap.bash
// a start leaves it out, as every key zmina sets is zmina's, and the clash is said. Without the cap it is the kit's.
func TestAKitCannotGoAroundTheOutputCap(t *testing.T) {
	lib := kitLibrary(t)
	require.NoError(t, os.WriteFile(filepath.Join(lib, "settings", "long.json"),
		[]byte(`{"env": {"TZ": "UTC", "BASH_MAX_OUTPUT_LENGTH": "500000"}}`), 0o600))

	f, _ := nativeFixture(t, `namespace: /ns
claude: claude
kit_from: [`+lib+`]
roles:
  dispatcher:
    boot: read d and boot
  alex:
    output_cap: {bash: 12k}
    kit: {settings: [long]}
  sam:
    kit: {settings: [long]}
`)
	f.s.Self = "/opt/zmina"

	require.NoError(t, f.s.Up("alex"))
	set := settingsOf(t, f.tm.argv["alex"])
	assert.Equal(t, map[string]any{"TZ": "UTC"}, set["env"])
	assert.EqualValues(t, 12000, set["bashOutputMaxChars"])

	r, err := f.s.Role("alex")
	require.NoError(t, err)
	assert.Equal(t, []KitClash{{Key: "env.BASH_MAX_OUTPUT_LENGTH", Fragment: "long", Over: "bashOutputMaxChars"}},
		f.s.KitSettingsClashes(r))

	require.NoError(t, f.s.Up("sam"))
	set = settingsOf(t, f.tm.argv["sam"])
	assert.Equal(t, map[string]any{"TZ": "UTC", "BASH_MAX_OUTPUT_LENGTH": "500000"}, set["env"])

	r, err = f.s.Role("sam")
	require.NoError(t, err)
	assert.Empty(t, f.s.KitSettingsClashes(r))
}

// A role whose lines are typed and has a kit reads no user settings: zmina's --settings carries the status line tap, so
// the owner's own status line still draws and the limits are still recorded.
func TestATypedKitRoleGetsTheStatusLineTap(t *testing.T) {
	f, _ := nativeFixture(t, kitCrew(kitLibrary(t)))
	f.s.Self = "/opt/zmina"
	f.s.Crew.Namespace = t.TempDir()
	writeSettings(t, f.s.Crew.Namespace, `{"statusLine":{"type":"command","command":"/ns/line.sh"}}`)

	require.NoError(t, f.s.Up("sam"))

	set := settingsOf(t, f.tm.argv["sam"])
	assert.Equal(t, map[string]any{"type": "command", "command": "'/opt/zmina' --crew '" + f.s.Crew.Path +
		"' _limits-tap -- '/ns/line.sh'"}, set["statusLine"])
	assert.NotContains(t, set, "hooks", "a typed role gets no hooks of zmina's")
}

// A start refused because a session of the role's name runs outside zmina builds no kit: what the kit dir held stays.
func TestAStartRefusedForASessionOutsideZminaBuildsNoKit(t *testing.T) {
	f, _ := nativeFixture(t, kitCrew(kitLibrary(t)))

	r, err := f.s.Role("alex")
	require.NoError(t, err)

	f.rg.outside[r.Session] = &registry.Session{PID: 77, Name: r.Session, Cwd: "/work"}

	require.ErrorContains(t, f.s.Up("alex"), "already runs outside zmina")
	assert.NoDirExists(t, f.s.Crew.Layout().Kit("alex"))
}

// A kit cannot switch zmina's hooks off: a kit settings entry that sets disableAllHooks refuses the start, whatever the
// role's delivery, and the settings a start of the role would carry hold zmina's hooks and status line tap and nothing
// of the refused entry. A kit whose settings the rule takes starts with them under zmina's own.
func TestAKitCannotSwitchOffZminasHooks(t *testing.T) {
	lib := kitLibrary(t)
	require.NoError(t, os.WriteFile(filepath.Join(lib, "settings", "off.json"),
		[]byte(`{"disableAllHooks": true, "effortLevel": "high"}`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(lib, "settings", "work.json"), []byte(`{"effortLevel": "high"}`), 0o600))

	f, _ := nativeFixture(t, `namespace: /ns
claude: claude
kit_from: [`+lib+`]
roles:
  dispatcher:
    boot: read d and boot
  alex:
    kit: {settings: [off]}
  sam:
    delivery: tmux
    kit: {settings: [off]}
  kim:
    kit: {settings: [work]}
`)
	f.s.Self = "/opt/zmina"

	for _, name := range []string{"alex", "sam"} {
		require.ErrorContains(t, f.s.Up(name), name+": not started: role "+name+": kit settings off: sets "+
			"disableAllHooks, which would switch off zmina's hooks and status line")
		assert.NotContains(t, f.tm.argv, name)

		r, err := f.s.Role(name)
		require.NoError(t, err)

		set, err := f.s.startSettings(r, "")
		require.Error(t, err, "a refused kit's settings are said")
		assert.NotContains(t, set, "disableAllHooks")
		assert.NotContains(t, set, "effortLevel", "nothing of a refused kit's settings")
		assert.Contains(t, set["statusLine"].(map[string]any)["command"], "_limits-tap")
	}

	var got map[string]any
	require.NoError(t, json.Unmarshal([]byte(f.s.roleSettingsIn("alex", "")), &got))
	assert.NotContains(t, got, "disableAllHooks")
	for _, event := range []string{"SessionStart", "Stop", "PermissionRequest", "StopFailure"} {
		assert.Contains(t, got["hooks"], event, "zmina's hooks stay")
	}

	require.NoError(t, f.s.Up("kim"))
	set := settingsOf(t, f.tm.argv["kim"])
	assert.Equal(t, "high", set["effortLevel"], "a kit's settings the rule takes are in")
	assert.NotContains(t, set, "disableAllHooks")
	assert.Contains(t, set["hooks"], "SessionStart")
}

// A Codex kit's agent file that sets a key the kit rule refuses, or another name than its entry's, refuses the start
// as a refused settings key does: no kit dir, no session.
func TestARefusedCodexAgentFileRefusesTheStart(t *testing.T) {
	lib := kitLibrary(t)
	require.NoError(t, os.WriteFile(filepath.Join(lib, "agents", "loose.toml"), []byte("approval_policy = \"never\"\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(lib, "agents", "renamed.toml"), []byte("name = \"worker\"\n"), 0o600))

	f, _ := nativeFixture(t, `namespace: /ns
claude: claude
kit_from: [`+lib+`]
roles:
  dispatcher:
    boot: read d and boot
  pat:
    runtime: codex
    kit: {agents: [loose]}
  kim:
    runtime: codex
    kit: {agents: [renamed]}
`)

	require.ErrorContains(t, f.s.Up("pat"), "pat: not started: role pat: kit agents loose: "+
		filepath.Join(lib, "agents", "loose.toml")+" sets approval_policy, which a kit's agent file may not set")
	require.ErrorContains(t, f.s.Up("kim"), "kim: not started: role kim: kit agents renamed: "+
		filepath.Join(lib, "agents", "renamed.toml")+" sets name worker, which must be the entry's own, renamed")

	for _, name := range []string{"pat", "kim"} {
		assert.NotContains(t, f.tm.argv, name)
		assert.NoDirExists(t, f.s.Crew.Layout().Kit(name))
	}
}

// The rule is held to the settings a start copies, not to an earlier read of the files: a fragment that reads clean at
// the start's check and with a refused key, or not at all, when its settings are copied refuses the start, which never
// runs without its kit's settings.
func TestAKitFragmentChangedAfterItsCheckRefusesTheStart(t *testing.T) {
	lib := kitLibrary(t)
	require.NoError(t, os.WriteFile(filepath.Join(lib, "settings", "work.json"), []byte(`{"effortLevel": "high"}`), 0o600))

	f, _ := nativeFixture(t, `namespace: /ns
claude: claude
kit_from: [`+lib+`]
roles:
  dispatcher:
    boot: read d and boot
  kim:
    kit: {settings: [work]}
`)
	f.s.Self = "/opt/zmina"

	read := kitSettings
	t.Cleanup(func() { kitSettings = read })
	kitSettings = func(kit.Kit) (map[string]any, error) {
		return map[string]any{"disableAllHooks": true, "effortLevel": "high"}, nil
	}

	require.ErrorContains(t, f.s.Up("kim"), "kim: not started: its kit settings changed since their check: sets "+
		"disableAllHooks")
	assert.NotContains(t, f.tm.argv, "kim")

	r, err := f.s.Role("kim")
	require.NoError(t, err)

	set, err := f.s.startSettings(r, "")
	require.Error(t, err)
	assert.NotContains(t, set, "disableAllHooks")
	assert.NotContains(t, set, "effortLevel", "nothing of the changed fragment")
	assert.Contains(t, set["hooks"], "SessionStart", "zmina's hooks stay")

	kitSettings = func(kit.Kit) (map[string]any, error) { return nil, errors.New("work.json: gone") }

	require.ErrorContains(t, f.s.Up("kim"), "kim: not started: its kit settings changed since their check: "+
		"work.json: gone")
	assert.NotContains(t, f.tm.argv, "kim")
}
