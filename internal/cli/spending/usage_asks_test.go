package spending

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A crew where no role asked and none has a budget says nothing of asks.
func TestUsageSaysNoAsksWhenNone(t *testing.T) {
	file := testCrew(t, "  dev:\n")

	out, _, err := zm(t, file, "usage")
	require.NoError(t, err)
	assert.NotContains(t, out, "Asks to the owner")
}
