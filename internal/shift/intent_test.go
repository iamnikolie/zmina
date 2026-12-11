package shift

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/stretchr/testify/require"
)

const (
	probeRole    = "designer"
	probeSession = "sid-designer"
	probeCut     = "native post accepted, state flush not committed"
)

// Keep the same fake peer, tmux and registry across a restart. Discard all
// local Shift state and read the actual temporary state.json under a new lock.
func probeRestart(t *testing.T, f fix, p *fakePeer) *Locked {
	t.Helper()
	l, err := Lock(f.s.Crew.StateDir())
	require.NoError(t, err)
	t.Cleanup(l.Release)
	*f.s = Shift{
		Crew: f.s.Crew, State: l.State, Flush: l.Flush, Mark: l.Mark,
		Tmux: f.tm, Reg: f.rg, Tasks: f.tk, Later: f.lt, Events: f.ev,
		Peer: p, Path: "/bin", By: "hand", Now: f.s.Now, Pause: f.s.Pause,
	}
	return l
}

func probeSetup(t *testing.T) (fix, *fakePeer, *Locked) {
	t.Helper()
	f, p := nativeFixture(t, crewYAML)
	l := probeRestart(t, f, p)
	upNative(t, f, probeRole)
	require.NoError(t, l.Flush())
	return f, p, l
}

// Interrupt at the first state flush following a successful native Post.
// No final save runs. Go defers can still write delivery cards, which are
// diagnostics and do not suppress a second delivery of the queued line.
func probeCrash(t *testing.T, f fix, p *fakePeer, l *Locked) *Locked {
	t.Helper()
	f.s.Flush = func() error {
		if len(p.raw) > 0 {
			panic(probeCut)
		}
		return l.Flush()
	}
	require.PanicsWithValue(t, probeCut, func() { f.s.DeliverTo(probeRole) })
	require.Len(t, p.raw, 1)
	l.Release()
	return probeRestart(t, f, p)
}

func TestInterruptedDeliveryDoesNotRepeatAnUnconfirmedPost(t *testing.T) {
	f, p, l := probeSetup(t)
	id, err := f.s.QueueTracked(probeRole, "first")
	require.NoError(t, err)
	require.Equal(t, "S-1", id)
	require.NoError(t, l.Flush())
	f.s.FlushCards()
	l = probeCrash(t, f, p, l)
	require.Empty(t, l.Role(probeRole).Inbox)
	require.Empty(t, l.Role(probeRole).Posted)
	require.Len(t, l.Role(probeRole).Failed, 1)
	require.True(t, l.Role(probeRole).Failed[0].Unclear())
	require.Equal(t, []string{id}, l.Role(probeRole).Failed[0].IDs)
	require.True(t, l.Acks[id].First.IsZero())
	require.Empty(t, f.s.DeliverTo(probeRole))
	*f.now = f.now.Add(24 * time.Hour)
	f.s.renotify(*f.now)
	n, held, err := f.s.Retry(probeRole, false)
	require.NoError(t, err)
	require.Zero(t, n)
	require.Equal(t, 1, held)
	require.Empty(t, f.s.DeliverTo(probeRole))
	require.Equal(t, []string{"first (zmina S-1)"}, p.posted[probeSession])
	require.Zero(t, l.Acks[id].Renotes)
	require.NoError(t, l.Save())
}

func TestInterruptedDeliveryNeverReusesAnExposedID(t *testing.T) {
	f, p, l := probeSetup(t)
	old, err := f.s.QueueTracked(probeRole, "first")
	require.NoError(t, err)
	require.Equal(t, "S-1", old)
	// queueSend calls DeliverTo immediately when idle, without saving first.
	l = probeCrash(t, f, p, l)
	require.Equal(t, 1, l.AckSeq)
	require.Contains(t, l.Acks, old)
	p.showAll()
	f.status(probeRole, "busy", *f.now)
	next, err := f.s.QueueTracked(probeRole, "second")
	require.NoError(t, err)
	require.Equal(t, "S-2", next)
	require.Empty(t, f.s.DeliverTo(probeRole))
	require.NoError(t, l.Save())

	l = probeRestart(t, f, p)
	require.Equal(t, []string{"second (zmina S-2)"}, l.Role(probeRole).Inbox)
	acked, warnings := f.s.AckLines([]string{old}, false, probeRole, probeRole)
	require.Equal(t, []string{old}, acked)
	require.Empty(t, warnings)
	require.NoError(t, l.Save())
	l = probeRestart(t, f, p)
	require.Equal(t, []string{"second (zmina S-2)"}, l.Role(probeRole).Inbox)
	require.Contains(t, l.Acks, next)
	require.NotContains(t, l.Acks, old)
	require.Empty(t, l.Role(probeRole).Failed)
	f.status(probeRole, "idle", *f.now)
	require.NotEmpty(t, f.s.DeliverTo(probeRole))
	require.Equal(t, []string{"first (zmina S-1)", "second (zmina S-2)"}, p.posted[probeSession])
}

