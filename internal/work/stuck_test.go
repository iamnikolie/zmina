package work

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestStuckDrops(t *testing.T) {
	listed := []string{"W-1", "W-2", "W-3"}

	for answer, want := range map[string][]string{
		StuckKeepAll:              nil,
		StuckDropAll:              {"W-1", "W-2", "W-3"},
		"drop W-2":                {"W-2"},
		"Drop w-1, w-3 please":    {"W-1", "W-3"},
		"drop all except W-2":     {"W-1", "W-3"},
		"keep W-2, drop the rest": {"W-1", "W-3"},
		"keep all but W-3":        {"W-3"},
		"keep W-1 drop W-2":       {"W-2"},
		"drop W-9":                nil,
		"W-2":                     nil,
		"не знаю":                 nil,
		"":                        nil,
		"drop W-2x":               nil,
	} {
		assert.Equal(t, want, StuckDrops(listed, answer), answer)
	}
}
