package kit

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// AntigravityFile is the session config an Antigravity role's kit is built into, in its kit dir: its bridge reads it
// (--kit-config), appends its rules to the session's system prompt and opens the session with its MCP servers, in
// session/new and session/resume alike.
const AntigravityFile = "antigravity-config.json"

// AntigravityBuilt are the kinds an Antigravity role's start applies: its skills linked into the dir it runs in (agy
// reads a workspace's .agents/skills), its rules and MCP servers in its session config, its hooks translated into agy's
// hooks file there (AntigravityHooks). Its subagents (agy has no subagent files) and settings (Claude Code's keys) are
// not: a start refuses an Antigravity kit that names one (Unbuilt), rather than start it without it.
var AntigravityBuilt = []string{Skills, Rules, Hooks, MCP}

// AntigravityFlags are the bridge flags an Antigravity role with a kit starts with, its kit built in dir.
func AntigravityFlags(dir string) []string {
	return []string{"--kit-config", filepath.Join(dir, AntigravityFile)}
}

// ResolveAntigravity is Resolve for an Antigravity role: its entries are looked up as a Claude role's are, and only
// AntigravityBuilt's kinds are applied (Unbuilt).
func ResolveAntigravity(roots []Root, want Names) Kit {
	return resolve(roots, want, RuntimeAntigravity)
}

// antigravityConfig is AntigravityFile: the rules' text and the ACP MCP servers, both always there (the bridge reads no
// other key, and refuses one it does not know).
type antigravityConfig struct {
	Rules      string `json:"rules"`
	MCPServers []any  `json:"mcpServers"`
}

