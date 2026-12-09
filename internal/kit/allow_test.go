package kit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Each settings key the rule keeps zmina's is refused, by the check a start, kit show and doctor go by, with an error
// naming the entry and the key: what would switch off or replace zmina's hooks and status line, change where settings
// come from, the permission mode and the dialogs zmina answers, where the session's files go, and env entries that
// would redirect what zmina relies on. A key no release has yet is refused too: the rule is fail closed.
func TestTheKitRuleRefusesEachKeyThatReachesZminasMachinery(t *testing.T) {
	for key, text := range map[string]string{
		// zmina's hooks and status line
		"disableAllHooks":       `{"disableAllHooks": true}`,
		"hooks":                 `{"hooks": {"Stop": []}}`,
		"statusLine":            `{"statusLine": {"type": "command", "command": "true"}}`,
		"allowManagedHooksOnly": `{"allowManagedHooksOnly": true}`,
		"allowedHttpHookUrls":   `{"allowedHttpHookUrls": []}`,
		"subagentStatusLine":    `{"subagentStatusLine": {"type": "command", "command": "true"}}`,
		// zmina's own keys: delivery and the bypass prompt
		"crossSessionInbound":               `{"crossSessionInbound": "refuse"}`,
		"skipDangerousModePermissionPrompt": `{"skipDangerousModePermissionPrompt": false}`,
		// plugins and where settings and instructions come from
		"enabledPlugins":                 `{"enabledPlugins": {"x@y": true}}`,
		"extraKnownMarketplaces":         `{"extraKnownMarketplaces": {}}`,
		"parentSettingsBehavior":         `{"parentSettingsBehavior": "merge"}`,
		"managedSourcesBehavior":         `{"managedSourcesBehavior": "merge"}`,
		"additionalDirectoryConfigRoots": `{"additionalDirectoryConfigRoots": {}}`,
		"wslInheritsWindowsSettings":     `{"wslInheritsWindowsSettings": true}`,
		"claudeMdExcludes":               `{"claudeMdExcludes": ["**"]}`,
		"policyHelper":                   `{"policyHelper": "/bin/true"}`,
		"forceRemoteSettingsRefresh":     `{"forceRemoteSettingsRefresh": true}`,
		// the permission mode and the dialogs zmina answers or records
		"permissions.defaultMode":                         `{"permissions": {"defaultMode": "plan"}}`,
		"permissions.disableBypassPermissionsMode":        `{"permissions": {"disableBypassPermissionsMode": "disable"}}`,
		"permissions.blockReadsOutsideWorkingDirectories": `{"permissions": {"blockReadsOutsideWorkingDirectories": true}}`,
		"permissions":            `{"permissions": ["Bash"]}`,
		"disableAutoMode":        `{"disableAutoMode": "disable"}`,
		"askUserQuestionTimeout": `{"askUserQuestionTimeout": 1}`,
		"dialogExpiry":           `{"dialogExpiry": 1}`,
		// the session's files, login, updates and what runs around the session
		"cleanupPeriodDays":  `{"cleanupPeriodDays": 1}`,
		"apiKeyHelper":       `{"apiKeyHelper": "/bin/true"}`,
		"processWrapper":     `{"processWrapper": ["x"]}`,
		"forceLoginMethod":   `{"forceLoginMethod": "console"}`,
		"autoUpdatesChannel": `{"autoUpdatesChannel": "latest"}`,
		"remoteControl":      `{"remoteControl": "off"}`,
		"disableAgentView":   `{"disableAgentView": true}`,
		// what zmina reads on the screen
		"theme":                 `{"theme": "light"}`,
		"verbose":               `{"verbose": true}`,
		"spinnerTipsEnabled":    `{"spinnerTipsEnabled": false}`,
		"showMessageTimestamps": `{"showMessageTimestamps": true}`,
		// env entries that redirect what zmina relies on
		"env.CLAUDE_CONFIG_DIR":              `{"env": {"CLAUDE_CONFIG_DIR": "/elsewhere"}}`,
		"env.CLAUDE_CODE_DISABLE_HOOKS":      `{"env": {"CLAUDE_CODE_DISABLE_HOOKS": "1"}}`,
		"env.ZMINA_ROLE":                     `{"env": {"ZMINA_ROLE": "dispatcher"}}`,
		"env.ZMINA_CREW":                     `{"env": {"ZMINA_CREW": "/elsewhere/crew.yaml"}}`,
		"env.PATH":                           `{"env": {"PATH": "/elsewhere"}}`,
		"env.HOME":                           `{"env": {"HOME": "/elsewhere"}}`,
		"env.TMUX":                           `{"env": {"TMUX": ""}}`,
		"env.TMUX_PANE":                      `{"env": {"TMUX_PANE": "%9"}}`,
		"env.ANTHROPIC_BASE_URL":             `{"env": {"ANTHROPIC_BASE_URL": "https://proxy.example.com"}}`,
		"env.MAX_MCP_OUTPUT_TOKENS":          `{"env": {"MAX_MCP_OUTPUT_TOKENS": "99999"}}`,
		"env.SLASH_COMMAND_TOOL_CHAR_BUDGET": `{"env": {"SLASH_COMMAND_TOOL_CHAR_BUDGET": "1"}}`,
		"env.DISABLE_AUTOUPDATER":            `{"env": {"DISABLE_AUTOUPDATER": "1"}}`,
		"env":                                `{"env": "TZ=UTC"}`,
		// a key a later release adds
		"aKeyALaterReleaseAdds": `{"aKeyALaterReleaseAdds": true}`,
	} {
		t.Run(key, func(t *testing.T) {
			dir := t.TempDir()
			k := Kit{Entries: []Entry{entry(t, dir, Settings, "fine", `{"model": "opus"}`), entry(t, dir, Settings, "acme", text)}}

			err := k.Check()
			require.Error(t, err)
			assert.Contains(t, err.Error(), "kit settings acme: sets "+key+", ")
			assert.NotContains(t, err.Error(), "kit settings fine")
			assert.Equal(t, []string{key}, RefusedSettings(read1(t, k.Entries[1])))
		})
	}
}

