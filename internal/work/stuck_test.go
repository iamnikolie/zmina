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
		"drop all.":               {"W-1", "W-2", "W-3"},
		"drop W-2":                {"W-2"},
		"Drop w-1, w-3":           {"W-1", "W-3"},
		"drop W-1 and W-3":        {"W-1", "W-3"},
		"drop all except W-2":     {"W-1", "W-3"},
		"drop all but W-2, W-3":   {"W-1"},
		"keep W-2, drop the rest": {"W-1", "W-3"},
		"keep all but W-3":        {"W-3"},
		"keep W-1 drop W-2":       {"W-2"},
		// Whatever it cannot read keeps: a negation, a word of more, an unlisted id, a mix.
		"don't drop all":                       nil,
		"do not drop all, only W-3":            nil,
		"never drop all":                       nil,
		"Drop all? No, keep all":               nil,
		"no, don't drop all of them, keep W-3": nil,
		"drop none":                            nil,
		"drop nothing":                         nil,
		"Drop w-1, w-3 please":                 nil,
		"drop all except W-9":                  nil,
		"keep W-1 drop W-1":                    nil,
		"drop W-9":                             nil,
		"W-2":                                  nil,
		"не знаю":                              nil,
		"":                                     nil,
		"drop W-2x":                            nil,
		"drop all keep all":                    nil,
	} {
		assert.Equal(t, want, StuckDrops(listed, answer), answer)
	}
}
