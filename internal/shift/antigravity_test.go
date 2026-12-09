package shift

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An Antigravity seat is refused at its start until its bridge is in zmina: no pane, no state of a start.
func TestAnAntigravitySeatIsRefusedUntilItsBridgeIsBuilt(t *testing.T) {
	f := fixtureWith(t, crewYAML+"  architect:\n    runtime: antigravity\n    model: test-model-high\n")

	err := f.s.Up("architect")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "architect: runtime antigravity: the bridge is not built yet")
	assert.Empty(t, f.tm.starts, "nothing half-starts")
	assert.False(t, f.s.State.Role("architect").Up)

	require.NoError(t, f.s.Up("designer"), "a Claude seat beside it starts as before")
}
