package shift

import (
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

		if why == "" {
			continue
		}

		s.trimInbox(name, func(l string) bool { return l == line }, ClosedDropped, why)

		for _, id := range s.takeIDs(name, line) {
			if a := s.State.Acks[id]; a != nil && a.First.IsZero() {
				delete(s.State.Acks, id)
			}
		}

		s.log(name, "line-refused", "", why+": "+line)
	}

	if len(rs.Inbox) == 0 || rs.Inbox[0] != head {
		rs.clearTries()
	}
}
