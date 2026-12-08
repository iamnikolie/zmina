package shift

import (
	"slices"
	"strings"
	"time"
)

// A role with a batch window (the crew file's `batch` on its entry) gets its routine lines at most once a window: while
// every line in its queue is routine and the window has not passed since zmina last gave it a turn (BatchedAt), the queue
// waits, so that what comes meanwhile goes in one post (join.go) and starts one turn, not one each. Lines a pass joins
// already went together when they waited at once; the window makes them wait at once. A line that is not routine (the
// owner's own, the boot, a task's packet, a line only its conversation may read) lets the whole queue go as it would
// without a window, the routine lines before it first or with it, as ever. The window always ends: the next beat after it
// gives what waits. The other holds (a failed turn, a plan's hold, a slash command's settling) come first and are not
// changed. The dispatcher's post is held the same way when it would start a turn (dispatchBatchUntil): what it carries is
// routine but a signal of the owner's and a queued line that is not routine; what goes into a turn it is in
// (delivery_mid_turn) starts none and is never held.

// batchWindow is a role's batch window, 0 for none (no key, a role the crew file does not have).
func (s *Shift) batchWindow(name string) time.Duration {
	if s.Crew == nil {
		return 0
	}

	r, err := s.Role(name)
	if err != nil || r == nil {
		return 0
	}

	return r.BatchWindow()
}

// routine reports whether a queued line may wait for its role's batch window: any line but the rename a start queued, the
// owner's own message from Chat, a line whose card says the owner queued it, the role's boot line, a line only the
// conversation it was queued for may read (sessionBound), and a task's packet.
func (s *Shift) routine(name, line string) bool {
	rs := s.State.Role(name)

	switch {
	case rs.QueuedRename != "" && line == rs.QueuedRename,
		rs.ownerMessage(line),
		s.isBoot(name, line),
		s.sessionBound(name, line),
		packetLine.MatchString(line),
		s.queuedByOwner(name, line):
		return false
	}

	return true
}

// queuedByOwner reports whether a line of these words waits in a role's queue from the owner (his shell or the cockpit):
// a card of those words, still queued, that names him as its sender. Lines of the same words share their cards, so one of
// them from him is enough: the line goes, and the others with it.
func (s *Shift) queuedByOwner(name, line string) bool {
	for _, c := range CardsOf(s.cardList(name), name, line) {
		if c.Accepted == nil && !c.done() && c.Attention == nil && c.From == "owner" {
			return true
		}
	}

	return false
}

// windowEnd is when a role's batch window ends, zero when none runs at now: no window, no turn given yet, or over.
func (s *Shift) windowEnd(name string, now time.Time) time.Time {
	rs := s.State.Roles[name]
	if rs == nil || rs.BatchedAt.IsZero() {
		return time.Time{}
	}

	w := s.batchWindow(name)
	if w == 0 {
		return time.Time{}
	}

	until := rs.BatchedAt.Add(w)
	if !now.Before(until) {
		return time.Time{}
	}

	return until
}

// batchUntil is when a role's queue, held by its batch window, may go; zero when it is not held: no window running, an
// empty queue, a line in it that is not routine. For the dispatcher it is dispatchBatchUntil.
func (s *Shift) batchUntil(name string, now time.Time) time.Time {
	if s.Crew == nil {
		return time.Time{}
	}

	if name == s.Crew.Dispatcher {
		return s.dispatchBatchUntil(now)
	}

	rs := s.State.Roles[name]
	if rs == nil || len(rs.Inbox) == 0 {
		return time.Time{}
	}

	until := s.windowEnd(name, now)
	if until.IsZero() {
		return time.Time{}
	}

	for _, line := range rs.Inbox {
		if !s.routine(name, line) {
			return time.Time{}
		}
	}

	return until
}

// dispatchBatchUntil is when what waits for the dispatcher, held by its batch window, may go in a post that starts a turn;
// zero when it is not held: no window running, nothing waiting, a line of its own queue that is not routine (routine: the
// recovery line, a boot, a slash command, the owner's or a task's packet), or a signal of the owner's (his shell, the
// cockpit, an answer of his to a question). A line a role queued for it with zmina send --when-idle is routine, as a signal
// is. The caller holds only a post that would start a turn: one into a turn the dispatcher is in goes (dispatchMidTurn).
func (s *Shift) dispatchBatchUntil(now time.Time) time.Time {
	d := s.Crew.Dispatcher

	rs := s.State.Roles[d]
	if rs == nil || len(rs.Inbox)+len(s.State.Signals)+len(s.State.Notes) == 0 {
		return time.Time{}
	}

	until := s.windowEnd(d, now)
	if until.IsZero() {
		return time.Time{}
	}

	for _, line := range rs.Inbox {
		if !s.routine(d, line) {
			return time.Time{}
		}
	}

	for _, sig := range s.State.Signals {
		if ownerSignal(sig) {
			return time.Time{}
		}
	}

	return until
}

// dispatchMidTurn reports whether a dispatcher held by its batch window can still be given something now: it is in a turn
// it takes lines into (delivery_mid_turn) and a signal that waits for its ack waits, which postDispatcher puts into that
// turn. Read only for a held dispatcher with such a signal: its session record is read.
func (s *Shift) dispatchMidTurn(now time.Time) bool {
	if !slices.ContainsFunc(s.State.Signals, signalID.MatchString) {
		return false
	}

	d := s.Crew.Dispatcher

	sess := s.native(d, now)

	return sess != nil && !s.quiet(d, sess) && s.midTurn(d, sess)
}

// ownerSignal reports whether a signal for the dispatcher is the owner's: its source (before ": ") is him, at his shell
// (hand), in the cockpit (ui) or by name.
func ownerSignal(sig string) bool {
	source, _, ok := strings.Cut(signalBody(sig), ": ")

	return ok && (source == "owner" || senderOf(source) == "owner")
}

// batchHeld reports whether a role's queue waits for its batch window at now (batchUntil).
func (s *Shift) batchHeld(name string, now time.Time) bool { return !s.batchUntil(name, now).IsZero() }

// BatchUntil is batchUntil at the shift's clock, for what shows a role's queue.
func (s *Shift) BatchUntil(name string) time.Time { return s.batchUntil(name, s.Now()) }

// batched notes that zmina gave a role a line between turns, which starts a turn of it: its window starts again. Kept for a
// role with a window only, so a state without windows is written as before.
func (s *Shift) batched(name string, now time.Time) {
	if s.batchWindow(name) > 0 {
		s.State.Role(name).BatchedAt = now
	}
}
