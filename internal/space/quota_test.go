package space

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUsageFitsTheUsablePartOfTheBudget(t *testing.T) {
	const budget = 100 << 20

	usable := Usable(budget)
	assert.Equal(t, int64(budget-budget*5/100), usable)

	u := Usage{Live: usable - 10}
	assert.NoError(t, u.Fits("acme", budget, 10), "up to the usable part")

	err := u.Fits("acme", budget, 11)

	var qe *QuotaError
	require.ErrorAs(t, err, &qe)
	assert.Contains(t, err.Error(), "space acme is full for this")

	assert.Equal(t, 80, Usage{Live: usable * 8 / 10, History: 1}.Percent(budget))
	assert.Equal(t, int64(10+20+30+40), Usage{Live: 10, History: 20, Staging: 30, Journal: 40}.Total())
}

func TestSizes(t *testing.T) {
	for in, want := range map[string]int64{"2G": 2 << 30, "2GiB": 2 << 30, "500M": 500 << 20, "500 MB": 500 << 20, "1024": 1024, "3k": 3 << 10} {
		got, err := ParseSize(in)
		require.NoError(t, err, in)
		assert.Equal(t, want, got, in)
	}

	for _, in := range []string{"", "G", "-1", "2X", "1.5G"} {
		_, err := ParseSize(in)
		assert.Error(t, err, in)
	}

	assert.Equal(t, "20 MiB", FormatSize(MaxFile))
	assert.Equal(t, "2 GiB", FormatSize(DefaultBudget))
	assert.Equal(t, "1.5 KiB", FormatSize(1536))
	assert.Equal(t, "12 B", FormatSize(12))
}