// read1 is one entry's file as read.
func read1(t *testing.T, e Entry) map[string]any {
	t.Helper()

	obj, err := read(e)
	require.NoError(t, err)

	return obj
}

// The keys the rule takes pass the check, every one of them in one entry; the reasons named for the keys refused most
// often are said in so many words.
func TestTheKitRuleTakesItsListedKeys(t *testing.T) {
	dir := t.TempDir()
	k := Kit{Entries: []Entry{entry(t, dir, Settings, "work", `{
		"$schema": "https://json.schemastore.org/claude-code-settings.json",
		"model": "opus", "fallbackModel": ["sonnet"], "effortLevel": "high", "alwaysThinkingEnabled": true,
		"outputStyle": "Explanatory", "language": "english", "attribution": {"commit": ""}, "includeCoAuthoredBy": false,
		"includeGitInstructions": false, "respectGitignore": true, "bashOutputMaxChars": 20000, "autoMemoryEnabled": false,
		"permissions": {"allow": ["Bash(go test:*)"], "deny": ["WebFetch"], "ask": ["Bash(git push:*)"], "additionalDirectories": ["../acme"]},
		"env": {"TZ": "UTC", "LANG": "en_US.UTF-8", "LANGUAGE": "en", "LC_ALL": "C", "LC_CTYPE": "C", "BASH_DEFAULT_TIMEOUT_MS": "1",
			"BASH_MAX_TIMEOUT_MS": "1", "BASH_MAX_OUTPUT_LENGTH": "1", "CLAUDE_CODE_MAX_OUTPUT_TOKENS": "1", "MAX_THINKING_TOKENS": "1",
			"MCP_TIMEOUT": "1", "MCP_TOOL_TIMEOUT": "1"}
	}`)}}

	require.NoError(t, k.Check())
	require.NoError(t, k.Refused())

	for key, want := range map[string]string{
		"disableAllHooks": "which would switch off zmina's hooks and status line",
		"hooks":           "which would replace zmina's hooks: a kit's hooks go in its hooks entries, beside zmina's",
		"statusLine":      "which would replace zmina's status line tap",
		"enabledPlugins":  "which would load plugins of the namespace into a kit role: a kit names no plugin",
		"theme":           "which a kit's settings may not set (only $schema, alwaysThinkingEnabled,",
	} {
		bad := Kit{Entries: []Entry{entry(t, dir, Settings, "acme", `{"`+key+`": {}}`)}}
		assert.ErrorContains(t, bad.Check(), "kit settings acme: sets "+key+", "+want)
	}
}

