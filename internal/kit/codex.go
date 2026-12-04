package kit

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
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
}

// ReadCodexHome reads what home (a Codex home) and agents (the user's ~/.agents/skills) give a thread outside its kit:
// each skill folder's name (its SKILL.md's name:, else the folder's), the dot folders (Codex's bundled .system) left to
// skills.bundled, and each plugin home's config.toml enables. A folder or file that is not there gives nothing.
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

	plugins, err := enabledPlugins(filepath.Join(home, "config.toml"))
	if err != nil {
		return CodexHome{}, err
	}

	h.Plugins = plugins

	return h, nil
}

// skillNames are the skills of a Codex skills folder: each folder (or link to one) holding a SKILL.md.
func skillNames(dir string) ([]string, error) {
	items, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("codex skills %s: %w", dir, err)
	}

	var names []string

	for _, it := range items {
		if strings.HasPrefix(it.Name(), ".") {
			continue
		}

		file := filepath.Join(dir, it.Name(), "SKILL.md")
		if st, err := os.Stat(file); err != nil || !st.Mode().IsRegular() {
			continue
		}

		names = append(names, skillName(file, it.Name()))
	}

	return names, nil
}

// skillName is the name: of a SKILL.md's front matter, else fallback (its folder's name), which Codex goes by too.
func skillName(file, fallback string) string {
	raw, err := os.ReadFile(file)
	if err != nil {
		return fallback
	}

	lines := strings.Split(string(raw), "\n")
	if strings.TrimSpace(lines[0]) != "---" {
		return fallback
	}

	for _, line := range lines[1:] {
		line = strings.TrimSpace(line)
		if line == "---" {
			break
		}

		if v, ok := strings.CutPrefix(line, "name:"); ok {
			if v = strings.Trim(strings.TrimSpace(v), `"'`); v != "" {
				return v
			}
		}
	}

	return fallback
}

// enabledPlugins are the plugins a Codex config.toml enables by name ([plugins."<name>"] enabled = true), sorted.
func enabledPlugins(path string) ([]string, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("codex config %s: %w", path, err)
	}

	var cfg struct {
		Plugins map[string]struct {
			Enabled bool `toml:"enabled"`
		} `toml:"plugins"`
	}

	if err := toml.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("codex config %s: invalid TOML: %w", path, err)
	}

	var names []string

	for name, p := range cfg.Plugins {
		if p.Enabled {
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
// profile's, laid over by the bridge), and each subagent as agents.<name>.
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

	if entries := k.Of(Agents); len(entries) > 0 {
		agents := map[string]any{}

		for _, e := range entries {
			file := filepath.Base(e.Path)

			raw, err := os.ReadFile(filepath.Join(at, Agents, file))
			if err != nil {
				return nil, fmt.Errorf("kit agents %s: %w", e.Name, err)
			}

			var def map[string]any
			if err := toml.Unmarshal(raw, &def); err != nil {
				return nil, fmt.Errorf("kit agents %s: %s is not a Codex agent file (TOML): %w", e.Name, e.Path, err)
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
