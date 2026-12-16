package meshing_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/meshing"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
)

// strict is off until the owner says so, is kept, shows in zmina node ls, and a peer that said terminal_v2 shows it.
func TestNodeStrictSwitch(t *testing.T) {
	def, _ := nodeHome(t)

	out, _, err := zm(t, def, "node", "strict")
	require.NoError(t, err)
	assert.Equal(t, "strict requests: off\n", out)

	out, _, err = zm(t, def, "node", "strict", "on")
	require.NoError(t, err)
	assert.Contains(t, out, "strict requests: on")

	out, _, err = zm(t, def, "node", "strict")
	require.NoError(t, err)
	assert.Equal(t, "strict requests: on\n", out)

	out, _, err = zm(t, def, "node", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "node laptop · owner · strict requests · crews: ")

	out, _, err = zm(t, def, "node", "ls", "--json")
	require.NoError(t, err)
	assert.Contains(t, out, `"strict_requests":true`)

	_, _, err = zm(t, def, "node", "strict", "maybe")
	require.ErrorContains(t, err, `strict is on or off, not "maybe"`)

	out, _, err = zm(t, def, "node", "strict", "off")
	require.NoError(t, err)
	assert.Contains(t, out, "strict requests: off")

	out, _, err = zm(t, def, "node", "ls")
	require.NoError(t, err)
	assert.NotContains(t, out, "strict")
}

// A node's own event lands in the log of every crew on the machine.
func TestNodeEventReachesEveryCrew(t *testing.T) {
	def, ops := nodeHome(t)

	meshing.NodeEvent("terminal-unbound", "took crew/status from owner")

	for _, file := range []string{def, ops} {
		c, err := crew.Load(file)
		require.NoError(t, err)

		evs, err := cli.EventLog(c).Read(events.Filter{})
		require.NoError(t, err)
		require.Len(t, evs, 1, file)
		assert.Equal(t, "terminal-unbound", evs[0].Event)
		assert.Equal(t, "mesh", evs[0].By)
		assert.Equal(t, "took crew/status from owner", evs[0].Detail)
	}
}
