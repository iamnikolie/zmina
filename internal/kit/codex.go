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

// CodexAdminSkills is the admin skills root Codex loads beside a Codex home's (the skills/ of its system config folder,
// /etc/codex on Unix): a kit switches its skills off too.
const CodexAdminSkills = "/etc/codex/skills"

// CodexHome is what a Codex role would get from outside its kit and its thread config switches off: the skills of its
// Codex home, of the user's ~/.agents/skills and of the admin root, and the plugins its Codex home's config.toml enables.
type CodexHome struct {
	// Skills are in name order, then by file; a SKILL.md two roots reach is one skill.
	Skills  []CodexSkill
	Plugins []string
	// Hooks are the state keys of the hooks its hooks.json and config.toml give every thread (readGlobalHooks), each
	// switched off in the kit's thread.
	Hooks []string
	// Profile counts, by event, the hook groups the role's profile gives its thread before the kit's: the kit's own
	// hooks are keyed after them.
	Profile map[string]int
}

// ReadCodexHome reads what home (a Codex home), agents (the user's ~/.agents/skills) and admin (CodexAdminSkills) give
// a thread outside its kit: every skill Codex finds below home/skills, agents and admin, named as Codex names it
// (codexSkills; the dot folders, Codex's bundled .system among them, left to skills.bundled), each plugin home's
// config.toml enables, and every hook its hooks.json and config.toml give (readGlobalHooks). A folder or file that is
// not there gives nothing; a config.toml or hooks.json that cannot be read is an error.
func ReadCodexHome(home, agents, admin string) (CodexHome, error) {
	var h CodexHome

	seen := map[string]bool{}

	for _, dir := range []string{filepath.Join(home, "skills"), agents, admin} {
		skills, err := codexSkills(dir)
		if err != nil {
			return CodexHome{}, err
		}

		for _, sk := range skills {
			if !seen[sk.File] {
				seen[sk.File] = true
				h.Skills = append(h.Skills, sk)
			}
		}
	}

	slices.SortFunc(h.Skills, func(a, b CodexSkill) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}

		return strings.Compare(a.File, b.File)
	})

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

// BuildCodex makes dir a Codex role's kit dir, afresh as Build does: skills/<name> linking to the skill folders that won
// (a start links them into the dir it runs in: LinkSkills), agents/<name>.toml copied from the Codex agent files that
// won, rules.md, and CodexFile, the thread config its bridge lays over the profile (CodexConfig).
func BuildCodex(dir string, k Kit, h CodexHome) error {
	if !k.codex() {
		return errors.New("kit: a Claude or Antigravity role's kit is not built by BuildCodex")
	}

	return build(dir, k, func(tmp string) error {
		for _, kind := range []string{Skills, Agents} {
			entries := k.Of(kind)
			if len(entries) == 0 {
				continue
			}

			if err := os.MkdirAll(filepath.Join(tmp, kind), 0o700); err != nil {
				return err
			}

			for _, e := range entries {
				if err := place(e, filepath.Join(tmp, kind, filepath.Base(e.Path))); err != nil {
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
// nested JSON objects (never dotted keys: a plugin's marketplace name may hold a dot): every skill of h off (codexDeny),
// Codex's bundled skills off, every plugin h enables off by name and the rest by _default, the ChatGPT apps off (with
// them their tools and the recommended plugins), the rules as developer_instructions (after the profile's, laid over by
// the bridge), each subagent as agents.<name>, and under hooks the kit's hooks by event, each trusted by its hash, and
// every hook of h switched off (hooks.state).
func (k Kit) codexConfig(dir, at, rules string, h CodexHome) (map[string]any, error) {
	own, err := codexSkills(filepath.Join(at, Skills))
	if err != nil {
		return nil, err
	}

	skills := map[string]any{"bundled": map[string]any{"enabled": false}}
	if deny := codexDeny(h.Skills, own); len(deny) > 0 {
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

			// The copy is what the thread reads: the rule is held to it, not to the read Check made before it.
			def, err := codexAgent(e, filepath.Join(at, Agents, file))
			if err != nil {
				return nil, err
			}

			if err := errors.Join(refusedAgent(e, def)...); err != nil {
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

// codexDeny are the skills.config entries that switch off every skill of the Codex home (home) and none of the kit's
// own (own), each a skill the role's thread would see from outside its kit. Codex tells skills apart by their SKILL.md's
// real path, and an entry by name switches off every skill of that name: so a skill of the home that is one of the
// kit's (the kit names a skill of ~/.agents/skills, say) is left on, one with a kit skill's name but another file is
// switched off by its file, and every other one by its name, each name once.
func codexDeny(home, own []CodexSkill) []any {
	files, names := map[string]bool{}, map[string]bool{}
	for _, s := range own {
		files[s.File], names[s.Name] = true, true
	}

	var deny []any

	denied := map[string]bool{}

	for _, s := range home {
		switch {
		case files[s.File]:
		case names[s.Name]:
			deny = append(deny, map[string]any{"path": s.File, "enabled": false})
		case !denied[s.Name]:
			denied[s.Name] = true
			deny = append(deny, map[string]any{"name": s.Name, "enabled": false})
		}
	}

	return deny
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