func TestCommittedReaderAckSuppressesReminderAfterRestart(t *testing.T) {
	f, p, l := probeSetup(t)
	id, err := f.s.QueueTracked(probeRole, "first")
	require.NoError(t, err)
	require.NotEmpty(t, f.s.DeliverTo(probeRole))
	require.NoError(t, l.Save())
	l = probeRestart(t, f, p)
	require.Len(t, l.Role(probeRole).Posted, 1)
	require.True(t, f.s.inFlight(l.Acks[id]))
	acked, warnings := f.s.AckLines([]string{id}, false, probeRole, probeRole)
	require.Equal(t, []string{id}, acked)
	require.Empty(t, warnings)
	require.NoError(t, l.Save())

	l = probeRestart(t, f, p)
	*f.now = f.now.Add(24 * time.Hour)
	f.s.renotify(*f.now)
	require.Empty(t, l.Acks)
	require.Empty(t, l.Role(probeRole).Posted)
	require.Empty(t, l.Role(probeRole).Inbox)
	require.Empty(t, f.s.DeliverTo(probeRole))
	require.Len(t, p.raw, 1)
	next, err := f.s.QueueTracked(probeRole, "second")
	require.NoError(t, err)
	require.NotEqual(t, id, next)
}

func TestInterruptedDeliveryFailedReservationStopsBeforePost(t *testing.T) {
	f, p, _ := probeSetup(t)
	id, err := f.s.QueueTracked(probeRole, "first")
	require.NoError(t, err)
	f.s.Flush = func() error { return errors.New("journal unavailable") }
	require.Empty(t, f.s.DeliverTo(probeRole))
	require.Empty(t, p.raw)
	require.Equal(t, []string{"first (zmina S-1)"}, f.s.State.Role(probeRole).Inbox)
	require.Contains(t, f.s.State.Acks, id)
	require.Empty(t, f.s.State.Role(probeRole).Failed)
	require.ErrorContains(t, f.s.flushErr, "journal unavailable")
}

// receiptPeer exposes the same preallocated IDs as native and bridge inboxes.
// It can take a bridge file between the initial receipt lookup and Waiting.
type receiptPeer struct {
	*fakePeer
	waiting, take bool
	readErr       error
}

func (p *receiptPeer) NewPostID() (string, error) {
	return fmt.Sprintf("m-%d", p.n+1), nil
}

func (p *receiptPeer) PostWithID(ns string, sess *registry.Session, line, reserved string) (string, error) {
	id, err := p.Post(ns, sess, line)
	if err == nil && id != reserved {
		panic("post used the wrong reserved ID")
	}
	return id, err
}

func (p *receiptPeer) Waiting(_, id string) bool {
	if p.take {
		p.shown[id] = true
		p.waiting = false
	}
	return p.waiting
}

func (p *receiptPeer) Delivered(ns, session, id string) (bool, error) {
	if p.readErr != nil {
		return false, p.readErr
	}
	return p.fakePeer.Delivered(ns, session, id)
}

