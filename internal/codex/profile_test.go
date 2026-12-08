package codex

import (
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"testing"
)

func TestProfileConfig(t *testing.T) {
	home := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(home, "review.config.toml"), []byte(`model = "profile-model"
model_reasoning_effort = "medium"
sandbox_mode = "read-only"
[features]
web_search = true
[mcp_servers."example.net"]
command = "example"
args = ["--stdio"]
`), 0600))
	cfg, err := LoadProfile(home, "review")
	require.NoError(t, err)
	assert.Equal(t, "profile-model", cfg["model"])
	o := Options{Config: cfg, Model: "role-model", Effort: "high", Sandbox: "workspace-write", Approval: "on-request"}
	got := o.threadConfig()
	assert.Equal(t, "role-model", got["model"])
	assert.Equal(t, "high", got["model_reasoning_effort"])
	assert.Equal(t, "workspace-write", got["sandbox_mode"])
	assert.Equal(t, "on-request", got["approval_policy"])
	assert.Equal(t, "default", got["service_tier"], "neither role nor profile names a tier: the normal one, never the global one")
	assert.Equal(t, cfg["mcp_servers"], got["mcp_servers"])
	assert.Equal(t, "profile-model", cfg["model"], "overrides cannot mutate the parsed profile")
	for _, name := range []string{"../review", "review.toml", "missing", "/tmp/other"} {
		_, err := LoadProfile(home, name)
		assert.Error(t, err)
	}
	require.NoError(t, os.WriteFile(filepath.Join(home, "bad.config.toml"), []byte(`secret = "invalid`), 0600))
	_, err = LoadProfile(home, "bad")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "secret")
	cfg, err = LoadProfile(home, "")
	require.NoError(t, err)
	assert.Nil(t, cfg)
}

func TestServiceTier(t *testing.T) {
	assert.Equal(t, "default", Options{}.threadConfig()["service_tier"], "no profile, no role tier")
	fast := map[string]any{"service_tier": "priority"}
	assert.Equal(t, "priority", Options{Config: fast}.threadConfig()["service_tier"], "a profile may opt in")
	assert.Equal(t, "default", Options{Config: fast, ServiceTier: "default"}.threadConfig()["service_tier"], "the role wins over its profile")
	assert.Equal(t, "priority", Options{ServiceTier: "priority"}.threadConfig()["service_tier"])
	assert.Equal(t, "priority", fast["service_tier"], "the parsed profile is not changed")
}

// A seat on the shared daemon runs its commands in the daemon's process, started by whoever started it: L-202, a daemon
// started from the dispatcher's shell made every seat's zmina command the dispatcher's. The seat's thread carries its own
// role and crew in shell_environment_policy.set, which Codex lays over what the process inherits.
func TestSeatEnvWinsOverDaemon(t *testing.T) {
	seat := map[string]string{"ZMINA_ROLE": "dev", "ZMINA_CREW": "/crews/acme/crew.yaml", "HOME": "/home/alex"}
	env := SeatEnv(func(k string) string { return seat[k] })
	assert.Equal(t, map[string]string{"ZMINA_ROLE": "dev", "ZMINA_CREW": "/crews/acme/crew.yaml"}, env, "only zmina's own variables")
	assert.Empty(t, SeatEnv(func(string) string { return "" }), "a variable not set is left out")

	profile := map[string]any{"shell_environment_policy": map[string]any{"inherit": "all", "set": map[string]any{"LANG": "C", "ZMINA_ROLE": "stale"}}}
	got := Options{Config: profile, Env: env}.threadConfig()
	policy, ok := got["shell_environment_policy"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "all", policy["inherit"], "the profile's policy is kept")
	set, ok := policy["set"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, map[string]any{"LANG": "C", "ZMINA_ROLE": "dev", "ZMINA_CREW": "/crews/acme/crew.yaml"}, set, "the seat's own win")
	assert.Equal(t, "stale", profile["shell_environment_policy"].(map[string]any)["set"].(map[string]any)["ZMINA_ROLE"], "the parsed profile is not changed")

	// What a command of the seat sees: the daemon's environment (inherit all), then set over it, as Codex builds it.
	daemon := map[string]string{"ZMINA_ROLE": "dispatcher", "ZMINA_CREW": "/crews/other/crew.yaml", "PATH": "/usr/bin"}
	command := map[string]string{}
	for k, v := range daemon {
		command[k] = v
	}
	for k, v := range set {
		command[k] = v.(string)
	}
	assert.Equal(t, "dev", command["ZMINA_ROLE"], "the seat acts as itself, not as whoever started the daemon")
	assert.Equal(t, "/crews/acme/crew.yaml", command["ZMINA_CREW"])

	_, has := Options{}.threadConfig()["shell_environment_policy"]
	assert.False(t, has, "a bridge without zmina's variables adds no policy")
}
