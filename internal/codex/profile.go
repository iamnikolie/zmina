package codex

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"github.com/pelletier/go-toml/v2"
)

var profileName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// LoadProfile reads a modern Codex profile without changing the base config or exposing values in argv.
// App Server has no --profile flag; the returned map is supplied as thread config overrides.
func LoadProfile(home, name string) (map[string]any, error) {
	if name == "" {
		return nil, nil
	}
	if !profileName.MatchString(name) {
		return nil, fmt.Errorf("invalid Codex profile name %q", name)
	}
	if home == "" {
		home = os.Getenv("CODEX_HOME")
	}
	if home == "" {
		userHome, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		home = filepath.Join(userHome, ".codex")
	}
	path := filepath.Join(home, name+".config.toml")
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("codex profile %s: %w", name, err)
	}
	var cfg map[string]any
	if err := toml.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("codex profile %s: invalid TOML", name)
	}
	if _, old := cfg["profiles"]; old {
		return nil, fmt.Errorf("codex profile %s: use top-level config keys, not [profiles.name]", name)
	}
	return cfg, nil
}

// DefaultServiceTier is the tier a Codex seat runs on unless its role or its profile names one. App Server takes
// "default" as the normal tier; without it the seat would inherit the owner's global service_tier (priority is
// Codex's fast mode, twice the price).
const DefaultServiceTier = "default"

// ServiceTier is the tier a seat's thread is started and resumed with: the role's, else its profile's, else the
// default.
func ServiceTier(role string, profile map[string]any) string {
	if role != "" {
		return role
	}
	if t, ok := profile["service_tier"].(string); ok && t != "" {
		return t
	}
	return DefaultServiceTier
}

func (o Options) threadConfig() map[string]any {
	cfg := make(map[string]any, len(o.Config)+len(o.Kit)+6)
	for k, v := range o.Config {
		cfg[k] = v
	}
	overlay(cfg, o.Kit)
	// The seat's own zmina variables win over the App Server process's (Codex sets them after what it inherits), so a seat
	// on the shared daemon runs its commands as itself whatever environment the daemon was started with.
	if len(o.Env) > 0 {
		set := make(map[string]any, len(o.Env))
		for k, v := range o.Env {
			set[k] = v
		}
		overlay(cfg, map[string]any{"shell_environment_policy": map[string]any{"set": set}})
	}
	cfg["service_tier"] = ServiceTier(o.ServiceTier, o.Config)
	// Explicit role settings win over the selected profile, also when resuming a thread.
	for _, p := range [][2]string{{"model", o.Model}, {"model_reasoning_effort", o.Effort}, {"sandbox_mode", o.Sandbox}, {"approval_policy", o.Approval}} {
		if p[1] != "" {
			cfg[p[0]] = p[1]
		}
	}
	return cfg
}

// SeatEnv is the bridge's own $ZMINA_ROLE and $ZMINA_CREW, the ones zmina started the seat's pane with, for Options.Env;
// a variable that is not set is left out.
func SeatEnv(getenv func(string) string) map[string]string {
	env := map[string]string{}
	for _, k := range []string{"ZMINA_ROLE", "ZMINA_CREW"} {
		if v := getenv(k); v != "" {
			env[k] = v
		}
	}
	return env
}

// LoadKitConfig reads the thread config zmina built from a role's kit (its kit dir's codex-config.json): nested JSON
// objects, laid over the profile in every thread/start and thread/resume. A file that is not there or does not read
// stops the bridge: a role never starts on part of its kit. Empty path is no kit.
func LoadKitConfig(path string) (map[string]any, error) {
	if path == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("codex kit config: %w", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil || cfg == nil {
		return nil, fmt.Errorf("codex kit config %s: not a JSON object", path)
	}
	return cfg, nil
}

// overlay lays kit over cfg, the profile's thread config, in place: a table both hold is laid over key by key, a list
// both hold is the profile's then the kit's (a profile's skills.config stays, the kit's deny-list after it), the
// profile's developer_instructions go first and the kit's after them, and any other value of the kit wins. The
// profile's own tables are copied before they change, never written through.
func overlay(cfg, kit map[string]any) {
	for k, v := range kit {
		have, ok := cfg[k]
		if !ok {
			cfg[k] = v
			continue
		}
		switch over := v.(type) {
		case map[string]any:
			if base, ok := have.(map[string]any); ok {
				merged := make(map[string]any, len(base)+len(over))
				for bk, bv := range base {
					merged[bk] = bv
				}
				overlay(merged, over)
				cfg[k] = merged
				continue
			}
		case []any:
			if base, ok := have.([]any); ok {
				cfg[k] = append(append(make([]any, 0, len(base)+len(over)), base...), over...)
				continue
			}
		case string:
			if base, ok := have.(string); ok && k == "developer_instructions" && base != "" && over != "" {
				cfg[k] = base + "\n\n" + over
				continue
			}
		}
		cfg[k] = v
	}
}
