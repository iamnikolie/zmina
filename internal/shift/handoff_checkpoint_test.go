package shift

import (
	"fmt"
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
	typed := f.typedAfter("designer", "sid-new", 2)
	require.NotEmpty(t, typed)
	assert.Contains(t, typed[0], "in each task's packet that follows. "+acceptFresh, "the restart line says to accept")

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
	assert.True(t, HandedOut(f.s.State, nil, d), "queued for the same session, or on its way to it")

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

// A stale packet whose refresh finds the role's queue full is not lost: the delivery it was handed stays as it was (no new one
// that no line went out for), and once the queue has room the beat hands the new packet, which is accepted, and the rotation
// is rebuilt on it.
func TestStalePacketRefreshWaitsForRoomInAFullQueue(t *testing.T) {
	f, _ := restartBegun(t, 0)
	freshSession(t, f, true)
	f.typedAfter("designer", "sid-new", 2)

	old := *deliveryOf(t, f)
	require.Equal(t, "sid-new", old.Session)

	*f.now = f.now.Add(time.Minute)
	tk, err := f.tk.Get("T-1")
	require.NoError(t, err)
	tk.Title, tk.Updated = "draw the logo in blue", f.now.UTC()
	require.NoError(t, f.tk.Put(tk))

	busyFresh(f)

	rs := f.s.State.Role("designer")
	rs.Inbox = nil
	for i := range inboxMax {
		rs.Inbox = append(rs.Inbox, fmt.Sprintf("message %d", i))
	}

	for range 2 {
		f.s.refreshStalePackets()
	}

	d := *deliveryOf(t, f)
	assert.Equal(t, old.ID, d.ID, "no new delivery while its line cannot be queued")
	assert.Equal(t, old.SentAt, d.SentAt)
	assert.Zero(t, countEvents(f, "designer", "packet-refreshed"))

	// The queue drains: the next beat hands the new packet.
	rs.Inbox = nil
	f.s.Tick()

	nd := deliveryOf(t, f)
	require.NotEqual(t, old.ID, nd.ID)
	assert.Equal(t, 1, countEvents(f, "designer", "packet-refreshed"))
	assert.True(t, HandedOut(f.s.State, nil, nd), "queued for the same session, or on its way to it")

	f.typedAfter("designer", "sid-new", 1)
	nd = deliveryOf(t, f)
	require.Equal(t, "sid-new", nd.Session)

	f.s.By = "designer"
	require.NoError(t, f.s.AcceptTask("T-1", nd.ID))
	f.s.By = "hand"

	f.s.Tick()

	r := lastRotation(t, f, "designer")
	require.False(t, r.Open(), "%+v", r)
	assert.Equal(t, OutcomeRebuilt, r.Closed.Outcome)
}
