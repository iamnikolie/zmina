package kit

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// PluginName is the name of the plugin a role's kit dir is: its skills and agents read kit:<name>, in every crew.
const PluginName = "kit"

// Built are the kinds a Claude role's start builds into the kit dir and passes. The rest (hooks, MCP servers,
// settings) are not applied yet: a start refuses a kit that names one (Unbuilt), rather than start the role without it.
var Built = []string{Skills, Agents, Rules}

// CodexBuilt are the kinds a Codex role's start puts into its thread config; its skills, hooks, MCP servers and
// settings are not applied yet, and refuse its start the same way.
var CodexBuilt = []string{Agents, Rules}

// Unbuilt are the kinds the kit names that a start does not apply yet, in the order they are listed.
func (k Kit) Unbuilt() []string {
	built := Built
	if k.Codex {
		built = CodexBuilt
	}

	var out []string

	for _, e := range k.Entries {
		if !slices.Contains(built, e.Kind) && !slices.Contains(out, e.Kind) {
			out = append(out, e.Kind)
		}
	}

	return out
}

// Build makes dir the kit's plugin dir, afresh: .claude-plugin/plugin.json naming the plugin kit, skills/<name>
// linking to the skill folders that won, agents/<name>.md copied from the subagent files that won (place), and
// rules.md, the rules' text joined in their order (empty with none). It is built beside dir and put in its place, so
// what dir held before goes whole: an entry dropped from the kit is gone at the next build, and a subagent's copy is
// as its file reads at that build. dir must be zmina's own: the build removes it.
func Build(dir string, k Kit) error {
	if k.Codex {
		return errors.New("kit: a Codex role's kit is built by BuildCodex")
	}

	return build(dir, k, func(tmp string) error { return fill(tmp, k) })
}

// build checks the kit whole, fills a fresh folder beside dir with it and puts that in dir's place.
func build(dir string, k Kit, fill func(tmp string) error) error {
	if len(k.Missing) > 0 {
		return fmt.Errorf("kit %s %s: in no folder of kit_from", k.Missing[0].Kind, k.Missing[0].Name)
	}

	if kinds := k.Unbuilt(); len(kinds) > 0 {
		return fmt.Errorf("kit %s: not applied by this zmina yet", strings.Join(kinds, ", "))
	}

	if !filepath.IsAbs(dir) || filepath.Dir(dir) == dir {
		return fmt.Errorf("kit dir %q: an absolute dir below the crew's kits/", dir)
	}

	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return err
	}

	tmp, err := os.MkdirTemp(filepath.Dir(dir), "."+filepath.Base(dir)+".build-")
	if err != nil {
		return err
	}

	if err := fill(tmp); err != nil {
		return errors.Join(err, os.RemoveAll(tmp))
	}

	if err := os.RemoveAll(dir); err != nil {
		return errors.Join(err, os.RemoveAll(tmp))
	}

	if err := os.Rename(tmp, dir); err != nil {
		return errors.Join(err, os.RemoveAll(tmp))
	}

	return nil
}

// place puts an entry into the kit dir at to: a skill as a link to its folder, a subagent as a copy of its file, read
// now. Claude Code (2.1.336) loads a plugin's skill folder through a link but skips a subagent file that is one.
func place(e Entry, to string) error {
	if e.Kind != Agents {
		return os.Symlink(e.Path, to)
	}

	raw, err := os.ReadFile(e.Path)
	if err != nil {
		return fmt.Errorf("kit agents %s: %w", e.Name, err)
	}

	return os.WriteFile(to, raw, 0o600)
}

// fill writes the kit into dir, an empty folder.
func fill(dir string, k Kit) error {
	manifest, _ := json.MarshalIndent(map[string]string{
		"name":        PluginName,
		"description": "The skills and subagents this role's crew file gives it (built by zmina at each start)",
	}, "", "  ")

	if err := os.MkdirAll(filepath.Join(dir, ".claude-plugin"), 0o700); err != nil {
		return err
	}

	if err := os.WriteFile(filepath.Join(dir, ".claude-plugin", "plugin.json"), append(manifest, '\n'), 0o600); err != nil {
		return err
	}

	for _, kind := range []string{Skills, Agents} {
		entries := k.Of(kind)
		if len(entries) == 0 {
			continue
		}

		if err := os.MkdirAll(filepath.Join(dir, kind), 0o700); err != nil {
			return err
		}

		for _, e := range entries {
			if err := place(e, filepath.Join(dir, kind, filepath.Base(e.Path))); err != nil {
				return err
			}
		}
	}

	joined, err := k.rulesText()
	if err != nil {
		return err
	}

	return os.WriteFile(filepath.Join(dir, RulesFile), []byte(joined), 0o600)
}

// rulesText is the kit's rules' text joined in their order, read now; empty with none.
func (k Kit) rulesText() (string, error) {
	var rules []string

	for _, e := range k.Of(Rules) {
		raw, err := os.ReadFile(e.Path)
		if err != nil {
			return "", fmt.Errorf("kit rules %s: %w", e.Name, err)
		}

		if text := strings.TrimSpace(string(raw)); text != "" {
			rules = append(rules, text)
		}
	}

	joined := strings.Join(rules, "\n\n")
	if joined != "" {
		joined += "\n"
	}

	return joined, nil
}
