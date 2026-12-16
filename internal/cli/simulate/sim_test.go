package simulate

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSimFaultsFlag(t *testing.T) {
	kinds, err := simFaults("none")
	require.NoError(t, err)
	assert.Empty(t, kinds)
	assert.NotNil(t, kinds, "none is no fault, not every fault")

	_, err = simFaults("ticker-dies,nope")
	assert.ErrorContains(t, err, `no fault "nope"`)
}
