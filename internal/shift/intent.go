package shift

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/registry"
)

// A reservingPeer allocates the exact receipt ID before the first byte can
// leave this process. A channel with only Post still gets a durable hold,
// but no receipt can be inferred from its message text.
type reservingPeer interface {
	NewPostID() (string, error)
	PostWithID(namespace string, sess *registry.Session, text, id string) (string, error)
}

// The Failed.Error prefixes in unclear.go are part of the on-disk protocol.
// Earlier readers still hold these for explicit inspection. The optional JSON
// suffix names the original session and wire attempt, independent of the S-IDs
// shared by a line and its later reminders.
const (
	interruptedPost = postedNever + " (interrupted delivery) "
	interruptedType = UnclearUnconfirmed + " (interrupted delivery)"
)

type postReceipt struct {
	Session string          `json:"session"`
	ID      string          `json:"id"`
	Packets []packetReceipt `json:"packets,omitempty"`
}

type packetReceipt struct {
	Task   string `json:"task"`
	Packet string `json:"packet"`
	Gen    int    `json:"gen"`
}

// The same packet text may be handed out again. A receipt belongs to one
// generation, even if a different session is running when the beat restarts.
func (s *Shift) packetReceipts(name string, lines []string) []packetReceipt {
	if s.Tasks == nil || s.Flush == nil {
		return nil
	}
	var out []packetReceipt
	for _, line := range lines {
		if !strings.HasPrefix(line, "[zmina T-") {
			continue
		}
		id, _, ok := strings.Cut(strings.TrimPrefix(line, "[zmina "), "] Read handoff packet ")
		if !ok {
			continue
		}
		t, err := s.Tasks.Get(id)
		if err == nil && t.Role == name && t.State.Active() && t.Delivery != nil && t.Delivery.Line == line {
			out = append(out, packetReceipt{t.ID, t.Delivery.ID, t.Delivery.Gen})
		}
	}
	return out
}

func (s *Shift) recoverPackets(name string, r postReceipt, p Posted) {
	if s.Tasks == nil || len(r.Packets) == 0 {
		return
	}
	lines := postedLines(p.Line, p.Parts)
	for _, packet := range r.Packets {
		t, err := s.Tasks.Get(packet.Task)
		d := t.Delivery
		if err != nil || !t.State.Active() || t.Role != name || d == nil || d.Role != name ||
			d.Gen != packet.Gen || d.ID != packet.Packet || !d.SentAt.IsZero() || !slices.Contains(lines, d.Line) {
			continue
		}
		s.recordSubmission(t, r.Session, p.At)
	}
}

func (r postReceipt) reason() string {
	b, _ := json.Marshal(r)
	return interruptedPost + string(b)
}

func (f Failed) interrupted() (postReceipt, bool) {
	raw, ok := strings.CutPrefix(f.Error, interruptedPost)
	var r postReceipt
	if !ok || json.Unmarshal([]byte(raw), &r) != nil || r.ID == "" || r.Session == "" {
		return postReceipt{}, false
	}
	return r, true
}

// deliveryPlan identifies exactly what a send consumes. inbox is the prefix
// already selected by the normal delivery rules. A direct send consumes none.
// A dispatcher can include signals and notices alongside its own queue.
type deliveryPlan struct {
	inbox  int
	joined bool
	parts  []Part
	took   map[string]bool
	fresh  []string
}

// restoreOnReserve runs the deferred queue restorations on the snapshot too.
// Otherwise a crash in this send would lose an unrelated held mesh line.
func (s *Shift) restoreOnReserve(name string, restore func(*RoleState)) func() {
	prev := s.restoreQueue
	s.restoreQueue = func(role string, rs *RoleState) {
		if role == name {
			restore(rs)
		}
		if prev != nil {
			prev(role, rs)
		}
	}
	return func() { s.restoreQueue = prev }
}

