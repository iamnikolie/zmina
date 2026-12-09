package kit

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
)

// The files a role's kit dir holds for its hooks: hooks/hooks.json, where Claude Code reads a plugin's hooks.
const (
	HooksDir  = "hooks"
	HooksFile = "hooks.json"
)

// read decodes an entry's file as one JSON object.
func read(e Entry) (map[string]any, error) {
	raw, err := os.ReadFile(e.Path)
	if err != nil {
		return nil, fmt.Errorf("kit %s %s: %w", e.Kind, e.Name, err)
	}

	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return nil, fmt.Errorf("kit %s %s: %s is not a JSON object", e.Kind, e.Name, e.Path)
	}

	return obj, nil
}

// Hooks are the kit's hooks files joined: each is a Claude Code hooks file ({"hooks": {"<event>": [<group>, ...]}}, as
// a plugin's hooks/hooks.json), and an event's groups are every file's groups for it, in the kit's order (kit_base's
// first). Nil for a kit with none. A file that is not one, or names no hook, is an error naming it.
func (k Kit) Hooks() (map[string][]any, error) {
	var out map[string][]any

	for _, e := range k.Of(Hooks) {
		obj, err := read(e)
		if err != nil {
			return nil, err
		}

		events, ok := obj["hooks"].(map[string]any)
		if !ok || len(events) == 0 {
			return nil, fmt.Errorf(`kit hooks %s: %s names no hook: {"hooks": {"<event>": [...]}}`, e.Name, e.Path)
		}

		if out == nil {
			out = map[string][]any{}
		}

		for _, event := range slices.Sorted(maps.Keys(events)) {
			groups, ok := events[event].([]any)
			if !ok {
				return nil, fmt.Errorf("kit hooks %s: %s: %s is not a list of hook groups", e.Name, e.Path, event)
			}

			out[event] = append(out[event], groups...)
		}
	}

	return out, nil
}

// MCP are the kit's MCP server files joined: each is an MCP config ({"mcpServers": {"<name>": {...}}}), and a server
// is named in one file only: two files naming the same server, a file that is not one or names none, are errors. Nil
// for a kit with none.
func (k Kit) MCP() (map[string]any, error) {
	var out map[string]any

	from := map[string]string{}

	for _, e := range k.Of(MCP) {
		obj, err := read(e)
		if err != nil {
			return nil, err
		}

		servers, ok := obj["mcpServers"].(map[string]any)
		if !ok || len(servers) == 0 {
			return nil, fmt.Errorf(`kit mcp %s: %s names no server: {"mcpServers": {"<name>": {...}}}`, e.Name, e.Path)
		}

		if out == nil {
			out = map[string]any{}
		}

		for _, name := range slices.Sorted(maps.Keys(servers)) {
			if other, ok := from[name]; ok {
				return nil, fmt.Errorf("kit mcp %s: server %s is in kit mcp %s too; name it in one", e.Name, name, other)
			}

			from[name], out[name] = e.Name, servers[name]
		}
	}

	return out, nil
}

// Overlap is a settings key more than one of the kit's settings fragments sets: the last of them gives it.
type Overlap struct {
	Key string `json:"key"`
	// By are the fragments that set it, in the kit's order; the last gives it.
	By []string `json:"by"`
}

// Settings are the kit's settings fragments merged: each a JSON object of Claude Code settings, its keys set in the
// kit's order, so a key a later fragment sets too (the role's own after kit_base's) is the later one's (Overlap). By
// names the fragment each key comes from. Nil values for a kit with none; a fragment that is not an object is an error.
func (k Kit) Settings() (values map[string]any, by map[string]string, overlaps []Overlap, err error) {
	setBy := map[string][]string{}

	for _, e := range k.Of(Settings) {
		obj, err := read(e)
		if err != nil {
			return nil, nil, nil, err
		}

		if values == nil {
			values, by = map[string]any{}, map[string]string{}
		}

		for key, v := range obj {
			values[key], by[key] = v, e.Name
			setBy[key] = append(setBy[key], e.Name)
		}
	}

	for _, key := range slices.Sorted(maps.Keys(setBy)) {
		if len(setBy[key]) > 1 {
			overlaps = append(overlaps, Overlap{Key: key, By: setBy[key]})
		}
	}

	return values, by, overlaps, nil
}

// Check reads the kit's files as a start would, and changes nothing: a Claude kit's hooks, MCP server and settings
// files, a Codex kit's agent and hooks files, an Antigravity kit's MCP server files as its bridge is given them
// (antigravityMCP); the kinds it does not apply yet are Unbuilt's. Nil when each is well formed and sets no key the
// rule refuses (Refused), else what is wrong with them, each naming its kind and name. Build, kit show and doctor all
// go by it.
func (k Kit) Check() error {
	switch k.Runtime {
	case RuntimeCodex:
		return errors.Join(k.checkCodex(), k.Refused())
	case RuntimeAntigravity:
		_, merr := k.antigravityMCP()
		_, herr := k.AntigravityHooks("zmina", "kit")

		return errors.Join(herr, merr)
	}

	_, herr := k.Hooks()
	_, merr := k.MCP()
	_, _, _, serr := k.Settings()

	return errors.Join(herr, merr, serr, k.Refused())
}

// PluginsKey is the settings key that turns plugins on by name: a kit's settings may not set it (Refused), as a kit
// role gets the plugin kit and Claude Code's own, no other.
const PluginsKey = "enabledPlugins"
