package cmd

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBypassCommand(t *testing.T) {
	file := testCrew(t, "  dev: {}\n  quiet: {args: [--permission-mode, dontAsk]}\n  loud: {args: [--dangerously-skip-permissions]}\n")

	modes := func() map[string]string {
		out, _, err := zm(t, file, "bypass", "--json")
		require.NoError(t, err)

		var v struct {
			Machine string
			Roles   []struct{ Role, Mode string }
		}
		require.NoError(t, json.Unmarshal([]byte(out), &v))

		got := map[string]string{"machine": v.Machine}
		for _, r := range v.Roles {
			got[r.Role] = r.Mode
		}

		return got
	}

	got := modes()
	assert.Equal(t, "own", got["dev"])

	_, _, err := zm(t, file, "bypass", "off")
	require.NoError(t, err)

	got = modes()
	assert.Equal(t, "off", got["machine"])
	assert.Equal(t, "off", got["dev"])
	assert.Equal(t, "off", got["loud"], "also one whose args ask for bypass")
	assert.Equal(t, "own", got["quiet"])

	_, _, err = zm(t, file, "bypass", "on")
	require.NoError(t, err)
	got = modes()
	assert.Equal(t, "on", got["dev"])
	assert.Equal(t, "own", got["loud"])
	assert.Equal(t, "own", got["quiet"])

	t.Setenv("ZMINA_ROLE", "dev")
	_, _, err = zm(t, file, "bypass", "off")
	require.Error(t, err, "the owner's alone")
	t.Setenv("ZMINA_ROLE", "")
	assert.Equal(t, "on", modes()["machine"])

	_, _, err = zm(t, file, "bypass", "--clear")
	require.NoError(t, err)
	assert.Empty(t, modes()["machine"])
	assert.Equal(t, "own", modes()["dev"])

	for _, args := range [][]string{{"bypass", "maybe"}, {"bypass", "on", "--clear"}, {"bypass", "--now"}} {
		_, _, err = zm(t, file, args...)
		require.Error(t, err, args)
	}

	raw, err := os.ReadFile(mustCrew(t, file).Layout().Events())
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"event":"bypass"`)
}
