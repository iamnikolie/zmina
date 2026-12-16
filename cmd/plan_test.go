package cmd

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPlanSkipAndCompare(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	_, _, err := zm(t, file, "task", "new", "dev", "Prepare a guide for visitors")
	require.NoError(t, err)
	out, _, err := zm(t, file, "plan", "skip", "PREPARE a guide  for visitors")
	require.NoError(t, err)
	require.Contains(t, out, "T-1")
	out, _, err = zm(t, file, "plan", "compare", "../examples/overnight.json", "--from", "2026-01-01T03:00:00Z", "--deadline", "2026-01-01T08:00:00Z")
	require.NoError(t, err)
	require.Contains(t, out, "04:40:00Z")
	require.Contains(t, out, "missing evidence for read")
}
