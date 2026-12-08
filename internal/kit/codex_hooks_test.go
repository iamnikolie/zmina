package kit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The hash zmina trusts a kit hook by is the one Codex computes: each value below is what hooks/list of Codex 0.174.0
// (the release live crews run) gave as currentHash for that hook in a thread's config. Codex fills in the default
// timeout, caps SessionEnd's at 3s, drops UserPromptSubmit's and Stop's matcher, drops an additionalContextLimit at its
// default or on an event that gives no context, and escapes only what JSON must.
func TestCodexHookHashIsCodexs(t *testing.T) {
	for _, c := range []struct {
		event, matcher, handler, want string
	}{
		{"SessionStart", "", `{"type": "command", "command": "/opt/acme/kit/hooks/guard.sh"}`,
			"sha256:3a89dbef4273bdcc0fc57d146e0f97dfa1fbf811439cebe19edec23b355ef49c"},
		{"SessionStart", "startup|resume", `{"type": "command", "command": "guard --start", "timeout": 30, "statusMessage": "Guarding"}`,
			"sha256:6bf127c6d0fdcff1c46e992a613aee67cd9c47a7ab7e446ef14f0c2f2f7b02ce"},
		{"SessionStart", "startup|resume", `{"type": "command", "command": "guard --second", "additionalContextLimit": 2500}`,
			"sha256:f54e620ce66a30ded4bef4ee31868e1a796b49263280f8a6ea8e5869cabf5c02"},
		{"UserPromptSubmit", "ignored", `{"type": "command", "command": "echo \"hi\"\ttab \\ back", "additionalContextLimit": 100}`,
			"sha256:017019e7538cc4e23f16f09736faf859e661ca6f256c5de07be3d1da2cdd55f3"},
		{"SessionEnd", "", `{"type": "command", "command": "bye", "timeout": 10}`,
			"sha256:544916fb302c3c2473535a6dfc740f276eeb7a7437e35c84c61507452b249b67"},
		{"SessionEnd", "", `{"type": "command", "command": "bye2"}`,
			"sha256:758dbc0afae9f4611ffcad7f5b39696e9a623e0ce59958b6795087cbe7ba3541"},
		{"PreToolUse", "Bash", `{"type": "command", "command": "check", "onFailure": "block", "timeout": 0}`,
			"sha256:2a9276e27d9464c0986258cd7a75d0df7298030e47784a2a20e8cebd986b602f"},
		{"Stop", "", `{"type": "command", "command": "ünïcode <&> \u0001", "async": true, "onFailure": "continue", "additionalContextLimit": 50}`,
			"sha256:7db556570740e989043f3b874834e68cc4ac7e0a2109261f9ba11e561c985f0f"},
	} {
		var h map[string]any
		require.NoError(t, json.Unmarshal([]byte(c.handler), &h))

		var matcher any
		if c.matcher != "" {
			matcher = c.matcher
		}

		got, err := CodexHookHash(c.event, matcher, h)
		require.NoError(t, err, c.handler)
		assert.Equal(t, c.want, got, c.handler)
	}
}

// A hook Codex would leave out, or one zmina cannot hash as Codex would, is refused rather than started untrusted.
func TestCodexHookHashRefusesWhatCodexWouldNotRun(t *testing.T) {
	for _, c := range []struct{ event, handler, want string }{
		{"SessionStart", `{"type": "mcp_tool", "server": "s", "tool": "t"}`, "command hooks only"},
		{"SessionStart", `{"command": "x"}`, "command hooks only"},
		{"SessionStart", `{"type": "command", "command": "  "}`, "no command"},
		{"SessionStart", `{"type": "command", "command": "x", "timeout": 1.5}`, "timeout is not a whole number"},
		{"SessionStart", `{"type": "command", "command": "x", "timeout": -1}`, "timeout is not a whole number"},
		{"SessionStart", `{"type": "command", "command": "x", "async": "yes"}`, "async is not true or false"},
		{"SessionStart", `{"type": "command", "command": "x", "onFailure": "retry"}`, "onFailure retry"},
		{"SessionEnd", `{"type": "command", "command": "x", "onFailure": "block"}`, "onFailure block"},
		{"PreModelRequest", `{"type": "command", "command": "x", "onFailure": "block"}`, "onFailure block"},
		{"PostModelRequest", `{"type": "command", "command": "x", "onFailure": "block"}`, "onFailure block"},
		{"Stop", `{"type": "command", "command": "x", "async": true, "onFailure": "block"}`, "onFailure block"},
	} {
		var h map[string]any
		require.NoError(t, json.Unmarshal([]byte(c.handler), &h))

		_, err := CodexHookHash(c.event, nil, h)
		assert.ErrorContains(t, err, c.want, c.handler)
	}
}

