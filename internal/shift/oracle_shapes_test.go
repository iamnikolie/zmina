package shift

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The shapes the simulator's oracle (internal/sim) reads, made by the real code: a line of signals where one signal quotes
// another's id with the pending marker, and a dropped event that is its fixed reason, then the whole line, a colon of its own in
// it.
func TestClosingProductionSignalQuote(t *testing.T) {
	f, _ := nativeFixture(t, crewYAML)
	upNative(t, f, "dispatcher")

	_, err := f.s.Note("dev", "result", false)
	require.NoError(t, err)

	_, err = f.s.Note("reviewer", "investigating S-1 (still pending since Mon 2 Nov 09:00) in the log", false)
	require.NoError(t, err)

	assert.Equal(t, "[zmina] S-1 dev: result · S-2 reviewer: investigating S-1 (still pending since Mon 2 Nov 09:00) in the log "+
		"(zmina S-1 S-2)", f.s.deliver(*f.now))
}

func TestClosingProductionDroppedSuffix(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	require.Empty(t, f.s.requeuePosted("designer", Posted{Line: "/cmd: lost message"}, true))
	require.True(t, f.ev.has("designer", "dropped"))

	for _, ev := range f.ev.list {
		if ev.Event == "dropped" {
			assert.Equal(t, "meant for the conversation that ended, never shown in it: /cmd: lost message", ev.Detail)
		}
	}
}
