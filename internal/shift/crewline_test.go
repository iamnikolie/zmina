package shift

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestCrewLineStages: a line from a role on another node is queued, then submitted once it went to its role, and
// read only on the role's own ack: the owner's ack on its behalf records no read.
func TestCrewLineStages(t *testing.T) {
	f, _ := nativeFixture(t, crewYAML)
	upNative(t, f, "designer")
	upNative(t, f, "dispatcher")

	queue := func(marker string) string {
		id, err := f.s.QueueTrackedFrom("designer", "from dev@alpha: q", Facts{From: "dev@alpha"})
		require.NoError(t, err)
		require.NotEmpty(t, id)
		f.s.BindMessage(marker, id)
		f.s.MessageStage(marker, "queued")

		return id
	}

	first := queue(CrewPrefix + "alpha-1")
	assert.Contains(t, f.s.State.MessageStages[CrewPrefix+"alpha-1"], "queued")
	assert.NotContains(t, f.s.State.MessageStages[CrewPrefix+"alpha-1"], "submitted", "still queued")

	f.s.DeliverTo("designer")
	assert.Contains(t, f.s.State.MessageStages[CrewPrefix+"alpha-1"], "submitted", "it went to its role")

	acked, _ := f.s.AckLines([]string{first}, false, "designer", "hand")
	assert.Equal(t, []string{first}, acked)
	assert.NotContains(t, f.s.State.MessageStages[CrewPrefix+"alpha-1"], "read", "the owner's ack is not the role's read")

	second := queue(CrewPrefix + "alpha-2")
	f.s.DeliverTo("designer")

	acked, _ = f.s.AckLines([]string{second}, false, "designer", "designer")
	assert.Equal(t, []string{second}, acked)
	assert.Contains(t, f.s.State.MessageStages[CrewPrefix+"alpha-2"], "read")
	assert.NotContains(t, f.s.State.MessageStages, TellPrefix+"alpha-2")
}

// TestAcksSaysWhetherALineCarriesAnAckID: a role on its own channel acks; one up from an earlier zmina acks only once
// restarted; a role whose lines are typed never does.
func TestAcksSaysWhetherALineCarriesAnAckID(t *testing.T) {
	f, _ := nativeFixture(t, crewYAML)
	upNative(t, f, "designer")

	now, ever := f.s.Acks("designer")
	assert.True(t, now)
	assert.True(t, ever)

	f.s.State.Role("designer").Inbound = false
	now, ever = f.s.Acks("designer")
	assert.False(t, now, "up from an earlier zmina")
	assert.True(t, ever, "restarted, it acks")

	f.s.Crew.Delivery = "tmux"
	_, ever = f.s.Acks("designer")
	assert.False(t, ever, "its lines are typed")

	now, ever = f.s.Acks("nobody")
	assert.False(t, now || ever)
}

// TestAdmissionDropsALineAtDelivery: a line taken from a crew line goes only while Admitted lets it; one it no longer
// lets go is dropped with why, its ack id with it, and the lines around it still go.
func TestAdmissionDropsALineAtDelivery(t *testing.T) {
	f, _ := nativeFixture(t, crewYAML)

	asked := map[string]int{}
	f.s.Admitted = func(_ *Shift, marker string) (string, bool) {
		asked[marker]++
		if marker == CrewPrefix+"alpha-2" {
			return "refused at delivery: revoked", false
		}

		return "", false
	}

	kept, err := f.s.QueueTrackedFrom("designer", "from dev@alpha/web: kept", Facts{From: "dev@alpha/web"})
	require.NoError(t, err)
	f.s.BindMessage(CrewPrefix+"alpha-1", kept)

	dropped, err := f.s.QueueTrackedFrom("designer", "from dev@alpha/web: dropped", Facts{From: "dev@alpha/web"})
	require.NoError(t, err)
	f.s.BindMessage(CrewPrefix+"alpha-2", dropped)

	plain, err := f.s.QueueTrackedFrom("designer", "a line of this crew", Facts{From: "dev"})
	require.NoError(t, err)

	f.s.pruneAdmission("designer")()

	in := f.s.State.Role("designer").Inbox
	require.Len(t, in, 2)
	assert.Contains(t, in[0], "kept")
	assert.Contains(t, in[1], "a line of this crew")
	assert.NotContains(t, f.s.State.Acks, dropped)
	assert.Contains(t, f.s.State.Acks, kept)
	assert.Contains(t, f.s.State.Acks, plain)
	assert.Equal(t, map[string]int{CrewPrefix + "alpha-1": 1, CrewPrefix + "alpha-2": 1}, asked)

	// Nil: nothing is checked again.
	f.s.Admitted = nil
	f.s.pruneAdmission("designer")()
	assert.Len(t, f.s.State.Role("designer").Inbox, 2)
}