// A Codex kit's hooks go into its thread config under hooks, event by event in the kit's order (kit_base's first),
// each trusted by its hash under the key Codex gives it in the session flags, counted after the groups the role's
// profile gives that event; every hook of the Codex home's hooks.json and config.toml is switched off by its key.
func TestBuildCodexTrustsItsHooksAndSwitchesOffTheHomes(t *testing.T) {
	lib := t.TempDir()
	write(t, lib, "hooks/guard.json", `{"hooks": {"SessionStart": [{"hooks": [{"type": "command", "command": "/opt/acme/kit/hooks/guard.sh"}]}]}}`)
	write(t, lib, "hooks/lint.json", `{"hooks": {
		"PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "check", "onFailure": "block", "timeout": 0}]}],
		"SessionStart": [{"matcher": "startup|resume", "hooks": [
			{"type": "command", "command": "guard --start", "timeout": 30, "statusMessage": "Guarding"},
			{"type": "command", "command": "guard --second", "additionalContextLimit": 2500}]}]}}`)

	k := ResolveCodex([]Root{{As: "lib", Dir: lib}}, Names{Hooks: []string{"guard", "lint"}})
	require.Empty(t, k.Missing)
	assert.Empty(t, k.Unbuilt(), "a Codex kit applies its hooks")
	require.NoError(t, k.Check())

	dir := filepath.Join(t.TempDir(), "pat")
	h := CodexHome{
		Hooks:   []string{"/home/alex/.codex/hooks.json:user_prompt_submit:0:0", "/home/alex/.codex/config.toml:stop:0:0"},
		Profile: map[string]int{"PreToolUse": 2},
	}
	require.NoError(t, BuildCodex(dir, k, h))

	raw, err := os.ReadFile(filepath.Join(dir, CodexFile))
	require.NoError(t, err)

	var cfg map[string]any
	require.NoError(t, json.Unmarshal(raw, &cfg))
	assert.JSONEq(t, `{
		"SessionStart": [
			{"hooks": [{"type": "command", "command": "/opt/acme/kit/hooks/guard.sh"}]},
			{"matcher": "startup|resume", "hooks": [
				{"type": "command", "command": "guard --start", "timeout": 30, "statusMessage": "Guarding"},
				{"type": "command", "command": "guard --second", "additionalContextLimit": 2500}]}],
		"PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "check", "onFailure": "block", "timeout": 0}]}],
		"state": {
			"/<session-flags>/config.toml:session_start:0:0": {"trusted_hash": "sha256:3a89dbef4273bdcc0fc57d146e0f97dfa1fbf811439cebe19edec23b355ef49c", "enabled": true},
			"/<session-flags>/config.toml:session_start:1:0": {"trusted_hash": "sha256:6bf127c6d0fdcff1c46e992a613aee67cd9c47a7ab7e446ef14f0c2f2f7b02ce", "enabled": true},
			"/<session-flags>/config.toml:session_start:1:1": {"trusted_hash": "sha256:f54e620ce66a30ded4bef4ee31868e1a796b49263280f8a6ea8e5869cabf5c02", "enabled": true},
			"/<session-flags>/config.toml:pre_tool_use:2:0": {"trusted_hash": "sha256:2a9276e27d9464c0986258cd7a75d0df7298030e47784a2a20e8cebd986b602f", "enabled": true},
			"/home/alex/.codex/hooks.json:user_prompt_submit:0:0": {"enabled": false},
			"/home/alex/.codex/config.toml:stop:0:0": {"enabled": false}
		}}`, mustJSON(t, cfg["hooks"]))

	// Without hooks of its own or of the home, the thread config has no hooks at all.
	require.NoError(t, BuildCodex(dir, ResolveCodex(nil, Names{}), CodexHome{}))

	raw, err = os.ReadFile(filepath.Join(dir, CodexFile))
	require.NoError(t, err)
	assert.NotContains(t, string(raw), `"hooks"`)
}