func TestInterruptedDeliveryReconcilesOriginalReceiptBeforeRetry(t *testing.T) {
	f, p, l := probeSetup(t)
	receiver := &receiptPeer{fakePeer: p}
	f.s.Peer = receiver
	_, ids := queueLines(t, f, probeRole, "first")
	l = probeCrash(t, f, p, l)
	f.s.Peer = receiver
	rs := l.Role(probeRole)
	require.Len(t, rs.Failed, 1)
	r, ok := rs.Failed[0].interrupted()
	require.True(t, ok)
	require.Equal(t, postReceipt{Session: probeSession, ID: "m-1"}, r)
	held := func() {
		n, left, err := f.s.Retry(probeRole, true)
		require.NoError(t, err)
		require.Zero(t, n)
		require.Equal(t, 1, left)
		require.Empty(t, rs.Inbox)
	}
	receiver.readErr = errors.New("receipt store offline")
	held()
	receiver.readErr = nil
	receiver.waiting = true
	held()
	receiver.take = true
	held()
	*f.now = f.now.Add(2 * time.Hour)
	f.s.renotify(*f.now)
	require.Empty(t, rs.Failed)
	require.Empty(t, rs.Inbox)
	require.Len(t, p.raw, 1)
	require.Equal(t, *f.now, l.Acks[ids[0]].Last)
	require.Zero(t, l.Acks[ids[0]].Renotes)
	*f.now = f.now.Add(31 * time.Minute)
	f.s.renotify(*f.now)
	require.NotEmpty(t, f.s.DeliverTo(probeRole))
	require.Len(t, p.raw, 2)
	require.Len(t, rs.Posted, 1)
	require.Equal(t, "m-2", rs.Posted[0].MsgID)
	require.Equal(t, ids, rs.Posted[0].IDs)
}

func TestInterruptedDeliveryBindsPacketGeneration(t *testing.T) {
	for _, renew := range []bool{false, true} {
		t.Run(fmt.Sprintf("renew=%t", renew), func(t *testing.T) {
			f, p, l := probeSetup(t)
			receiver := &receiptPeer{fakePeer: p}
			f.s.Peer = receiver
			f.tk.list = []task.Task{{ID: "T-1", Role: probeRole, State: task.Open, Updated: f.now.UTC()}}
			_, err := f.s.HandTask(probeRole, f.tk.list[0])
			require.NoError(t, err)
			l = probeCrash(t, f, p, l)
			f.s.Peer = receiver
			// Simulate the cut before submittedTask rather than after it.
			d := f.tk.list[0].Delivery
			d.SentAt, d.Session = time.Time{}, ""
			if renew {
				d.Gen++
			}
			p.showAll()
			f.s.renotify(*f.now)
			require.Empty(t, l.Role(probeRole).Failed)
			d = f.tk.list[0].Delivery
			if renew {
				require.Empty(t, d.Session)
				require.True(t, d.SentAt.IsZero())
			} else {
				require.Equal(t, probeSession, d.Session)
				require.False(t, d.SentAt.IsZero())
			}
		})
	}
}

func TestInterruptedDeliveryPartialAckOfJoinedPost(t *testing.T) {
	f, p, l := probeSetup(t)
	lines, ids := queueLines(t, f, probeRole, "first", "second")
	l = probeCrash(t, f, p, l)
	rs := l.Role(probeRole)
	require.Empty(t, rs.Inbox)
	require.Len(t, rs.Failed, 1)
	require.Equal(t, ids, rs.Failed[0].IDs)
	require.Len(t, rs.Failed[0].Parts, 2)
	acked, warn := f.s.AckLines(ids[1:], false, probeRole, probeRole)
	require.Empty(t, warn)
	require.Equal(t, ids[1:], acked)
	n, left, err := f.s.Retry(probeRole, true)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Zero(t, left)
	require.Equal(t, lines[:1], rs.Inbox)
	require.Equal(t, ids[:1], rs.QueuedIDs[lines[0]])
}

func TestInterruptedDeliveryKeepsUnrelatedHeldQueue(t *testing.T) {
	f, p, l := probeSetup(t)
	lines, ids := queueLines(t, f, probeRole, "held", "ready")
	marker := CrewPrefix + "source-1"
	f.s.BindMessage(marker, ids[0])
	f.s.MessageStage(marker, "queued")
	f.s.Admitted = func(_ *Shift, _ string) (string, bool) { return "wait for declaration", true }
	l.Role(probeRole).Attempts = 2
	l = probeCrash(t, f, p, l)
	rs := l.Role(probeRole)
	require.Equal(t, lines[:1], rs.Inbox)
	require.Equal(t, 2, rs.Attempts)
	require.Equal(t, ids[:1], rs.QueuedIDs[lines[0]])
	require.Len(t, rs.Failed, 1)
	require.Equal(t, ids[1:], rs.Failed[0].IDs)
	require.Equal(t, lines[1:], p.posted[probeSession])
}

