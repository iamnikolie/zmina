package cmd

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seat rm keeps a role that holds an active task, and the crew file as it was, until --force; the role is gone after it.
func TestSeatRmKeepsARoleThatHoldsATaskUntilForced(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	out, _, err := zm(t, file, "task", "new", "dev", "fix the login form")
	require.NoError(t, err)
	id := strings.Fields(out)[0]

	before := mustRead(t, file)

	_, _, err = zm(t, file, "seat", "rm", "dev")
	require.ErrorContains(t, err, "dev holds "+id)
	assert.Equal(t, before, mustRead(t, file), "the crew file is untouched")

	_, _, err = zm(t, file, "seat", "rm", "dev", "--force")
	require.NoError(t, err)
	assert.NotContains(t, string(mustRead(t, file)), "  dev:")
}

// seat rm keeps a role whose session is up, and the crew file as it was, --force or not: it is put down first.
func TestSeatRmKeepsARoleThatIsUp(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	_, _, err := zm(t, file, "up", "dev")
	require.NoError(t, err)
	require.Eventually(t, func() bool { out, _, _ := zm(t, file, "peek", "dev"); return strings.Contains(out, "claude ") },
		15*time.Second, 50*time.Millisecond)

	before := mustRead(t, file)

	for _, args := range [][]string{{"seat", "rm", "dev"}, {"seat", "rm", "dev", "--force"}} {
		_, _, err = zm(t, file, args...)
		require.ErrorContains(t, err, "zmina down dev first", args)
		assert.Equal(t, before, mustRead(t, file), "the crew file is untouched: %v", args)
	}

	_, _, err = zm(t, file, "down", "dev")
	require.NoError(t, err)

	_, _, err = zm(t, file, "seat", "rm", "dev")
	require.NoError(t, err)
	assert.NotContains(t, string(mustRead(t, file)), "  dev:")
}
