package antigravity

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
