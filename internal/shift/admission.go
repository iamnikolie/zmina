package shift

import (
	"maps"
	"slices"
	"strings"
)

// pruneAdmission drops, before a role's queue is delivered, each line taken from a crew line that Admitted no longer
// lets go: a line another crew's role wrote, whose organization was revoked, or whose crew left it, between the send
// and now. The line's card is closed as dropped with why; its ack id goes with it, never delivered. What the writer
// is told is the command layer's (a rejected receipt from the line's record).
func (s *Shift) pruneAdmission(name string) {
	rs := s.State.Role(name)
	if s.Admitted == nil || len(rs.Inbox) == 0 {
		return
	}

	// The crew lines bound to an id, by that id: a queued line is known by the ids zmina keeps with it, never by its text.
	markers := map[string]string{}

	for marker, id := range s.State.MessageIDs {
		if strings.HasPrefix(marker, CrewPrefix) {
			markers[id] = marker
		}
	}

	if len(markers) == 0 {
		return
	}

	head := rs.Inbox[0]

	for _, line := range slices.Clone(rs.Inbox) {
		why := ""

		for _, id := range rs.QueuedIDs[line] {
			if marker, ok := markers[id]; ok {
				if why = s.Admitted(s, marker); why != "" {
					break
				}
			}
		}

		if why != "" {
			s.dropQueuedLine(name, line, why)
		}
	}

	if len(rs.Inbox) == 0 || rs.Inbox[0] != head {
		rs.clearTries()
	}
}

// dropQueuedLine takes a line out of a role's queue, its card closed as dropped with why, with the ids it carries: an ack
// of it never delivered goes too.
func (s *Shift) dropQueuedLine(name, line, why string) {
	s.trimInbox(name, func(l string) bool { return l == line }, ClosedDropped, why)

	for _, id := range s.takeIDs(name, line) {
		if a := s.State.Acks[id]; a != nil && a.First.IsZero() {
			delete(s.State.Acks, id)
		}
	}

	s.log(name, "line-refused", "", why+": "+line)
}

// AckWaiting reports whether the line queued under ack id is still in the crew's hands, so what is kept about it (a crew
// line's marker and record) has to stay: in a role's queue, among the lines that failed and may be retried, or
// delivered and waiting for its ack (it may be given back to the queue).
func (s *Shift) AckWaiting(id string) bool {
	if id == "" {
		return false
	}

	if _, ok := s.State.Acks[id]; ok {
		return true
	}

	for _, rs := range s.State.Roles {
		for _, ids := range rs.QueuedIDs {
			if slices.Contains(ids, id) {
				return true
			}
		}

		for _, f := range rs.Failed {
			if slices.Contains(f.IDs, id) {
				return true
			}
		}
	}

	return false
}

// DropWaiting drops the line queued under ack id wherever it still waits undelivered: from its role's queue, or from
// the lines that failed, with why. It reports whether there was one. A line already delivered is not taken back.
func (s *Shift) DropWaiting(id, why string) bool {
	if id == "" {
		return false
	}

	dropped := false

	for _, name := range slices.Sorted(maps.Keys(s.State.Roles)) {
		rs := s.State.Roles[name]

		for _, line := range slices.Clone(rs.Inbox) {
			if slices.Contains(rs.QueuedIDs[line], id) {
				s.dropQueuedLine(name, line, why)

				dropped = true
			}
		}

		before := len(rs.Failed)
		rs.Failed = slices.DeleteFunc(rs.Failed, func(f Failed) bool { return slices.Contains(f.IDs, id) })

		if len(rs.Failed) != before {
			if a := s.State.Acks[id]; a != nil && a.First.IsZero() {
				delete(s.State.Acks, id)
			}

			s.log(name, "line-refused", "", why+": a failed line")

			dropped = true
		}
	}

	return dropped
}