// A kit hook is trusted and switched on in its own state: an enabled=false a lower layer gives the same key (the
// user's config.toml, the profile) does not leave it trusted but off.
func TestACodexKitHookIsSwitchedOnByItsOwnState(t *testing.T) {
	lib := t.TempDir()
	write(t, lib, "hooks/guard.json", `{"hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "true"}]}]}}`)

	_, state, err := ResolveCodex([]Root{{As: "lib", Dir: lib}}, Names{Hooks: []string{"guard"}}).codexHooks(nil)
	require.NoError(t, err)
	assert.Equal(t, true, state["/<session-flags>/config.toml:pre_tool_use:0:0"].(map[string]any)["enabled"])
}

// A matcher Codex does not take leaves its whole group out, so a kit with one refuses the start, naming the file,
// event and group. Only the forms both regex dialects compile and read alike pass: every one, exact names, and
// expressions of text, ., groups, alternatives, ends and * + ?. Anything else is refused, what Go compiles but Codex
// does not (an octal escape, \Q...\E, a bare {) as well as forms that may agree (a class, a flag, a counted
// repetition). An event that reads no matcher takes any.
func TestACodexKitHookMatcherIsOneCodexTakes(t *testing.T) {
	for _, m := range []string{"", "*", "Bash", "Bash|Edit|apply_patch", "Bash||Edit", "^Bash$", "mcp__.*", "mcp-fs__.+",
		"^(Bash|Edit)$", "mcp__(fs|git(hub)?)__.*", `apply\.patch`, `a\|b`, `\\`, `\(\)\[\]\{\}`, "Bash?", "^$"} {
		assert.NoError(t, codexMatcher(m), m)
	}

	for _, m := range []string{`\123`, `\012`, `\1`, "[", "(", ")", "a{", "a{2}", "a{2,3}", "[ab]", `[{]`, "(?i)bash",
		"(?:a|b)", `\Qa.b\E`, `\u{42}`, `\x41`, `\d`, `\bBash`, `\-`, `a\`, ".|", "|.", "a||.", "()", "(|a)", "a**",
		".*?", "^*", "*a", "Bash Edit", "Bash,Edit", "é", strings.Repeat("(", 17) + "a" + strings.Repeat(")", 17),
		strings.Repeat(".", 1025)} {
		assert.Error(t, codexMatcher(m), m)
	}

	lib := t.TempDir()
	write(t, lib, "hooks/guard.json", `{"hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "a"}]},
		{"matcher": "[", "hooks": [{"type": "command", "command": "b"}]}]}}`)
	write(t, lib, "hooks/octal1.json", `{"hooks": {"PreToolUse": [{"matcher": "\\123", "hooks": [{"type": "command", "command": "true"}]}]}}`)
	write(t, lib, "hooks/octal2.json", `{"hooks": {"PostToolUse": [{"matcher": "\\012", "hooks": [{"type": "command", "command": "true"}]}]}}`)
	write(t, lib, "hooks/prompt.json", `{"hooks": {"UserPromptSubmit": [{"matcher": "[", "hooks": [{"type": "command", "command": "c"}]}]}}`)

	roots := []Root{{As: "lib", Dir: lib}}
	err := ResolveCodex(roots, Names{Hooks: []string{"guard"}}).Check()
	assert.ErrorContains(t, err, "kit hooks guard: "+filepath.Join(lib, "hooks", "guard.json")+`: PreToolUse: group 1: matcher "[": `)

	err = ResolveCodex(roots, Names{Hooks: []string{"octal1"}}).Check()
	assert.ErrorContains(t, err, "kit hooks octal1: "+filepath.Join(lib, "hooks", "octal1.json")+`: PreToolUse: group 0: matcher "\\123": `)
	err = ResolveCodex(roots, Names{Hooks: []string{"octal2"}}).Check()
	assert.ErrorContains(t, err, "kit hooks octal2: "+filepath.Join(lib, "hooks", "octal2.json")+`: PostToolUse: group 0: matcher "\\012": `)
	assert.NoError(t, ResolveCodex(roots, Names{Hooks: []string{"prompt"}}).Check(), "UserPromptSubmit reads no matcher")
}

// A kit hook for an event Codex does not know, or one it would leave out, refuses the build and fails the check, naming
// its file; the last build stays.
func TestACodexKitRefusesHooksCodexWouldNotRun(t *testing.T) {
	lib := t.TempDir()
	write(t, lib, "hooks/notify.json", `{"hooks": {"Notification": [{"hooks": [{"type": "command", "command": "x"}]}]}}`)
	write(t, lib, "hooks/tool.json", `{"hooks": {"PreToolUse": [{"hooks": [{"type": "mcp_tool", "server": "s", "tool": "t"}]}]}}`)
	write(t, lib, "hooks/empty.json", `{"hooks": {"Stop": [{"matcher": "x"}]}}`)

	roots := []Root{{As: "lib", Dir: lib}}

	err := ResolveCodex(roots, Names{Hooks: []string{"notify"}}).Check()
	assert.ErrorContains(t, err, "kit hooks notify: "+filepath.Join(lib, "hooks", "notify.json")+": Notification: not a hook event of Codex's")

	err = ResolveCodex(roots, Names{Hooks: []string{"tool"}}).Check()
	assert.ErrorContains(t, err, "kit hooks tool: "+filepath.Join(lib, "hooks", "tool.json")+": PreToolUse: group 0 hook 0: a hook of type mcp_tool")

	err = ResolveCodex(roots, Names{Hooks: []string{"empty"}}).Check()
	assert.ErrorContains(t, err, "Stop: group 0 names no hook")

	dir := filepath.Join(t.TempDir(), "pat")
	require.NoError(t, BuildCodex(dir, ResolveCodex(nil, Names{}), CodexHome{}))
	assert.ErrorContains(t, BuildCodex(dir, ResolveCodex(roots, Names{Hooks: []string{"notify"}}), CodexHome{}), "Notification")
	assert.FileExists(t, filepath.Join(dir, CodexFile), "a refused build leaves the last one")
}

// The hooks a Codex home gives every thread are keyed as Codex keys them: hooks.json's and config.toml's [hooks]
// (its state is no hook), group by group and handler by handler, every event (Codex may know one zmina does not),
// under the home as named and under its real path when that differs. None without either file; a hooks.json that is
// not JSON or not the shape Codex reads is an error, not hooks left running.
func TestReadCodexHomeKeysItsHooks(t *testing.T) {
	real := t.TempDir()
	home := filepath.Join(t.TempDir(), "codex")
	require.NoError(t, os.Symlink(real, home))
	real, err := filepath.EvalSymlinks(real)
	require.NoError(t, err)

	h, err := ReadCodexHome(home, filepath.Join(home, "none"), filepath.Join(home, "none"))
	require.NoError(t, err)
	assert.Empty(t, h.Hooks)

	write(t, real, "hooks.json", `{"hooks": {
		"UserPromptSubmit": [{"hooks": [{"type": "command", "command": "a"}]}],
		"FutureEvent": [{"hooks": []}, {"matcher": "x", "hooks": [{"type": "command", "command": "b"}, {"type": "prompt"}]}]}}`)
	write(t, real, "config.toml", `