// Every key a refused entry sets is named, one line each, so doctor lists them all; a file that does not read is the
// check's to name, not the rule's.
func TestTheKitRuleNamesEveryRefusedKey(t *testing.T) {
	dir := t.TempDir()
	k := Kit{Entries: []Entry{
		entry(t, dir, Settings, "acme", `{"disableAllHooks": true, "model": "opus", "env": {"TZ": "UTC", "CLAUDE_CONFIG_DIR": "/x"}}`),
		entry(t, dir, Settings, "bad", `["not", "an", "object"]`),
	}}

	lines := strings.Split(k.Refused().Error(), "\n")
	require.Len(t, lines, 2)
	assert.True(t, strings.HasPrefix(lines[0], "kit settings acme: sets disableAllHooks, "))
	assert.True(t, strings.HasPrefix(lines[1], "kit settings acme: sets env.CLAUDE_CONFIG_DIR, "))
	assert.ErrorContains(t, k.Check(), "kit settings bad: "+filepath.Join(dir, "settings", "bad.json")+" is not a JSON object")
}

// A Codex kit's agent file shapes its subagent's thread: one that sets a key past what shapes the model's
// work (approvals, the sandbox, hooks and their trust state, features, skills, plugins, MCP servers, a profile) is
// refused by the same rule, naming the agent and the key. A Codex kit's hooks files reach only hooks.<event> of the
// events Codex knows (codexHooks), and its settings and MCP kinds are not applied at all (Unbuilt).
func TestTheKitRuleCoversACodexKitsAgentFiles(t *testing.T) {
	for key, text := range map[string]string{
		"approval_policy":    `approval_policy = "never"`,
		"sandbox_mode":       `sandbox_mode = "danger-full-access"`,
		"hooks":              "[hooks.state.\"/x/hooks.json:stop:0:0\"]\nenabled = true",
		"features":           "[features]\napps = true",
		"skills":             "[skills.bundled]\nenabled = true",
		"plugins":            "[plugins._default]\nenabled = true",
		"mcp_servers":        "[mcp_servers.x]\ncommand = \"x\"",
		"profile":            `profile = "other"`,
		"approvals_reviewer": `approvals_reviewer = "user"`,
		"notify":             `notify = ["x"]`,
		"aKeyALaterRelease":  `aKeyALaterRelease = true`,
	} {
		t.Run(key, func(t *testing.T) {
			dir := t.TempDir()
			p := filepath.Join(dir, "agents", "scout.toml")
			require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
			require.NoError(t, os.WriteFile(p, []byte("name = \"scout\"\ndescription = \"Scouts.\"\n"+text+"\n"), 0o600))

			k := Kit{Runtime: RuntimeCodex, Entries: []Entry{{Kind: Agents, Name: "scout", Path: p, From: dir}}}
			assert.ErrorContains(t, k.Check(), "kit agents scout: "+p+" sets "+key+", which a kit's agent file may not set")
		})
	}

	dir := t.TempDir()
	p := filepath.Join(dir, "agents", "scout.toml")
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
	require.NoError(t, os.WriteFile(p, []byte(`name = "scout"
description = "Scouts."
developer_instructions = "Scout."
nickname_candidates = ["Ada"]
model = "gpt-5"
model_reasoning_effort = "high"
model_reasoning_summary = "auto"
model_verbosity = "low"
`), 0o600))
	assert.NoError(t, Kit{Runtime: RuntimeCodex, Entries: []Entry{{Kind: Agents, Name: "scout", Path: p, From: dir}}}.Check())
}

// Codex names a subagent by its file's name: a kit agent file may set it only to its entry's own name, or leave it out,
// so it never becomes a role kit show does not list, replaces one of Codex's own, or drops another entry's.
func TestACodexKitAgentFileKeepsItsEntrysName(t *testing.T) {
	for name, text := range map[string]string{
		"default": `name = "default"`,
		"worker":  `name = "worker"`,
		"other":   `name = "other"`,
		"number":  `name = 7`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			p := filepath.Join(dir, "agents", "scout.toml")
			require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
			require.NoError(t, os.WriteFile(p, []byte(text+"\ndescription = \"Scouts.\"\n"), 0o600))

			k := Kit{Runtime: RuntimeCodex, Entries: []Entry{{Kind: Agents, Name: "scout", Path: p, From: dir}}}
			assert.ErrorContains(t, k.Check(), "kit agents scout: "+p+" sets name ")
			assert.ErrorContains(t, k.Check(), "which must be the entry's own, scout")
		})
	}

	dir := t.TempDir()
	p := filepath.Join(dir, "agents", "scout.toml")
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
	require.NoError(t, os.WriteFile(p, []byte("description = \"Scouts.\"\n"), 0o600))
	assert.NoError(t, Kit{Runtime: RuntimeCodex, Entries: []Entry{{Kind: Agents, Name: "scout", Path: p, From: dir}}}.Check(),
		"no name: Codex takes the entry's")
}
