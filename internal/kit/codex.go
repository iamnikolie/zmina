package kit

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// CodexFile is the thread config a Codex role's kit is built into, in its kit dir: its bridge reads it (--kit-config)
// and lays it over the role's profile in thread/start and thread/resume.
const CodexFile = "codex-config.json"

// CodexFlags are the bridge flags a Codex role with a kit starts with, its kit built in dir.
func CodexFlags(dir string) []string { return []string{"--kit-config", filepath.Join(dir, CodexFile)} }

// CodexHome is what a Codex role would get from outside its kit and its thread config switches off by name: the skills
// of its Codex home and of the user's ~/.agents/skills, and the plugins its Codex home's config.toml enables.
type CodexHome struct {
	Skills  []string
	Plugins []string
	// Hooks are the state keys of the hooks its hooks.json and config.toml give every thread (readGlobalHooks), each
	// switched off in the kit's thread.
	Hooks []string
	// Profile counts, by event, the hook groups the role's profile gives its thread before the kit's: the kit's own
	// hooks are keyed after them.
	Profile map[string]int
}

// ReadCodexHome reads what home (a Codex home) and agents (the user's ~/.agents/skills) give a thread outside its kit:
// every skill Codex finds below home/skills and agents, named as Codex names it (skillNames; the dot folders, Codex's
// bundled .system among them, left to skills.bundled), each plugin home's config.toml enables, and every hook its
// hooks.json and config.toml give (readGlobalHooks). A folder or file that is not there gives nothing; a config.toml
// or hooks.json that cannot be read is an error.
func ReadCodexHome(home, agents string) (CodexHome, error) {
	var h CodexHome

	for _, dir := range []string{filepath.Join(home, "skills"), agents} {
		names, err := skillNames(dir)
		if err != nil {
			return CodexHome{}, err
		}

		for _, n := range names {
			if !slices.Contains(h.Skills, n) {
				h.Skills = append(h.Skills, n)
			}
		}
	}

	slices.Sort(h.Skills)

	cfg, err := readCodexConfig(filepath.Join(home, "config.toml"))
	if err != nil {
		return CodexHome{}, err
	}

	if h.Plugins, err = enabledPlugins(filepath.Join(home, "config.toml"), cfg); err != nil {
		return CodexHome{}, err
	}

	if h.Hooks, err = readGlobalHooks(home, cfg); err != nil {
		return CodexHome{}, err
	}

	return h, nil
}

// readCodexConfig is a Codex config.toml as a table, nil when it is not there.
func readCodexConfig(path string) (map[string]any, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("codex config %s: %w", path, err)
	}

	var cfg map[string]any
	if err := toml.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("codex config %s: invalid TOML: %w", path, err)
	}

	return cfg, nil
}

// enabledPlugins are the plugins a Codex config.toml (cfg, read from path) enables by name ([plugins."<name>"]
// enabled = true), sorted.
func enabledPlugins(path string, cfg map[string]any) ([]string, error) {
	raw, ok := cfg["plugins"]
	if !ok {
		return nil, nil
	}

	plugins, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("codex config %s: plugins is not a table", path)
	}

	var names []string

	for name, p := range plugins {
		if t, ok := p.(map[string]any); ok && t["enabled"] == true {
			names = append(names, name)
		}
	}

	slices.Sort(names)

	return names, nil
}

// BuildCodex makes dir a Codex role's kit dir, afresh as Build does: agents/<name>.toml copied from the Codex agent
// files that won, rules.md, and CodexFile, the thread config its bridge lays over the profile (CodexConfig).
func BuildCodex(dir string, k Kit, h CodexHome) error {
	if !k.Codex {
		return errors.New("kit: a Claude role's kit is built by Build")
	}

	return build(dir, k, func(tmp string) error {
		if agents := k.Of(Agents); len(agents) > 0 {
			if err := os.MkdirAll(filepath.Join(tmp, Agents), 0o700); err != nil {
				return err
			}

			for _, e := range agents {
				if err := place(e, filepath.Join(tmp, Agents, filepath.Base(e.Path))); err != nil {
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

		// The agent files the config names are the copies, read from tmp now and found in dir once it is in place.
		cfg, err := k.codexConfig(dir, tmp, rules, h)
		if err != nil {
			return err
		}

		raw, err := json.MarshalIndent(cfg, "", "  ")
		if err != nil {
			return err
		}

		return os.WriteFile(filepath.Join(tmp, CodexFile), append(raw, '\n'), 0o600)
	})
}

// codexConfig is the thread config of a Codex role's kit built in dir (read from at, where it is being built), as
// nested JSON objects (never dotted keys: a plugin's marketplace name may hold a dot): every skill of h off by name, Codex's bundled skills off, every plugin h enables off by name and the rest by _default, the ChatGPT
// apps off (with them their tools and the recommended plugins), the rules as developer_instructions (after the
// profile's, laid over by the bridge), each subagent as agents.<name>, and under hooks the kit's hooks by event, each
// trusted by its hash, and every hook of h switched off (hooks.state).
func (k Kit) codexConfig(dir, at, rules string, h CodexHome) (map[string]any, error) {
	deny := make([]any, 0, len(h.Skills))
	for _, n := range h.Skills {
		deny = append(deny, map[string]any{"name": n, "enabled": false})
	}

	skills := map[string]any{"bundled": map[string]any{"enabled": false}}
	if len(deny) > 0 {
		skills["config"] = deny
	}

	plugins := map[string]any{"_default": map[string]any{"enabled": false}}
	for _, p := range h.Plugins {
		plugins[p] = map[string]any{"enabled": false}
	}

	cfg := map[string]any{
		"skills":   skills,
		"plugins":  plugins,
		"features": map[string]any{"apps": false},
	}

	if text := strings.TrimSpace(rules); text != "" {
		cfg["developer_instructions"] = text
	}

	events, state, err := k.codexHooks(h.Profile)
	if err != nil {
		return nil, err
	}

	if state == nil {
		state = map[string]any{}
	}

	for _, key := range h.Hooks {
		state[key] = map[string]any{"enabled": false}
	}

	if len(state) > 0 {
		hooks := map[string]any{"state": state}
		maps.Copy(hooks, events)
		cfg["hooks"] = hooks
	}

	if entries := k.Of(Agents); len(entries) > 0 {
		agents := map[string]any{}

		for _, e := range entries {
			file := filepath.Base(e.Path)

			def, err := codexAgent(e, filepath.Join(at, Agents, file))
			if err != nil {
				return nil, err
			}

			agent := map[string]any{"config_file": filepath.Join(dir, Agents, file)}
			if d, ok := def["description"].(string); ok && d != "" {
				agent["description"] = d
			}

			agents[e.Name] = agent
		}

		cfg["agents"] = agents
	}

	return cfg, nil
}

// checkCodex reads each agent and hooks file of a Codex kit where it is found, as its build does: nil when each agent
// file is TOML and each hook is one Codex runs and zmina can trust, else each that is not, by name.
func (k Kit) checkCodex() error {
	_, _, herr := k.codexHooks(nil)

	errs := []error{herr}

	for _, e := range k.Of(Agents) {
		if _, err := codexAgent(e, e.Path); err != nil {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}

// codexAgent is the Codex agent file of e read from path (where it is found, or its copy in a kit dir being built).
func codexAgent(e Entry, path string) (map[string]any, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("kit agents %s: %w", e.Name, err)
	}

	var def map[string]any
	if err := toml.Unmarshal(raw, &def); err != nil {
		return nil, fmt.Errorf("kit agents %s: %s is not a Codex agent file (TOML): %w", e.Name, e.Path, err)
	}

	return def, nil
}
