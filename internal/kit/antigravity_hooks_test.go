package kit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A kit's Claude Code hooks become one agy hook named for the kit dir: each event on agy's (UserPromptSubmit on
// PreInvocation), a tool event's matcher in agy's tool names (* for every tool), each handler zmina's adapter running
// the hook's own command, quoted as one word, with Claude Code's timeout (600 when none) and agy's 5 more. Two files'
// groups of one event go in the kit's order.
func TestAntigravityHooksTranslateTheKitsHooks(t *testing.T) {
	dir := t.TempDir()
	k := Kit{Runtime: RuntimeAntigravity, Entries: []Entry{
		entry(t, dir, Hooks, "guard", `{"hooks": {
			"PreToolUse": [
				{"matcher": "Bash", "hooks": [{"type": "command", "command": "guard.sh 'rm -rf'", "timeout": 20}]},
				{"matcher": "Write|Edit|Write", "hooks": [{"command": "${CLAUDE_PLUGIN_ROOT}/fmt.sh"}]}
			],
			"SessionStart": [{"matcher": "startup|resume", "hooks": [{"type": "command", "command": "hello"}]}],
			"UserPromptSubmit": [{"hooks": [{"type": "command", "command": "recall", "async": false}]}]
		}}`),
		entry(t, dir, Hooks, "notes", `{"hooks": {
			"PreToolUse": [{"matcher": "*", "hooks": [{"type": "command", "command": "log"}]}],
			"PostToolUse": [{"hooks": [{"type": "command", "command": "after", "timeout": 3}]}],
			"Stop": [{"matcher": "ignored", "hooks": [{"type": "command", "command": "more"}]}]
		}}`),
	}}

	got, err := k.AntigravityHooks("/opt/acme/zmina", "/kits/pat")
	require.NoError(t, err)

	handler := func(event, command string, timeout int64) map[string]any {
		return map[string]any{"type": "command", "timeout": timeout + 5, "command": "'/opt/acme/zmina' _agyhook --event " +
			event + " --kit '/kits/pat' --timeout " + strconv.FormatInt(timeout, 10) + " -- " + command}
	}

	assert.Equal(t, map[string]any{"zmina-kit:pat": map[string]any{
		"PreToolUse": []any{
			map[string]any{"matcher": "run_command", "hooks": []any{handler("PreToolUse", `'guard.sh '\''rm -rf'\'''`, 20)}},
			map[string]any{"matcher": "write_file|edit_file",
				"hooks": []any{handler("PreToolUse", `'${CLAUDE_PLUGIN_ROOT}/fmt.sh'`, 600)}},
			map[string]any{"matcher": "*", "hooks": []any{handler("PreToolUse", `'log'`, 600)}},
		},
		"PostToolUse": []any{
			map[string]any{"matcher": "*", "hooks": []any{handler("PostToolUse", `'after'`, 3)}},
		},
		"SessionStart":  []any{handler("SessionStart", `'hello'`, 600)},
		"PreInvocation": []any{handler("UserPromptSubmit", `'recall'`, 600)},
		"Stop":          []any{handler("Stop", `'more'`, 600)},
	}}, got)
	assert.Equal(t, "zmina-kit:pat", AntigravityHookName("/kits/pat"))

	none, err := Kit{Runtime: RuntimeAntigravity}.AntigravityHooks("zmina", "/kits/pat")
	require.NoError(t, err)
	assert.Nil(t, none, "a kit with no hooks has no hooks file")
}

// A hook that would not run on agy as the kit says is refused by its file and event, and so is the start: Check and
// BuildAntigravity say the same.
func TestAntigravityHooksRefuseWhatAgyWouldNotRun(t *testing.T) {
	for name, c := range map[string]struct{ text, want string }{
		"event":      {`{"hooks": {"SessionEnd": [{"hooks": [{"command": "bye"}]}]}}`, "SessionEnd: not a hook event an Antigravity role runs (PostToolUse, PreToolUse, SessionStart, Stop, UserPromptSubmit)"},
		"notify":     {`{"hooks": {"Notification": [{"hooks": [{"command": "ping"}]}]}}`, "Notification: not a hook event"},
		"tool":       {`{"hooks": {"PreToolUse": [{"matcher": "Bash|WebFetch", "hooks": [{"command": "x"}]}]}}`, `PreToolUse: group 0: matcher "Bash|WebFetch": "WebFetch" is not a tool an Antigravity role's hook may name (Bash, Edit, Read, Write, or * for every tool)`},
		"mcp":        {`{"hooks": {"PostToolUse": [{"matcher": "mcp__.*", "hooks": [{"command": "x"}]}]}}`, `"mcp__.*" is not a tool`},
		"expression": {`{"hooks": {"PreToolUse": [{"matcher": "Edit.*", "hooks": [{"command": "x"}]}]}}`, `"Edit.*" is not a tool`},
		"resume":     {`{"hooks": {"SessionStart": [{"matcher": "resume|compact", "hooks": [{"command": "x"}]}]}}`, `matcher "resume|compact": agy runs SessionStart only when a session is new (startup)`},
		"source":     {`{"hooks": {"SessionStart": [{"matcher": "boot", "hooks": [{"command": "x"}]}]}}`, `SessionStart takes startup, resume, clear or compact`},
		"prompt":     {`{"hooks": {"Stop": [{"hooks": [{"type": "prompt", "prompt": "done?"}]}]}}`, `Stop: group 0 hook 0: a hook of type prompt: an Antigravity role's kit runs command hooks only`},
		"async":      {`{"hooks": {"PostToolUse": [{"hooks": [{"command": "x", "async": true}]}]}}`, `PostToolUse: group 0 hook 0: async`},
		"no command": {`{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": " "}]}]}}`, `a command hook with no command`},
		"no hooks":   {`{"hooks": {"Stop": [{"matcher": ""}]}}`, `Stop: group 0 names no hook`},
		"empty":      {`{"hooks": {}}`, `names no hook: {"hooks": {"<event>": [...]}}`},
		"matcher":    {`{"hooks": {"PreToolUse": [{"matcher": 1, "hooks": [{"command": "x"}]}]}}`, `matcher is not a string`},
		"timeout":    {`{"hooks": {"Stop": [{"hooks": [{"command": "x", "timeout": 1.5}]}]}}`, `timeout`},
	} {
		dir := t.TempDir()
		e := entry(t, dir, Hooks, "guard", c.text)
		k := Kit{Runtime: RuntimeAntigravity, Entries: []Entry{e}}

		_, err := k.AntigravityHooks("zmina", "/kits/pat")
		require.Error(t, err, name)
		assert.ErrorContains(t, err, "kit hooks guard: "+e.Path, name)
		assert.ErrorContains(t, err, c.want, name)
		assert.ErrorContains(t, k.Check(), c.want, name)
		assert.ErrorContains(t, BuildAntigravity(filepath.Join(t.TempDir(), "pat"), k, "zmina"), c.want, name)
	}
}

// A kit with hooks has agy's hooks file beside its session config, its handlers running the zmina it was built with.
func TestBuildAntigravityWritesTheHooksFile(t *testing.T) {
	lib := t.TempDir()
	write(t, lib, "hooks/guard.json", `{"hooks": {"PreToolUse": [{"matcher": "Read", "hooks": [{"command": "g"}]}]}}`)

	dir := filepath.Join(t.TempDir(), "pat")
	k := ResolveAntigravity([]Root{{As: "lib", Dir: lib}}, Names{Hooks: []string{"guard"}})
	require.Empty(t, k.Missing)
	require.NoError(t, k.Check())
	require.NoError(t, BuildAntigravity(dir, k, "/bin/zmina"))

	raw, err := os.ReadFile(filepath.Join(dir, AntigravityHooksFile))
	require.NoError(t, err)

	var got map[string]map[string][]map[string]any
	require.NoError(t, json.Unmarshal(raw, &got))
	group := got["zmina-kit:pat"]["PreToolUse"][0]
	assert.Equal(t, "read_file", group["matcher"])
	assert.Equal(t, []any{map[string]any{"type": "command", "timeout": float64(605),
		"command": "'/bin/zmina' _agyhook --event PreToolUse --kit '" + dir + "' --timeout 600 -- 'g'"}}, group["hooks"])

	require.NoError(t, BuildAntigravity(dir, ResolveAntigravity(nil, Names{}), "/bin/zmina"))
	assert.NoFileExists(t, filepath.Join(dir, AntigravityHooksFile), "a kit that dropped its hooks has no hooks file")
}