// acpVar is one name and value of an ACP MCP server's env or headers: ACP takes them as a list, not an object.
type acpVar struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// acpStdio is an ACP MCP server agy acp starts as a command.
type acpStdio struct {
	Name    string   `json:"name"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
	Env     []acpVar `json:"env"`
}

// acpHTTP is an ACP MCP server agy acp reaches over HTTP.
type acpHTTP struct {
	Type    string   `json:"type"`
	Name    string   `json:"name"`
	URL     string   `json:"url"`
	Headers []acpVar `json:"headers"`
}

// BuildAntigravity makes dir an Antigravity role's kit dir, afresh as Build does: skills/<name> linking to the skill
// folders that won (a start links them into the dir it runs in: LinkSkills), rules.md, the rules' text joined,
// AntigravityFile, the session config its bridge reads (rules and ACP MCP servers: antigravityMCP), and with hooks
// AntigravityHooksFile, agy's hooks file whose hooks run zmina's adapter as bin (a start copies it into the dir it runs
// in).
func BuildAntigravity(dir string, k Kit, bin string) error {
	if k.Runtime != RuntimeAntigravity {
		return errors.New("kit: a Claude or Codex role's kit is not built by BuildAntigravity")
	}

	return build(dir, k, func(tmp string) error {
		if entries := k.Of(Skills); len(entries) > 0 {
			if err := os.MkdirAll(filepath.Join(tmp, Skills), 0o700); err != nil {
				return err
			}

			for _, e := range entries {
				if err := place(e, filepath.Join(tmp, Skills, filepath.Base(e.Path))); err != nil {
					return err
				}
			}
		}

		rules, err := k.rulesText()
		if err != nil {
			return err
		}

		if err := os.WriteFile(filepath.Join(tmp, RulesFile), []byte(rules), 0o600); err != nil {
			return err
		}

		servers, err := k.antigravityMCP()
		if err != nil {
			return err
		}

		hooks, err := k.AntigravityHooks(bin, dir)
		if err != nil {
			return err
		}

		if hooks != nil {
			if err := writeJSON(filepath.Join(tmp, AntigravityHooksFile), hooks); err != nil {
				return err
			}
		}

		return writeJSON(filepath.Join(tmp, AntigravityFile), antigravityConfig{Rules: rules, MCPServers: servers})
	})
}

// antigravityMCP are the kit's MCP servers (MCP: Claude Code's {"mcpServers": {"<name>": {...}}}) as the ACP list agy
// acp takes in session/new, by name: a stdio server ({"command", "args", "env"}) as {"name", "command", "args": [...],
// "env": [{"name", "value"}]}, an http one ({"type": "http", "url", "headers"}) as {"type": "http", "name", "url",
// "headers": [{"name", "value"}]}, each list sorted and never null. What agy acp could not be given as written is an
// error naming the server: another type (sse), a key besides those, a value that is not a string, and a ${...} that
// Claude Code would expand and agy would take as it stands. Empty, never nil, for a kit with none.
func (k Kit) antigravityMCP() ([]any, error) {
	servers, err := k.MCP()
	if err != nil {
		return nil, err
	}

	out := []any{}

	for _, name := range slices.Sorted(maps.Keys(servers)) {
		s, err := acpServer(name, servers[name])
		if err != nil {
			return nil, fmt.Errorf("kit mcp server %s: %w", name, err)
		}

		out = append(out, s)
	}

	return out, nil
}

// acpServer is one server of a kit's MCP files as an ACP McpServer entry.
func acpServer(name string, v any) (any, error) {
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("not a JSON object")
	}

	kind := "stdio"

	if t, ok := obj["type"]; ok {
		if kind, ok = t.(string); !ok {
			return nil, errors.New("type is not a string")
		}

		if kind == "" {
			kind = "stdio"
		}
	}

	var keys []string

	switch kind {
	case "stdio":
		keys = []string{"type", "command", "args", "env"}
	case "http":
		keys = []string{"type", "url", "headers"}
	default:
		return nil, fmt.Errorf("type %s, which an Antigravity role is not given: agy acp takes stdio and http servers", kind)
	}

	for _, key := range slices.Sorted(maps.Keys(obj)) {
		if !slices.Contains(keys, key) {
			return nil, fmt.Errorf("sets %s, which agy acp is not given (a %s server takes only %s)", key, kind,
				strings.Join(keys[1:], ", "))
		}
	}

	if kind == "http" {
		url, err := acpString(obj, "url")
		if err != nil {
			return nil, err
		}

		headers, err := acpVars(obj, "headers")
		if err != nil {
			return nil, err
		}

		return acpHTTP{Type: "http", Name: name, URL: url, Headers: headers}, nil
	}

	command, err := acpString(obj, "command")
	if err != nil {
		return nil, err
	}

	args := []string{}

	if raw, ok := obj["args"]; ok {
		list, ok := raw.([]any)
		if !ok {
			return nil, errors.New("args is not a list")
		}

		for i, a := range list {
			s, ok := a.(string)
			if !ok {
				return nil, fmt.Errorf("args[%d] is not a string", i)
			}

			if err := unexpanded(fmt.Sprintf("args[%d]", i), s); err != nil {
				return nil, err
			}

			args = append(args, s)
		}
	}

	env, err := acpVars(obj, "env")
	if err != nil {
		return nil, err
	}

	return acpStdio{Name: name, Command: command, Args: args, Env: env}, nil
}

// acpString is a key of a server that must be a string, not empty.
func acpString(obj map[string]any, key string) (string, error) {
	s, ok := obj[key].(string)
	if !ok || s == "" {
		return "", fmt.Errorf("no %s", key)
	}

	return s, unexpanded(key, s)
}

// acpVars are an object of strings (a server's env or headers) as ACP's list of names and values, by name; empty, never
// nil, when the server has none.
func acpVars(obj map[string]any, key string) ([]acpVar, error) {
	out := []acpVar{}

	raw, ok := obj[key]
	if !ok {
		return out, nil
	}

	vars, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s is not an object", key)
	}

	for _, name := range slices.Sorted(maps.Keys(vars)) {
		value, ok := vars[name].(string)
		if !ok {
			return nil, fmt.Errorf("%s.%s is not a string", key, name)
		}

		if err := unexpanded(key+"."+name, value); err != nil {
			return nil, err
		}

		out = append(out, acpVar{Name: name, Value: value})
	}

	return out, nil
}

// unexpanded refuses a ${...} in a server's value: Claude Code expands it from the environment, agy acp would pass it
// on as written.
func unexpanded(where, s string) error {
	if strings.Contains(s, "${") {
		return fmt.Errorf("%s holds ${...}, which agy acp does not expand: write the value itself", where)
	}

	return nil
}