func TestInterruptedDeliveryTypedLineSurvivesRestart(t *testing.T) {
	f, p, l := probeSetup(t)
	f.s.Peer = nil
	l.Role(probeRole).Inbound = false
	require.NoError(t, f.s.Queue(probeRole, "first"))
	start := len(f.tm.typed[probeRole])
	f.s.Flush = func() error {
		if len(f.tm.typed[probeRole]) > start {
			panic(probeCut)
		}
		return l.Flush()
	}
	require.PanicsWithValue(t, probeCut, func() { f.s.DeliverTo(probeRole) })
	l.Release()
	l = probeRestart(t, f, p)
	f.s.Peer = nil
	rs := l.Role(probeRole)
	require.Empty(t, rs.Inbox)
	require.Len(t, rs.Failed, 1)
	require.True(t, rs.Failed[0].Unclear())
	require.Empty(t, f.s.DeliverTo(probeRole))
	require.Len(t, f.tm.typed[probeRole], start+1)
}

func TestInterruptedDeliveryDispatcherBatchSurvivesRestart(t *testing.T) {
	const d = "dispatcher"
	f, p := nativeFixture(t, crewYAML)
	l := probeRestart(t, f, p)
	upNative(t, f, d)
	_, err := f.s.Note("dev", "ready", false)
	require.NoError(t, err)
	f.s.addNotes([]string{"notice"})
	ownID, err := f.s.QueueTracked(d, "own")
	require.NoError(t, err)
	f.s.Flush = func() error {
		if len(p.raw) > 0 {
			panic(probeCut)
		}
		return l.Flush()
	}
	require.PanicsWithValue(t, probeCut, func() { f.s.DeliverTo(d) })
	l.Release()
	l = probeRestart(t, f, p)
	rs := l.Role(d)
	require.Empty(t, l.Signals)
	require.Empty(t, l.Notes)
	require.Empty(t, rs.Inbox)
	require.Len(t, rs.Failed, 1)
	require.Len(t, rs.Failed[0].Parts, 3)
	require.Contains(t, rs.Failed[0].IDs, ownID)
	require.Len(t, rs.Failed[0].IDs, 2)
	require.Empty(t, f.s.DeliverTo(d))
	require.Len(t, p.raw, 1)
	n, left, err := f.s.Retry(d, true)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Zero(t, left)
	require.Len(t, l.Signals, 1)
	require.Equal(t, []string{"notice"}, l.Notes)
	require.Len(t, rs.Inbox, 1)
}

