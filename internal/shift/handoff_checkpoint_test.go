package shift

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/registry"
)

// busyFresh puts the fresh session of designer at work, as a session that goes on reviewing is.
func busyFresh(f fix) {
	f.rg.byPID[f.tm.up["designer"]] = &registry.Session{Status: "busy", StatusUpdatedAt: f.now.UnixMilli(), SessionID: "sid-new"}
}

// The fresh session of a restart_at rotation saves a checkpoint before it accepts the packet it was handed (it works on, and
// writes its note as it goes). That checkpoint is its own note, not a change of the task: the packet stays current, its accept
// is not refused, and the rotation closes rebuilt at the next beat. Before, the accept was refused as "task changed", and
// the rotation stayed open for as long as the session kept busy (17 minutes, until the dispatcher nudged it by hand).
func TestFreshSessionAcceptsItsPacketAfterItsOwnCheckpoint(t *testing.T) {
	f, _ := restartBegun(t, 0)
	freshSession(t, f, true)
	f.typedAfter("designer", "sid-new", 2)

	d := *deliveryOf(t, f)
	require.Equal(t, "sid-new", d.Session, "the packet went to the fresh session")
	require.True(t, d.AcceptedAt.IsZero())

	// It saves its checkpoint first, then goes on at work: the beats see it busy, and wait.
	*f.now = f.now.Add(2 * time.Minute)
	f.note(t, "T-1", *f.now)
	busyFresh(f)

	for range 3 {
		*f.now = f.now.Add(time.Minute)
		f.s.Tick()
	}

	assert.Equal(t, d.ID, deliveryOf(t, f).ID, "a checkpoint leaves the packet current: no new one is handed")
	assert.Zero(t, countEvents(f, "designer", "packet-refreshed"))

	f.s.By = "designer"
	require.NoError(t, f.s.AcceptTask("T-1", d.ID), "the packet it was handed is accepted after its own checkpoint")
	f.s.By = "hand"

	f.s.Tick()

	r := lastRotation(t, f, "designer")
	require.False(t, r.Open(), "the rotation does not wait for a hand to nudge it: %+v", r)
	assert.Equal(t, OutcomeRebuilt, r.Closed.Outcome)
	assert.Contains(t, r.Closed.Confirmed, "T-1 packet accepted")
}

// A change of the task other than its checkpoint makes the packet the fresh session holds stale: its accept is refused, and
// the beat hands the task again by itself, to the same session, without waiting for anyone to ask for a new packet. The new
// packet is accepted, and the rotation is rebuilt on it.
func TestStalePacketOfALiveSessionIsHandedAgainByTheBeat(t *testing.T) {
	f, _ := restartBegun(t, 0)
	freshSession(t, f, true)
	f.typedAfter("designer", "sid-new", 2)

	old := *deliveryOf(t, f)
	require.Equal(t, "sid-new", old.Session)

	// The dispatcher edits the task (a new title) before the session accepted.
	*f.now = f.now.Add(time.Minute)
	tk, err := f.tk.Get("T-1")
	require.NoError(t, err)
	tk.Title, tk.Updated = "draw the logo in blue", f.now.UTC()
	require.NoError(t, f.tk.Put(tk))

	f.s.By = "designer"
	err = f.s.AcceptTask("T-1", old.ID)
	f.s.By = "hand"
	require.ErrorContains(t, err, "task changed")

	busyFresh(f)
	f.s.Tick()

	d := deliveryOf(t, f)
	require.NotEqual(t, old.ID, d.ID, "a new packet was handed")
	assert.Equal(t, 1, countEvents(f, "designer", "packet-refreshed"))
	assert.Contains(t, f.s.State.Role("designer").Inbox, d.Line, "queued for the same session")

	// Handed once: the next beats have a current packet and hand nothing more.
	f.s.Tick()
	assert.Equal(t, 1, countEvents(f, "designer", "packet-refreshed"))

	// The session takes the new line and accepts it.
	f.typedAfter("designer", "sid-new", 1)
	d = deliveryOf(t, f)
	require.Equal(t, "sid-new", d.Session)

	f.s.By = "designer"
	require.NoError(t, f.s.AcceptTask("T-1", d.ID))
	f.s.By = "hand"

	f.s.Tick()

	r := lastRotation(t, f, "designer")
	require.False(t, r.Open(), "%+v", r)
	assert.Equal(t, OutcomeRebuilt, r.Closed.Outcome)
}

// The restart line tells the fresh session to accept each packet itself, whatever an earlier session did.
func TestRestartLineSaysTheFreshSessionAccepts(t *testing.T) {
	line := restartLineFor("context 228k over restart_at 180k", "T-1 58c1e59172f3", "")
	assert.True(t, strings.HasSuffix(line, "in each task's packet that follows. "+acceptFresh), line)
	assert.Contains(t, acceptFresh, "even if an earlier session accepted the task")
	assert.NotContains(t, restartLineFor("task done: T-1", "", "T-1"), acceptFresh, "no packet follows a restart after a task")
}
