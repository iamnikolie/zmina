package cmd

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// simTestEnv keeps what a run changes in the environment to the test.
func simTestEnv(t *testing.T) {
	t.Helper()

	for _, k := range simEnv {
		t.Setenv(k, "")
	}
}

// A few seeded shifts under every fault hold every invariant. Seed 4 is the partial ledger read: a task file that does
// not read for a while, taken by the go-on tracking as the task closed, lost the go-on owed to a seat that compacted
// while the task was open (step 43, before the tracking kept it through a file that does not read).
func TestSimSeedsHold(t *testing.T) {
	simTestEnv(t)

	for _, seed := range []uint64{4, 3, 204} {
		res, _, err := runSim(filepath.Join(t.TempDir(), "run"), seed, 150, nil, simCrew, false)
		require.NoError(t, err)

		if res.Violation != nil {
			var out bytes.Buffer
			simReport(&out, res, "", "", 20)
			t.Errorf("seed %d:\n%s", seed, out.String())
		}
	}
}

// A seed is the whole input: run twice in the same place, every step leaves the crew's files byte for byte the same.
func TestSimReplaysExactly(t *testing.T) {
	simTestEnv(t)

	base := filepath.Join(t.TempDir(), "run")

	a, _, err := runSim(base, 5, 120, nil, simCrew, false)
	require.NoError(t, err)

	b, _, err := runSim(base, 5, 120, nil, simCrew, false)
	require.NoError(t, err)

	require.Len(t, a.Steps, 120)
	assert.Empty(t, simDiverged(a, b))
}

func TestSimFaultsFlag(t *testing.T) {
	kinds, err := simFaults("none")
	require.NoError(t, err)
	assert.Empty(t, kinds)
	assert.NotNil(t, kinds, "none is no fault, not every fault")

	_, err = simFaults("ticker-dies,nope")
	assert.ErrorContains(t, err, `no fault "nope"`)
}