[[hooks.Stop]]
[[hooks.Stop.hooks]]
type = "command"
command = "c"

[hooks.state."elsewhere:stop:0:0"]
enabled = true
`)

	h, err = ReadCodexHome(home, filepath.Join(home, "none"), filepath.Join(home, "none"))
	require.NoError(t, err)
	assert.Equal(t, []string{
		home + "/hooks.json:future_event:1:0",
		home + "/hooks.json:future_event:1:1",
		home + "/hooks.json:user_prompt_submit:0:0",
		real + "/hooks.json:future_event:1:0",
		real + "/hooks.json:future_event:1:1",
		real + "/hooks.json:user_prompt_submit:0:0",
		home + "/config.toml:stop:0:0",
		real + "/config.toml:stop:0:0",
		"elsewhere:stop:0:0",
	}, h.Hooks)

	for _, bad := range []string{`{"hooks": `, `[]`, `{"hooks": {"Stop": {}}}`, `{"hooks": {"Stop": [1]}}`, `{"hooks": {"Stop": [{"hooks": 1}]}}`} {
		write(t, real, "hooks.json", bad)

		_, err = ReadCodexHome(home, filepath.Join(home, "none"), filepath.Join(home, "none"))
		assert.ErrorContains(t, err, "codex hooks "+filepath.Join(home, "hooks.json"), bad)
	}

	require.NoError(t, os.Remove(filepath.Join(real, "hooks.json")))
	require.NoError(t, os.Mkdir(filepath.Join(real, "hooks.json"), 0o700))

	_, err = ReadCodexHome(home, filepath.Join(home, "none"), filepath.Join(home, "none"))
	assert.ErrorContains(t, err, "codex hooks", "a hooks.json that cannot be read")
}

// A key the user's state trusts with no hook there at the start is switched off too: Codex reads hooks.json again at
// each thread start, resume and hook refresh, and a hook added at that key later would run. The thread's own keys (the
// session flags) and a repo's .codex hooks stay, padded with white space as well, as Codex trims a key; a state that
// is not a table refuses the start.
func TestReadCodexHomeSwitchesOffEveryKeyItsStateTrusts(t *testing.T) {
	home := t.TempDir()
	home, err := filepath.EvalSymlinks(home)
	require.NoError(t, err)

	write(t, home, "hooks.json", `{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "a"}]}]}}`)
	write(t, home, "config.toml", `