func TestInterruptedImmediatePostAndRefusal(t *testing.T) {
	for _, refusal := range []bool{false, true} {
		t.Run(fmt.Sprintf("refusal=%t", refusal), func(t *testing.T) {
			f, p, l := probeSetup(t)
			if refusal {
				p.err = errors.New("refused before posting")
			}
			err := f.s.SendNow(probeRole, "first", "owner")
			if refusal {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			// No final save, including the path returning a command error.
			l.Release()
			l = probeRestart(t, f, p)
			if refusal {
				require.Empty(t, l.Role(probeRole).Failed)
				require.Empty(t, p.raw)
			} else {
				require.Len(t, l.Role(probeRole).Failed, 1)
				require.Error(t, f.s.SendNow(probeRole, "second", "owner"))
				require.Len(t, p.raw, 1)
			}
		})
	}
}

func TestReceiptReadErrorAfterSessionEndsKeepsPostedLine(t *testing.T) {
	f, p, l := probeSetup(t)
	receiver := &receiptPeer{fakePeer: p}
	f.s.Peer = receiver
	_, ids := queueLines(t, f, probeRole, "first")
	require.NotEmpty(t, f.s.DeliverTo(probeRole))
	receiver.readErr = errors.New("receipt store offline")
	f.s.settleEnded(probeRole, *f.now)
	rs := l.Role(probeRole)
	require.Empty(t, rs.Inbox)
	require.Empty(t, rs.Posted)
	require.Len(t, rs.Failed, 1)
	require.True(t, l.Acks[ids[0]].Last.IsZero())
	receiver.readErr = nil
	p.showAll()
	f.s.renotify(*f.now)
	require.Empty(t, rs.Failed)
	require.Len(t, p.raw, 1)
}

// A dispatcher incident had 29 unacknowledged IDs. Each appeared four times
// in posted and seen events and three times in renoted. Recreate only that
// aggregate shape. A restart is not evidence that any reader acted on them.
func TestDispatcherIncidentUnackedAtRepeatCap(t *testing.T) {
	const d = "dispatcher"
	f, p := nativeFixture(t, crewYAML)
	l := probeRestart(t, f, p)
	upNative(t, f, d)
	occurrences := make(map[string]int)
	runBatch := func(size int) {
		require.NotEmpty(t, f.s.deliver(*f.now))
		rs := l.Role(d)
		require.Len(t, rs.Posted, 1)
		require.Len(t, rs.Posted[0].IDs, size)
		p.showAll()
		for _, id := range rs.Posted[0].IDs {
			occurrences[id]++
		}
		f.s.deliverInbox(d, *f.now)
		require.Empty(t, rs.Posted)
	}
	for i := 1; i <= 29; i++ {
		_, err := f.s.Note("dev", fmt.Sprintf("result %d ready", i), false)
		require.NoError(t, err)
		if i == 15 {
			runBatch(15) // respect the cap on newly queued notes
		}
	}
	runBatch(14)
	for wave := 0; wave <= 3; wave++ {
		if wave > 0 {
			runBatch(29)
		}
		require.NoError(t, l.Save())
		l = probeRestart(t, f, p)
		*f.now = f.now.Add(31 * time.Minute)
		f.s.renotify(*f.now)
	}
	require.Len(t, occurrences, 29)
	for id, n := range occurrences {
		require.Equal(t, 4, n)
		require.Equal(t, 3, l.Acks[id].Renotes)
		require.True(t, l.Acks[id].Capped())
	}
	require.Equal(t, 87, f.ev.count(d, "renoted"))
	require.Equal(t, 5, f.ev.count(d, "seen"), "one seen event per batch")
	require.Zero(t, f.ev.count(d, "acked"))
	require.Len(t, f.s.Pending(d), 29)
	require.Empty(t, f.s.deliver(*f.now))
	require.Len(t, p.raw, 5)
}

func TestEvictedAckCannotRemoveFreshLineAcrossRestart(t *testing.T) {
	f, p, l := probeSetup(t)
	for i := 1; i <= 256; i++ {
		f.s.newAck(probeRole, fmt.Sprintf("earlier %d", i))
	}
	lines, ids := queueLines(t, f, probeRole, "new")
	require.Equal(t, []string{"S-257"}, ids)
	require.Len(t, l.Acks, 256)
	require.NotContains(t, l.Acks, "S-1")
	require.NoError(t, l.Save())
	l = probeRestart(t, f, p)
	acked, warn := f.s.AckLines([]string{"S-1"}, false, probeRole, probeRole)
	require.Empty(t, acked)
	require.Len(t, warn, 1)
	require.Equal(t, lines, l.Role(probeRole).Inbox)
	require.Equal(t, ids, l.Role(probeRole).QueuedIDs[lines[0]])
}

func (p *receiptPeer) Withdraw(_, id string) bool {
	if !p.waiting || p.shown[id] || p.ids[id] == "" {
		return false
	}
	p.waiting = false
	return true
}

func TestInterruptedReminderWithdrawnByOriginalAck(t *testing.T) {
	f, p, l := probeSetup(t)
	receiver := &receiptPeer{fakePeer: p}
	f.s.Peer = receiver
	_, ids := queueLines(t, f, probeRole, "first")
	require.NotEmpty(t, f.s.DeliverTo(probeRole))
	p.showAll()
	f.s.deliverInbox(probeRole, *f.now)
	*f.now = f.now.Add(31 * time.Minute)
	f.s.renotify(*f.now)
	require.Len(t, l.Role(probeRole).Inbox, 1)
	p.raw = nil
	l = probeCrash(t, f, p, l)
	f.s.Peer = receiver
	receiver.waiting = true
	a := l.Acks[ids[0]]
	require.False(t, a.First.IsZero())
	require.True(t, a.Last.IsZero())
	require.Equal(t, 1, a.Renotes)
	*f.now = f.now.Add(24 * time.Hour)
	f.s.renotify(*f.now)
	require.Empty(t, l.Role(probeRole).Inbox)
	acked, warn := f.s.AckLines(ids, false, probeRole, probeRole)
	require.Equal(t, ids, acked)
	require.Empty(t, warn)
	require.False(t, receiver.waiting)
	require.Empty(t, l.Role(probeRole).Failed)
	require.Empty(t, l.Acks)
}
