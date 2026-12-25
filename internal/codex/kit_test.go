package codex

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var updateGolden = flag.Bool("update", false, "rewrite internal/codex/testdata/thread-start.golden")

// A role without a kit starts and resumes its thread with the very params it did before kits existed: the golden
// file holds the wire lines of a thread/start and a thread/resume, byte for byte, with a profile and every role setting.
func TestThreadStartWithoutKitIsUnchanged(t *testing.T) {
	home := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(home, "review.config.toml"), []byte(`model = "profile-model"
developer_instructions = "Profile rule."
service_tier = "flex"
[features]
web_search = true
[[skills.config]]
name = "notes"
enabled = false
[mcp_servers."example.net"]
command = "example"
args = ["--stdio"]
`), 0o600))

	profile, err := LoadProfile(home, "review")
	require.NoError(t, err)

	var b bytes.Buffer

	for _, o := range []Options{
		{Dir: "/work/acme", Config: profile, Model: "role-model", Effort: "high", Sandbox: "workspace-write", Approval: "on-request"},
		{Dir: "/work/acme", Config: profile},
		{Dir: "/work/acme"},
	} {
		for _, resume := range []string{"", "thread-1"} {
			r := &runner{o: o, enc: json.NewEncoder(&b), pending: map[int]string{}}
			require.NoError(t, r.startThread(resume))
		}
	}

	path := filepath.Join("testdata", "thread-start.golden")
	if *updateGolden {
		require.NoError(t, os.MkdirAll("testdata", 0o700))
		require.NoError(t, os.WriteFile(path, b.Bytes(), 0o600))
	}

	want, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(want), b.String(), "a role without a kit starts its thread as before; go test ./internal/codex -run %s -update records a meant change", t.Name())
}

// A role with a kit starts and resumes its thread with the kit's thread config laid over its profile: the kit's
// tables merged key by key, its deny-list after the profile's, its developer_instructions after the profile's, its
// other values winning; the role's own model, effort, sandbox, approval and tier still win over both.
func TestKitConfigIsLaidOverTheProfile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "codex-config.json")
	require.NoError(t, os.WriteFile(path, []byte(`{
  "developer_instructions": "Kit rule.",
  "features": {"apps": false},
  "skills": {"bundled": {"enabled": false}, "config": [{"name": "review", "enabled": false}]},
  "plugins": {"_default": {"enabled": false}, "docs@acme.market": {"enabled": false}},
  "agents": {"scout": {"config_file": "/kits/pat/agents/scout.toml"}},
  "model": "kit-model"
}`), 0o600))

	kit, err := LoadKitConfig(path)
	require.NoError(t, err)

	profile := map[string]any{
		"developer_instructions": "Profile rule.",
		"features":               map[string]any{"web_search": true, "apps": true},
		"skills":                 map[string]any{"config": []any{map[string]any{"name": "notes", "enabled": false}}},
		"model":                  "profile-model",
		"service_tier":           "flex",
	}

	for _, resume := range []string{"", "thread-1"} {
		var b bytes.Buffer

		o := Options{Dir: "/work/acme", Config: profile, Kit: kit, Effort: "high", Sandbox: "read-only"}
		r := &runner{o: o, enc: json.NewEncoder(&b), pending: map[int]string{}}
		require.NoError(t, r.startThread(resume))

		var msg struct {
			Method string `json:"method"`
			Params struct {
				Config map[string]any `json:"config"`
			} `json:"params"`
		}
		require.NoError(t, json.Unmarshal(b.Bytes(), &msg))
		assert.Equal(t, map[string]any{
			"developer_instructions": "Profile rule.\n\nKit rule.",
			"features":               map[string]any{"web_search": true, "apps": false},
			"skills": map[string]any{
				"bundled": map[string]any{"enabled": false},
				"config": []any{
					map[string]any{"name": "notes", "enabled": false},
					map[string]any{"name": "review", "enabled": false},
				},
			},
			"plugins":                map[string]any{"_default": map[string]any{"enabled": false}, "docs@acme.market": map[string]any{"enabled": false}},
			"agents":                 map[string]any{"scout": map[string]any{"config_file": "/kits/pat/agents/scout.toml"}},
			"model":                  "kit-model",
			"service_tier":           "flex",
			"model_reasoning_effort": "high",
			"approvals_reviewer":     "user",
			"sandbox_mode":           "read-only",
		}, msg.Params.Config, msg.Method)

		o.Model = "role-model"
		assert.Equal(t, "role-model", o.threadConfig()["model"], "the role's model wins over the kit's")
	}

	assert.Equal(t, map[string]any{"web_search": true, "apps": true}, profile["features"], "the profile is never written through")
	assert.Equal(t, "Profile rule.", profile["developer_instructions"])

	o := Options{Kit: kit}
	assert.Equal(t, "Kit rule.", o.threadConfig()["developer_instructions"], "no profile: the kit's rules alone")
}

// A kit config that is not there, or no JSON object, stops the bridge: a role never starts on part of its kit.
func TestLoadKitConfigRefusesWhatItCannotRead(t *testing.T) {
	cfg, err := LoadKitConfig("")
	require.NoError(t, err)
	assert.Nil(t, cfg)

	dir := t.TempDir()
	_, err = LoadKitConfig(filepath.Join(dir, "gone.json"))
	assert.ErrorContains(t, err, "codex kit config")

	for _, text := range []string{"[1]", "null", "{"} {
		path := filepath.Join(dir, "bad.json")
		require.NoError(t, os.WriteFile(path, []byte(text), 0o600))

		_, err = LoadKitConfig(path)
		assert.ErrorContains(t, err, "not a JSON object", text)
	}
}