[hooks.state."`+home+`/hooks.json:stop:0:0"]
trusted_hash = "sha256:1"

[hooks.state."`+home+`/hooks.json:pre_tool_use:3:0"]
trusted_hash = "sha256:2"

[hooks.state."`+home+`/config.toml:session_start:0:1"]
trusted_hash = "sha256:3"

[hooks.state."/srv/repo/.codex/hooks.json:stop:0:0"]
trusted_hash = "sha256:4"

[hooks.state."/srv/repo/.codex/config.toml:stop:0:0"]
trusted_hash = "sha256:5"

[hooks.state."/<session-flags>/config.toml:stop:0:0"]
trusted_hash = "sha256:6"

[hooks.state."/etc/codex/hooks.json:stop:0:0"]
trusted_hash = "sha256:7"

[hooks.state." /srv/repo/.codex/hooks.json:pre_tool_use:0:0"]
trusted_hash = "sha256:8"

[hooks.state."\u00a0/<session-flags>/config.toml:pre_tool_use:0:0"]
trusted_hash = "sha256:9"

[hooks.state."  `+home+`/hooks.json:stop:0:0 "]
trusted_hash = "sha256:10"

[hooks.state."\t`+home+`/hooks.json:stop:1:0"]
trusted_hash = "sha256:11"

[hooks.state." "]
trusted_hash = "sha256:12"
`)

	h, err := ReadCodexHome(home, filepath.Join(home, "none"), filepath.Join(home, "none"))
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{
		home + "/hooks.json:stop:0:0",
		"/etc/codex/hooks.json:stop:0:0",
		home + "/config.toml:session_start:0:1",
		home + "/hooks.json:pre_tool_use:3:0",
		home + "/hooks.json:stop:1:0",
	}, h.Hooks, "Codex trims a key: so is it judged and written; an empty one is none")

	write(t, home, "config.toml", `
[hooks]
state = 1
`)

	_, err = ReadCodexHome(home, filepath.Join(home, "none"), filepath.Join(home, "none"))
	assert.ErrorContains(t, err, "hooks.state: not a table")
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()

	raw, err := json.Marshal(v)
	require.NoError(t, err)

	return string(raw)
}
