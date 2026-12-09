package kit

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// What a kit may set is one rule, fail closed: a kit's settings, and a Codex kit's agent files, shape the model's work
// in its turns (which model, how it thinks, what it is told and writes, which tools it may use) and nothing else. What
// runs around a turn (hooks, the status line), what zmina reads on the screen or in the session's files, where
// settings, plugins and servers come from, login and updates, and the dialogs and permission modes zmina relies on
// stay zmina's. Only the keys listed here pass; every other one, a key a later release adds among them, is refused.

// SettingsKeys are the Claude Code settings keys a kit's settings may set, the only ones.
var SettingsKeys = []string{
	"$schema", "alwaysThinkingEnabled", "attribution", "autoMemoryEnabled", "bashOutputMaxChars", "effortLevel", "env",
	"fallbackModel", "includeCoAuthoredBy", "includeGitInstructions", "language", "model", "outputStyle", "permissions",
	"respectGitignore",
}

// PermissionKeys are the keys a kit's settings may set under permissions: tool rules and added folders, never the
// permission mode or what may bypass it.
var PermissionKeys = []string{"additionalDirectories", "allow", "ask", "deny"}

// EnvNames are the variables a kit's settings may set under env, beside the locale's LC_* (envLocale): the time zone,
// the locale and Claude Code's own tool timeouts and output limits. Never a path, the config dir, a variable zmina,
// tmux or the shell read, nor one zmina sets itself. BASH_MAX_OUTPUT_LENGTH caps a Bash result as the crew's
// output_cap.bash does: a start whose role has that cap leaves the kit's out (doctor warns).
var EnvNames = []string{
	"BASH_DEFAULT_TIMEOUT_MS", "BASH_MAX_OUTPUT_LENGTH", "BASH_MAX_TIMEOUT_MS", "CLAUDE_CODE_MAX_OUTPUT_TOKENS", "LANG",
	"LANGUAGE", "MAX_THINKING_TOKENS", "MCP_TIMEOUT", "MCP_TOOL_TIMEOUT", "TZ",
}

// envLocale is the locale's own variables: LC_ALL, LC_CTYPE and the rest.
var envLocale = regexp.MustCompile(`^LC_[A-Z]+$`)

// CodexAgentKeys are the keys a Codex kit's agent file may set. Codex applies only some keys of one today; the list
// keeps to those that shape the model (approval_policy, sandbox_mode, hooks with their trust state, features, skills,
// plugins, MCP servers, a profile stay out), fail closed whatever a release adds. name, when set, is the entry's own
// (refusedAgent).
var CodexAgentKeys = []string{
	"description", "developer_instructions", "model", "model_reasoning_effort", "model_reasoning_summary",
	"model_verbosity", "name", "nickname_candidates",
}

// refusedWhy says why some refused keys are refused; the rest are not among the keys a kit may set.
var refusedWhy = map[string]string{
	"disableAllHooks": "which would switch off zmina's hooks and status line",
	"hooks":           "which would replace zmina's hooks: a kit's hooks go in its hooks entries, beside zmina's",
	"statusLine":      "which would replace zmina's status line tap (it runs the owner's status line)",
	PluginsKey:        "which would load plugins of the namespace into a kit role: a kit names no plugin",
}

// Refused is what the rule refuses in the kit: each key of a settings entry (a Claude kit) or an agent file (a Codex
// kit) not among those listed, one line each naming the entry and the key; nil when there is none, and always for an
// Antigravity kit, which applies neither (Unbuilt refuses them). A file that does not read is not its to say (Check
// says so).
func (k Kit) Refused() error {
	var errs []error

	if k.Runtime == RuntimeAntigravity {
		return nil
	}

	if k.codex() {
		for _, e := range k.Of(Agents) {
			raw, err := os.ReadFile(e.Path)
			if err != nil {
				continue
			}

			var def map[string]any
			if toml.Unmarshal(raw, &def) != nil {
				continue
			}

			errs = append(errs, refusedAgent(e, def)...)
		}

		return errors.Join(errs...)
	}

	for _, e := range k.Of(Settings) {
		obj, err := read(e)
		if err != nil {
			continue
		}

		for _, key := range RefusedSettings(obj) {
			why, ok := refusedWhy[key]
			if !ok {
				why = "which a kit's settings may not set (only " + strings.Join(SettingsKeys, ", ") + "; under " +
					"permissions " + strings.Join(PermissionKeys, ", ") + "; under env " + strings.Join(EnvNames, ", ") +
					", LC_*)"
			}

			errs = append(errs, fmt.Errorf("kit settings %s: sets %s, %s", e.Name, key, why))
		}
	}

	return errors.Join(errs...)
}

// refusedAgent is what the rule refuses in def, the Codex agent file of e as read: each key not among CodexAgentKeys,
// and a name other than the entry's. Codex takes the file's name as the subagent's: another would make it a role zmina
// does not show (kit show lists the entry's name), replace one of Codex's own (default, explorer, worker) or drop
// another kit entry of the same name.
func refusedAgent(e Entry, def map[string]any) []error {
	var errs []error

	for _, key := range slices.Sorted(maps.Keys(def)) {
		if !slices.Contains(CodexAgentKeys, key) {
			errs = append(errs, fmt.Errorf("kit agents %s: %s sets %s, which a kit's agent file may not set (only %s)",
				e.Name, e.Path, key, strings.Join(CodexAgentKeys, ", ")))
		}
	}

	if name, ok := def["name"]; ok && name != e.Name {
		errs = append(errs, fmt.Errorf("kit agents %s: %s sets name %v, which must be the entry's own, %s (or be left "+
			"out): Codex names the subagent by it", e.Name, e.Path, name, e.Name))
	}

	return errs
}

// RefusedSettings are the keys of one settings object the rule refuses, in order: a top-level key not listed, and
// under permissions and env each key not listed there (permissions.defaultMode, env.CLAUDE_CONFIG_DIR); a permissions
// or env that is not an object is refused whole.
func RefusedSettings(obj map[string]any) []string {
	var out []string

	for _, key := range slices.Sorted(maps.Keys(obj)) {
		if !slices.Contains(SettingsKeys, key) {
			out = append(out, key)

			continue
		}

		var ok func(string) bool

		switch key {
		case "permissions":
			ok = func(k string) bool { return slices.Contains(PermissionKeys, k) }
		case "env":
			ok = func(k string) bool { return slices.Contains(EnvNames, k) || envLocale.MatchString(k) }
		default:
			continue
		}

		sub, isObj := obj[key].(map[string]any)
		if !isObj {
			out = append(out, key)

			continue
		}

		for _, k := range slices.Sorted(maps.Keys(sub)) {
			if !ok(k) {
				out = append(out, key+"."+k)
			}
		}
	}

	return out
}
