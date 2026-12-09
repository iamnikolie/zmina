package antigravity

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/kit"
)

func TestLoadKitConfig(t *testing.T) {
	k, err := LoadKitConfig("")
	require.NoError(t, err)
	assert.Nil(t, k, "no path is no kit")
	assert.Empty(t, k.rules())
	assert.NotNil(t, k.servers(), "no kit still opens a session with an empty list")

	write := func(body string) string {
		path := filepath.Join(t.TempDir(), "antigravity-config.json")
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))

		return path
	}

	k, err = LoadKitConfig(write(`{"rules":"Answer in English.","mcpServers":[
		{"name":"docs","command":"docs-mcp","args":["--stdio"],"env":[{"name":"MODE","value":"ro"}]},
		{"type":"http","name":"search","url":"https://mcp.example.com","headers":[]}]}`))
	require.NoError(t, err)
	assert.Equal(t, "Answer in English.", k.rules())
	require.Len(t, k.servers(), 2)
	assert.JSONEq(t, `{"type":"http","name":"search","url":"https://mcp.example.com","headers":[]}`, string(k.servers()[1]),
		"an entry goes to agy as it stands")

	for body, want := range map[string]string{
		`{"rules":"x","hooks":{}}`:                    `unknown field "hooks"`,
		`[]`:                                          "cannot unmarshal",
		`{"rules":"x"} {"rules":"y"}`:                 "more than one JSON object",
		`{"mcpServers":[{"command":"x"}]}`:            "mcpServers[0]: no name",
		`{"mcpServers":[{"name":"a"}]}`:               "a stdio server with no command",
		`{"mcpServers":[{"type":"http","name":"a"}]}`: "an http server with no url",
		`{"mcpServers":[{"type":"sse","name":"a","url":"https://x"}]}`: `type "sse"`,
		`{"mcpServers":["docs"]}`:                                      "not a JSON object",
	} {
		_, err := LoadKitConfig(write(body))
		assert.ErrorContains(t, err, want, body)
	}

	_, err = LoadKitConfig(filepath.Join(t.TempDir(), "missing.json"))
	assert.ErrorContains(t, err, "antigravity kit config")
}

// What zmina's kit builder writes is what the bridge reads: an empty kit, and one with every kind of server it makes.
func TestLoadKitConfigReadsWhatTheBuilderWrites(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pat")
	require.NoError(t, kit.BuildAntigravity(dir, kit.ResolveAntigravity(nil, kit.Names{}), "zmina"))

	k, err := LoadKitConfig(filepath.Join(dir, kit.AntigravityFile))
	require.NoError(t, err)
	assert.Empty(t, k.rules())
	assert.Empty(t, k.servers())

	path := filepath.Join(t.TempDir(), kit.AntigravityFile)
	require.NoError(t, os.WriteFile(path, []byte(`{"rules": "House rule.\n", "mcpServers": [
		{"name": "bare", "command": "bare-mcp", "args": [], "env": []},
		{"name": "docs", "command": "docs-mcp", "args": ["--port", "0"], "env": [{"name": "A", "value": "1"}]},
		{"type": "http", "name": "search", "url": "https://search.example", "headers": [{"name": "X-Team", "value": "acme"}]}]}`), 0o600))

	k, err = LoadKitConfig(path)
	require.NoError(t, err)
	assert.Len(t, k.servers(), 3)
}