// TestAdmissionHoldsALineAtDelivery: a line Admitted holds is out of the queue for the pass only: the lines around it
// go, and it is back where it stood afterwards, its card and ack id kept, read again on the next pass.
func TestAdmissionHoldsALineAtDelivery(t *testing.T) {
	f, _ := nativeFixture(t, crewYAML)

	hold := true
	f.s.Admitted = func(_ *Shift, marker string) (string, bool) {
		if marker == CrewPrefix+"alpha-1" && hold {
			return "beta told a newer rev", true
		}

		return "", false
	}

	held, err := f.s.QueueTrackedFrom("designer", "from dev@alpha/web: held", Facts{From: "dev@alpha/web"})
	require.NoError(t, err)
	f.s.BindMessage(CrewPrefix+"alpha-1", held)

	plain, err := f.s.QueueTrackedFrom("designer", "a line of this crew", Facts{From: "dev"})
	require.NoError(t, err)

	rs := f.s.State.Role("designer")
	restore := f.s.pruneAdmission("designer")
	require.Len(t, rs.Inbox, 1, "the pass sees only what may go")
	assert.Contains(t, rs.Inbox[0], "a line of this crew")

	// The pass delivers the plain line and queues another meanwhile.
	rs.Inbox = nil
	_, err = f.s.QueueTrackedFrom("designer", "queued in the pass", Facts{From: "dev"})
	require.NoError(t, err)

	restore()
	require.Len(t, rs.Inbox, 2)
	assert.Contains(t, rs.Inbox[0], "held")
	assert.Contains(t, rs.Inbox[1], "queued in the pass")
	assert.Contains(t, f.s.State.Acks, held)
	assert.Contains(t, f.s.State.Acks, plain)

	// Once it may go, it goes like any line.
	hold = false
	f.s.pruneAdmission("designer")()
	assert.Contains(t, rs.Inbox[0], "held")
}

// TestAdmissionHoldKeepsTheTriesWithTheirLine: the head failed twice, then is held. The line after it goes first for the
// pass with no tries of the held one's, and what the pass counts for it is not the held line's either: back at the head,
// the held line has its own two tries again.
func TestAdmissionHoldKeepsTheTriesWithTheirLine(t *testing.T) {
	f, _ := nativeFixture(t, crewYAML)

	hold := false
	f.s.Admitted = func(_ *Shift, marker string) (string, bool) {
		if marker == CrewPrefix+"alpha-1" && hold {
			return "beta told a newer rev", true
		}

		return "", false
	}

	held, err := f.s.QueueTrackedFrom("designer", "from dev@alpha/web: held", Facts{From: "dev@alpha/web"})
	require.NoError(t, err)
	f.s.BindMessage(CrewPrefix+"alpha-1", held)

	_, err = f.s.QueueTrackedFrom("designer", "a line of this crew", Facts{From: "dev"})
	require.NoError(t, err)

	rs := f.s.State.Role("designer")
	tried := f.s.Now().Add(-10 * time.Second)
	rs.Attempts, rs.TriedAt = 2, tried

	hold = true
	restore := f.s.pruneAdmission("designer")
	require.Len(t, rs.Inbox, 1)
	assert.Contains(t, rs.Inbox[0], "a line of this crew")
	assert.Zero(t, rs.Attempts, "the line that goes first has none of the held line's tries")
	assert.True(t, rs.TriedAt.IsZero())

	// The pass fails the line once.
	rs.Attempts, rs.TriedAt = 1, f.s.Now()

	restore()
	require.Len(t, rs.Inbox, 2)
	assert.Contains(t, rs.Inbox[0], "held")
	assert.Equal(t, 2, rs.Attempts, "back at the head, the held line has its own tries")
	assert.True(t, rs.TriedAt.Equal(tried))

	// Once it may go, its tries are still its own.
	hold = false
	f.s.pruneAdmission("designer")()
	assert.Contains(t, rs.Inbox[0], "held")
	assert.Equal(t, 2, rs.Attempts)
}

