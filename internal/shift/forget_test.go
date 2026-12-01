package shift

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A copy that ends is forgotten, and what it still had queued or failed goes with it, never silently: each line is
// dropped with an event that names it, and its card is closed as dropped. A task's packet among them was lost with
// no word (sim seed 303).
func TestForgottenCopyDropsItsQueueWithAWord(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	allHooked(f)
	f.s.Tick()
	require.NoError(t, f.s.Up("designer#2"))
	f.s.Tick()

	packet := `[zmina T-6] Read handoff packet "/tmp/T-6.json"; before work run: zmina task accept T-6`
	failed := "[dev] look at T-2"

	require.NoError(t, f.s.Queue("designer#2", packet))
	f.s.addFailed("designer#2", Failed{Line: failed, Error: UnclearEnded, At: *f.now})

	require.Equal(t, []string{packet}, f.s.State.Role("designer#2").Inbox, "the packet waits in its queue")
	f.tm.die("designer#2")
	*f.now = f.now.Add(time.Minute)
	f.s.Tick()

	require.NotContains(t, f.s.State.Roles, "designer#2", "a copy is forgotten once down")

	var named []string

	for _, e := range f.ev.list {
		if e.Event == "dropped" && e.Role == "designer#2" {
			named = append(named, e.Detail)
		}
	}

	assert.Equal(t, []string{forgottenQueued + ": " + packet, forgottenFailed + ": " + failed}, named)

	for line, why := range map[string]string{packet: forgottenQueued, failed: forgottenFailed} {
		c := cardOn(t, f, "designer#2", line)
		require.NotNil(t, c.Closed, "card of %q", line)
		assert.Equal(t, ClosedDropped, c.Closed.How, "card of %q", line)
		assert.Equal(t, why, c.Closed.Why, "card of %q", line)
	}
}
