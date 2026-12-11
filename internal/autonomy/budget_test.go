package autonomy

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBudgetAcrossRestartAndMidnight(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 1, 1, 23, 59, 0, 0, time.FixedZone("local", 7200))
	first := Charge{At: now, Unit: "task/T-1", By: "dev"}
	require.NoError(t, Reserve(dir, 1, first))
	require.NoError(t, Reserve(dir, 1, first))
	other := Charge{At: now, Unit: "effect/T-1/publish", By: "qa"}
	require.ErrorContains(t, Reserve(dir, 1, other), "exhausted")
	other.At = now.Add(time.Minute)
	require.NoError(t, Reserve(dir, 1, other))
	day, err := Read(dir, now)
	require.NoError(t, err)
	require.Len(t, day.Charges, 1)
	require.NoError(t, os.WriteFile(name(dir, day.Date), []byte("{}"), 0600))
	require.ErrorContains(t, Reserve(dir, 1, first), "invalid")
	require.NoError(t, Reserve(dir, 0, first))
}