// reserveDelivery writes one recoverable state under the existing crew lock.
// On disk the selected lines have left the queue and wait for confirmation.
// The caller keeps its ordinary in-memory queues until the channel returns.
// Its next flush replaces the hold with the actual outcome. A crash on either
// side of the channel call thus leaves an explicit, non-retryable outcome.
//
// Copy only the state changed by the reservation. Locked.Flush reads the very
// same State pointer as this Shift. Never mutate a retained slice or Ack.
func (s *Shift) reserveDelivery(name, line, why string, now time.Time, plan deliveryPlan) error {
	if s.Flush == nil || s.flushErr != nil {
		return s.flushErr
	}
	st := s.State
	original := *st
	defer func() { *st = original }()
	st.Roles = maps.Clone(st.Roles)
	rs := *st.Role(name)
	st.Roles[name] = &rs
	rs.QueuedIDs = maps.Clone(rs.QueuedIDs)
	parts, ids := s.takeParts(name, rs.Inbox[:plan.inbox])
	rs.Inbox = rs.Inbox[plan.inbox:]
	if plan.inbox > 0 {
		rs.clearTries()
	}
	if s.restoreQueue != nil {
		s.restoreQueue(name, &rs)
	}
	if !plan.joined {
		parts = nil
	}
	parts = append(parts, plan.parts...)
	for _, p := range plan.parts {
		ids = append(ids, p.IDs...)
	}

	if len(plan.took) > 0 {
		st.Signals = slices.DeleteFunc(slices.Clone(st.Signals), func(v string) bool { return plan.took[v] })
		st.SignalCounts, st.SignalSent = maps.Clone(st.SignalCounts), maps.Clone(st.SignalSent)
		for sig := range plan.took {
			delete(st.SignalCounts, sig)
			delete(st.SignalSent, sig)
		}
		if plan.took["\x00notes"] {
			st.Notes, st.NoticeMeta = nil, nil
		}
	}
	st.Acks = maps.Clone(st.Acks)
	for _, id := range plan.fresh {
		if !slices.Contains(ids, id) {
			delete(st.Acks, id)
		}
	}
	for _, id := range ids {
		if a := st.Acks[id]; a != nil {
			held := *a
			// A reminder interrupted in flight cannot schedule its successor
			// until the receiver confirms this attempt or a human retries it.
			held.Last = time.Time{}
			st.Acks[id] = &held
		}
	}
	rs.Failed = append(slices.Clip(rs.Failed), Failed{Line: line, At: now, IDs: ids, Parts: parts, Error: why})
	s.flush()
	if s.flushErr != nil {
		return fmt.Errorf("delivery reservation for %s failed: %w", name, s.flushErr)
	}
	return nil
}

// reconcileInterrupted removes a hold only on positive evidence from the
// original receiver. A missing transcript, a lost session or an absent ID
// says nothing about whether the write reached its destination.
func (s *Shift) reconcileInterrupted(name string) {
	rs := s.State.Roles[name]
	if rs == nil || len(rs.Failed) == 0 {
		return
	}
	ch, ns := s.peerFor(name)
	if ch == nil {
		return
	}
	rs.Failed = slices.DeleteFunc(rs.Failed, func(f Failed) bool {
		receipt, ok := f.interrupted()
		if !ok {
			return false
		}
		if seen, err := ch.Delivered(ns, receipt.Session, receipt.ID); err != nil || !seen {
			return false
		}
		p := Posted{Session: receipt.Session, MsgID: receipt.ID, At: f.At, Line: f.Line, IDs: f.IDs, Parts: f.Parts}
		s.delivered(p.IDs, s.Now())
		s.recoverPackets(name, receipt, p)
		if id := s.bellRecord(name, p.Line, p.Parts); id != "" {
			s.cardsBelled(name, p.Parts, id, s.acceptedBy(name), p.Session, p.At)
		} else {
			s.cardsAccepted(name, p.Line, p.Parts, s.acceptedBy(name), p.Session, p.At)
		}
		s.postShown(name, p)
		s.log(name, "post-confirmed", "", "recovered interrupted post "+p.MsgID)
		return true
	})
}

// An existing bridge inbox item will be taken by its reader. An explicit
// retry while it still waits would queue the same attempt twice.
func (s *Shift) retryBlocked(name string, f Failed) bool {
	receipt, ok := f.interrupted()
	if !ok {
		return false
	}
	ch, ns := s.peerFor(name)
	if ch == nil {
		return false // only the explicit, inspected retry can reach this path
	}
	if stillQueued(ch, ns, Posted{Session: receipt.Session, MsgID: receipt.ID}) {
		return true
	}
	// A bridge can take the file between the initial reconciliation and
	// Waiting. Check again after Waiting, as followPostedAs does.
	seen, err := ch.Delivered(ns, receipt.Session, receipt.ID)
	return seen || err != nil
}