// TestDropWaitingFindsTheLineWhereverItWaits: a line under an ack id is waiting while queued, failed or delivered and
// not acked; DropWaiting takes it out of the queue or the failed lines, never one already delivered.
func TestDropWaitingFindsTheLineWhereverItWaits(t *testing.T) {
	f, _ := nativeFixture(t, crewYAML)

	queued, err := f.s.QueueTrackedFrom("designer", "from dev@alpha/web: one", Facts{From: "dev@alpha/web"})
	require.NoError(t, err)
	assert.True(t, f.s.AckWaiting(queued))

	failed, err := f.s.QueueTrackedFrom("designer", "from dev@alpha/web: two", Facts{From: "dev@alpha/web"})
	require.NoError(t, err)

	rs := f.s.State.Role("designer")
	line := rs.Inbox[1]
	rs.Failed = append(rs.Failed, Failed{Line: line, Error: "tmux", IDs: f.s.takeIDs("designer", line)})
	rs.Inbox = rs.Inbox[:1]
	assert.True(t, f.s.AckWaiting(failed), "a failed line may be retried")

	assert.True(t, f.s.DropWaiting(queued, "revoked"))
	assert.Empty(t, rs.Inbox)
	assert.NotContains(t, f.s.State.Acks, queued)
	assert.False(t, f.s.AckWaiting(queued))

	assert.True(t, f.s.DropWaiting(failed, "revoked"))
	assert.Empty(t, rs.Failed)
	assert.False(t, f.s.AckWaiting(failed))

	assert.False(t, f.s.DropWaiting("S-999", "revoked"))
	assert.False(t, f.s.AckWaiting(""))
}

// TestAdmissionDropsALineFromTheDispatchersPost: the dispatcher's own queue, posted with its signals (postDispatcher),
// is held to Admitted as any role's queue is: a crew line no longer let go is dropped, not posted.
func TestAdmissionDropsALineFromTheDispatchersPost(t *testing.T) {
	f, p := nativeFixture(t, crewYAML)
	upNative(t, f, "dispatcher")

	f.s.Admitted = func(_ *Shift, marker string) (string, bool) {
		if marker == CrewPrefix+"alpha-2" {
			return "refused at delivery: revoked", false
		}

		return "", false
	}

	kept, err := f.s.QueueTrackedFrom("dispatcher", "from dev@alpha/web: kept", Facts{From: "dev@alpha/web"})
	require.NoError(t, err)
	f.s.BindMessage(CrewPrefix+"alpha-1", kept)

	dropped, err := f.s.QueueTrackedFrom("dispatcher", "from dev@alpha/web: dropped", Facts{From: "dev@alpha/web"})
	require.NoError(t, err)
	f.s.BindMessage(CrewPrefix+"alpha-2", dropped)

	require.NotEmpty(t, f.s.Deliver())

	posted := strings.Join(p.raw, "\n")
	assert.Contains(t, posted, "kept")
	assert.NotContains(t, posted, "dropped")
	assert.NotContains(t, f.s.State.Acks, dropped)
}
