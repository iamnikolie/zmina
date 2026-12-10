package move

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/crew"
)

const placeCheckCrew = "home: alpha\nnodes: {alpha: {}, beta: {}}\nroles:\n  dispatcher:\n  dev:\n"

// PlaceCheck answers a refusal, not a panic, to a base or an after that is no hash: both come in the peer's request, and a node that is
// served a short one must stay up.
func TestPlaceCheckRefusesAShortSumWithoutPanicking(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	path := filepath.Join(t.TempDir(), "crew.yaml")
	require.NoError(t, os.WriteFile(path, []byte(placeCheckCrew), 0o600))

	cr, err := crew.Load(path)
	require.NoError(t, err)

	for _, short := range []string{"", "abc"} {
		assert.NotPanics(t, func() {
			_, _, err = PlaceCheck(cr, "dev", "alpha", "beta", short, short)
		}, "base %q", short)
		require.ErrorContains(t, err, "not the one the move was made from", "base %q", short)
		assert.Contains(t, err.Error(), "("+short+")", "the refusal names the base as it came")
	}

	// The file is the base, and the edit it makes is not the one the peer names: the refusal names both sums, whatever the length of the one
	// that came.
	base := crew.SumOf([]byte(placeCheckCrew))

	for _, short := range []string{"", "abc"} {
		assert.NotPanics(t, func() {
			_, _, err = PlaceCheck(cr, "dev", "alpha", "beta", base, short)
		}, "after %q", short)
		require.ErrorContains(t, err, "write the file differently", "after %q", short)
		assert.Contains(t, err.Error(), "not "+short+" that", "the refusal names the after as it came")
	}

	// A sum of the usual length reads as it did: its first twelve characters.
	other := strings.Repeat("a", 64)

	_, _, err = PlaceCheck(cr, "dev", "alpha", "beta", base, other)
	require.ErrorContains(t, err, "not "+other[:12]+" that")
}
