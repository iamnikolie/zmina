package shift

import (
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Ack is a line zmina delivered that waits for its reader's ack: a signal for the dispatcher, a queued line or an
// alarm for a role. Until it is acked it is said again (renotify), listed in the recovery pack and given back after a
// compaction (zmina pending); a task packet has its own acceptance and is not one.
type Ack struct {
	ID   string `json:"id"`
	Role string `json:"role"`
	// Text is the signal (for the dispatcher) or the line, without its id.
	Text string `json:"text"`
	// First and Last are when it was delivered first and last; zero while it waits in a queue.
	First   time.Time `json:"first,omitzero"`
	Last    time.Time `json:"last,omitzero"`
	Renotes int       `json:"renotes,omitempty"`
}

const (
	// acksMax is how many unacked lines are kept; past it the oldest is dropped, logged.
	acksMax = 256
	// renotesMax is how many times a line is said again; then it stays listed (pending, the pack) and is not said.
	renotesMax = 3
)

// Capped reports that no further repeat will be scheduled. The last one may still be in flight.
func (a Ack) Capped() bool { return a.Renotes >= renotesMax }

var (
	// signalID is the id at the head of a dispatcher's signal part: "S-12 mrs: …".
	signalID = regexp.MustCompile(`^(S-[0-9]+) `)
	// trackedTail is the id in a tracked line's tail, at its very end, the only place zmina puts it:
	// "… (zmina S-14)", "… (zmina S-14, still pending since …)".
	trackedTail = regexp.MustCompile(`\(zmina (S-[0-9]+)(?:, still pending since [^()]*)?\)$`)
)

// signalBody is a signal without the id and the "still pending" mark it carries once it was delivered.
func signalBody(sig string) string {
	if m := signalID.FindStringSubmatch(sig); m != nil {
		sig = strings.TrimPrefix(sig, m[0])
		if rest, ok := strings.CutPrefix(sig, "(still pending since "); ok {
			if _, after, ok := strings.Cut(rest, ") "); ok {
				sig = after
			}
		}
	}

	return sig
}

// newAck records a line that waits for an ack and returns its id.
func (s *Shift) newAck(role, text string) string {
	if s.State.Acks == nil {
		s.State.Acks = map[string]*Ack{}
	}

	if len(s.State.Acks) >= acksMax {
		oldest := slices.MinFunc(slices.Collect(maps.Values(s.State.Acks)), func(a, b *Ack) int {
			return ackNum(a.ID) - ackNum(b.ID)
		})
		delete(s.State.Acks, oldest.ID)
		s.log(oldest.Role, "ack-dropped", "", oldest.ID+" (over "+strconv.Itoa(acksMax)+" unacked): "+oldest.Text)
	}

	s.State.AckSeq++
	id := "S-" + strconv.Itoa(s.State.AckSeq)
	s.State.Acks[id] = &Ack{ID: id, Role: role, Text: text}

	return id
}

func ackNum(id string) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(id, "S-"))

	return n
}

// lineSuffix is what a tracked line carries: its id, and since when it waits once it is said again. The line names
// no command: the role's own boot line says how to ack (a command inside a message from another session reads as
// that session asking for it).
func (s *Shift) lineSuffix(a *Ack) string {
	since := ""
	if !a.First.IsZero() {
		since = ", still pending since " + s.clock(a.First)
	}

	return " (zmina " + a.ID + since + ")"
}

// clock is a time as a line shows it, on the crew's clock.
func (s *Shift) clock(t time.Time) string { return t.In(s.Crew.Location()).Format("Mon 2 Jan 15:04") }

// acking reports whether a role's lines wait for its ack: it runs, or will run, with zmina's settings and the boot line
// that tells it of acks (socket delivery). A role started by an earlier zmina is not told, and is left as it was.
func (s *Shift) acking(name string) bool {
	if s.has(name) {
		return s.State.Role(name).Inbound
	}

	r, err := s.Role(name)

	return err == nil && s.inbound(r)
}

// Acks says whether a line queued for a role now carries an id the role acks, and whether it ever will: a role whose
// lines are typed into its prompt (delivery: tmux, or a runtime with no channel of its own) never acks; one that is up
// from an earlier zmina acks once it is restarted.
func (s *Shift) Acks(name string) (now, ever bool) {
	r, err := s.Role(name)
	if err != nil {
		return false, false
	}

	return s.acking(name), s.inbound(r)
}

// trackLine gives a queued line its id when its role acks: it returns the line to queue and its id, "" for none.
// The id is kept with the line (QueuedIDs) from here on; the line's text is never read for it.
func (s *Shift) trackLine(role, line string) (string, string) {
	if !s.acking(role) {
		return line, ""
	}

	a := s.State.Acks[s.newAck(role, line)]
	line += s.lineSuffix(a)
	s.carryIDs(role, line, []string{a.ID})

	return line, a.ID
}

// delivered marks the tracked lines of these ids as delivered now.
func (s *Shift) delivered(ids []string, now time.Time) {
	for _, id := range ids {
		if a := s.State.Acks[id]; a != nil {
			if a.First.IsZero() {
				a.First = now
			}

			a.Last = now
		}
	}

	// A line of a role on another node is in its reader's conversation once it went.
	s.stageIDs(ids, "submitted", CrewPrefix)
}

// SignalBody is a dispatcher's signal without its id and its "still pending" mark: the note as it was taken.
func SignalBody(sig string) string { return signalBody(sig) }

// noteID is the id a new signal for the dispatcher waits for its ack under, "" for none: a watch's note has its
// own ack, an info line waits for none, and a dispatcher started by an earlier zmina is not told of acks.
func (s *Shift) noteID(note string) string {
	if src, _, _ := strings.Cut(note, ": "); s.Crew.Watches[src] != nil || s.isInfo(note) || !s.acking(s.Crew.Dispatcher) {
		return ""
	}

	return s.newAck(s.Crew.Dispatcher, note)
}

// signalPart is a dispatcher's signal as its line carries it: with its id, a new one for a signal never delivered
// (watch notes have their own ack, and are left as they are). It returns the part and its id, "" for none.
func (s *Shift) signalPart(sig string) (string, string) {
	if m := signalID.FindStringSubmatch(sig); m != nil {
		return sig, m[1]
	}

	id := s.noteID(sig)
	if id == "" {
		return sig, ""
	}

	return id + " " + sig, id
}

// ackTail is the end of the dispatcher's line: which of its signals wait for the ack.
func ackTail(ids []string) string {
	if len(ids) == 0 {
		return ""
	}

	return " (zmina " + strings.Join(ids, " ") + ")"
}

// renotify says again each line that waits for an ack past the crew's renotify since it was last delivered, while
// its role is up and the line is not queued or in flight: a signal goes back to the dispatcher's signals, a line to
// its role's queue. After renotesMax times it is only listed.
func (s *Shift) renotify(now time.Time) {
	for _, name := range slices.Sorted(maps.Keys(s.State.Roles)) {
		s.reconcileInterrupted(name)
	}
	s.dropSlashAcks()
	s.dropOrphanAcks()

	every := s.Crew.RenotifyD()
	if every <= 0 {
		return
	}

	for _, id := range slices.SortedFunc(maps.Keys(s.State.Acks), func(a, b string) int { return ackNum(a) - ackNum(b) }) {
		a := s.State.Acks[id]
		if a.Last.IsZero() || a.Capped() || s.planHeld(a.Role, now) || !s.has(a.Role) || s.inFlight(a) {
			continue
		}

		// A role started fresh or trimmed since got the line in its boot brief (zmina pending --brief): the clock runs
		// from then, so the line is not said twice.
		told := a.Last
		if rs := s.State.Role(a.Role); rs.Started.After(told) || rs.Trimmed.After(told) {
			told = latest(rs.Started, rs.Trimmed)
		}

		if now.Sub(told) < every {
			continue
		}

		a.Renotes++
		a.Last = now

		if a.Role == s.Crew.Dispatcher {
			s.State.Signals = append(s.State.Signals, a.ID+" (still pending since "+s.clock(a.First)+") "+a.Text)
		} else {
			line := a.Text + s.lineSuffix(a)
			// A line whose typing broke unclearly has no record but its card: said again, it is a new card's, and the old
			// one is finished first, so that the new delivery is never noted on it.
			s.cardsAckedBy(a.Role, a.ID, ClosedDropped, "said again by its ack", now)
			s.enqueue(a.Role, line, Facts{From: "zmina"})
			s.carryIDs(a.Role, line, []string{a.ID})
		}

		s.log(a.Role, "renoted", "", a.ID+" "+a.Text)
	}
}

// dropOrphanAcks removes legacy records that never reached a reader and have no delivery left to carry them.
// A queued or failed line may still be retried, so its id stays. Delivered lines always remain until acked.
func (s *Shift) dropOrphanAcks() {
	for id, a := range s.State.Acks {
		if !a.First.IsZero() || a.Role == s.Crew.Dispatcher && slices.ContainsFunc(s.State.Signals, func(sig string) bool { return queuedSignalID(sig) == id }) {
			continue
		}
		rs := s.State.Roles[a.Role]
		if rs != nil && s.inFlight(a) {
			continue
		}
		if rs != nil && slices.ContainsFunc(rs.Failed, func(f Failed) bool { return slices.Contains(f.IDs, id) }) {
			continue
		}
		delete(s.State.Acks, id)
		s.log(a.Role, "ack-dropped", "", id+" (never delivered and no queued line): "+a.Text)
	}
}

// dropSlashAcks lets go of the slash commands an earlier zmina tracked: nothing acks a command, and said again it
// runs again with its id for an argument. Its queued and failed copies are known by the id they carry: once the
// command was typed they go, one never typed stays as the command alone, untracked.
func (s *Shift) dropSlashAcks() {
	for _, id := range slices.SortedFunc(maps.Keys(s.State.Acks), func(a, b string) int { return ackNum(a) - ackNum(b) }) {
		a := s.State.Acks[id]
		if !slashCommand(a.Text) {
			continue
		}

		delete(s.State.Acks, id)
		s.log(a.Role, "ack-dropped", "", a.ID+" (a slash command, never acked): "+a.Text)

		rs := s.State.Roles[a.Role]
		if rs == nil {
			continue
		}

		typed := !a.First.IsZero()
		inbox := rs.Inbox[:0:0]

		for _, line := range rs.Inbox {
			if !slices.Contains(rs.QueuedIDs[line], a.ID) {
				inbox = append(inbox, line)

				continue
			}

			const why = "a slash command is never acked"

			if typed {
				s.log(a.Role, "dropped-queued", "", line)
				s.cardClose(a.Role, line, ClosedDropped, why, s.cardNow())
			} else {
				inbox = append(inbox, a.Text)
				s.cardClose(a.Role, line, ClosedDropped, why+": queued as the command alone", s.cardNow())
				s.cardNew(a.Role, a.Text, Facts{From: "zmina"})
			}
		}

		for line, ids := range rs.QueuedIDs {
			if slices.Contains(ids, a.ID) {
				delete(rs.QueuedIDs, line)
			}
		}

		rs.Inbox = inbox
		s.trimFailed(a.Role, func(f Failed) bool { return typed && slices.Contains(f.IDs, a.ID) }, ClosedDropped, "a slash command is never acked")

		for i := range rs.Failed {
			if f := &rs.Failed[i]; slices.Contains(f.IDs, a.ID) {
				f.Line, f.IDs = a.Text, nil
			}
		}
	}
}

// inFlight reports whether a tracked line is queued, typed but not landed, or posted but not seen: by the ids each
// of those keeps, never by a line's text.
func (s *Shift) inFlight(a *Ack) bool {
	if a.Role == s.Crew.Dispatcher && slices.ContainsFunc(s.State.Signals, func(sig string) bool {
		return queuedSignalID(sig) == a.ID
	}) {
		return true
	}

	rs := s.State.Role(a.Role)
	if slices.ContainsFunc(rs.Inbox, func(l string) bool { return slices.Contains(rs.QueuedIDs[l], a.ID) }) {
		return true
	}

	if rs.Sent != nil && slices.Contains(rs.Sent.IDs, a.ID) {
		return true
	}

	return slices.ContainsFunc(rs.Posted, func(p Posted) bool { return slices.Contains(p.IDs, a.ID) })
}

// AckLines acks lines by id, or with all every line of the role. An id that waits for no ack (acked already, said
// again after a compaction, dropped) or that is another role's line is skipped with a warning, so the rest are acked
// all the same; caller is who acks, and only "hand" (the owner, at a shell) acks another role's lines, by id or
// with all. It returns the
// ids acked and the warnings.
func (s *Shift) AckLines(ids []string, all bool, role, caller string) ([]string, []string) {
	if all {
		ids = nil

		for _, a := range s.State.Acks {
			if a.Role == role {
				ids = append(ids, a.ID)
			}
		}
	}

	var acked, warn []string

	for _, id := range ids {
		id = strings.ToUpper(strings.TrimSpace(id))
		if !strings.HasPrefix(id, "S-") {
			id = "S-" + id
		}

		a := s.State.Acks[id]

		switch {
		case a == nil:
			warn = append(warn, id+" waits for no ack: acked already, or dropped (zmina lines lists the ones that do)")
		case caller != "hand" && caller != "" && a.Role != caller:
			warn = append(warn, id+" is "+a.Role+"'s line, not "+caller+"'s: left for "+a.Role+" to ack")
		case !slices.Contains(acked, id):
			acked = append(acked, id)
		}
	}

	slices.SortFunc(acked, func(a, b string) int { return ackNum(a) - ackNum(b) })

	for _, id := range acked {
		a := s.State.Acks[id]
		delete(s.State.Acks, id)
		s.log(a.Role, "acked", "", id+" "+a.Text)
		s.dropQueued(a)
		s.cardsAckedBy(a.Role, id, ClosedAcked, "its reader acked it", s.cardNow())

		// A plain tell is read once its line is acked; a report only when the dispatcher says it consumed the
		// report itself (zmina lines receipts read), never by acking the notice that points to it.
		if a.Role == s.Crew.Dispatcher {
			s.stageIDs([]string{id}, "read", TellPrefix)
		}

		// A line of a role on another node is read only by its own reader's ack, never by the owner's on its behalf.
		if caller == a.Role {
			s.stageIDs([]string{id}, "read", CrewPrefix)
		}
	}

	return acked, warn
}

// dropQueued takes what its reader acked out of where it still waits: the dispatcher's signals (one it read in zmina
// queue ls, or one said again), a role's queue. What the reader already has is not posted again. A queued item is
// known by the ids zmina keeps with it (a signal's leading id, a queued line's QueuedIDs), never by what its text
// quotes; a queued line that carries other ids too keeps waiting for them.
func (s *Shift) dropQueued(a *Ack) {
	if a.Role == s.Crew.Dispatcher {
		for _, sig := range slices.Clone(s.State.Signals) {
			if queuedSignalID(sig) == a.ID {
				s.dropSignal(sig)
				s.log(a.Role, "acked-queued", "", sig)
			}
		}
	}

	rs := s.State.Roles[a.Role]
	if rs == nil {
		return
	}

	for line, ids := range rs.QueuedIDs {
		if !slices.Contains(ids, a.ID) {
			continue
		}

		if ids = slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id == a.ID }); len(ids) > 0 {
			rs.QueuedIDs[line] = ids

			continue
		}

		delete(rs.QueuedIDs, line)

		if slices.Contains(rs.Inbox, line) {
			s.trimInbox(a.Role, func(v string) bool { return v == line }, ClosedAcked, "its reader acked it before it went")
			s.log(a.Role, "acked-queued", "", line)
		}
	}

	s.clearInFlight(rs, a)
}

// clearInFlight takes what its reader acked out of the records that follow a line after it left the queue: the failed
// lines, the lines posted and not yet seen, the line typed and not yet landed. The reader has it, so none of them may
// stay (a failed mark nothing would ever clear, a posted line that turns failed once it is over ten minutes old). A
// record goes when everything it carries is acked (ackedWhole): a post to the dispatcher made of parts goes when every
// part is an acked signal, and while a note or an info line (a part with no id, which no ack closes) is in it, it stays
// as it was, to be seen, failed or given back by its parts as without the ack (giveBack leaves the acked ones out). A
// posted line closes as it does when it shows. A typed line closes as it does when it lands, and only then: one still
// in the input line has not landed, and landed finishes it (presses Enter again, or clears the input), where an ack
// that dropped the record would leave a draft nothing clears. The ack is recorded on that record (Sent.AckedIDs), so that
// landed can tell a line its reader acked from one whose ack is merely gone.
func (s *Shift) clearInFlight(rs *RoleState, a *Ack) {
	mine := func(ids []string, parts []Part) bool { return slices.Contains(ids, a.ID) && s.ackedWhole(ids, parts) }
	dispatcher := a.Role == s.Crew.Dispatcher
	ch, dir := s.peerFor(a.Role)

	rs.Failed = slices.DeleteFunc(rs.Failed, func(f Failed) bool {
		if !mine(f.IDs, f.Parts) {
			return false
		}

		// The sender may have stopped after placing a reminder in a
		// bridge inbox. Its original receipt still identifies that file.
		if r, ok := f.interrupted(); ok {
			withdraw(ch, dir, Posted{Session: r.Session, MsgID: r.ID})
			if dispatcher {
				s.stageIDs(f.IDs, "submitted")
				s.closeInfo(a.Role, f.Parts, "seen")
			}
		}
		s.log(a.Role, "acked-cleared", "", "failed: "+f.Line)
		s.cardsClosed(a.Role, f.Line, f.Parts, ClosedAcked, "its reader acked it")

		return true
	})

	rs.Posted = slices.DeleteFunc(rs.Posted, func(p Posted) bool {
		if !mine(p.IDs, p.Parts) {
			return false
		}

		s.log(a.Role, "acked-cleared", "", "posted: "+p.Line)
		s.cardsClosed(a.Role, p.Line, p.Parts, ClosedAcked, "its reader acked it")

		// A line still waiting in a bridge's inbox as a file goes with its record: the next bridge would run a line its
		// reader has already. One the bridge took is left alone (Withdraw).
		withdraw(ch, dir, p)

		if dispatcher {
			s.stageIDs(p.IDs, "submitted")
			s.closeInfo(a.Role, p.Parts, "seen")
		}

		return true
	})

	if sent := rs.Sent; sent != nil && slices.Contains(sent.IDs, a.ID) {
		// The ack is recorded on the line, id by id: landed needs to know which of its ids were acked, not which are
		// missing among the acks.
		if !slices.Contains(sent.AckedIDs, a.ID) {
			sent.AckedIDs = append(sent.AckedIDs, a.ID)
		}

		if landed, _ := s.typedLanded(a.Role, sent); landed && mine(sent.IDs, sent.Parts) {
			s.log(a.Role, "acked-cleared", "", "typed: "+sent.Line)
			s.closeTypedAs(a.Role, ClosedAcked)
		}
	}
}

// ackedExplicitly reports whether every id a typed line carries was acked by name (AckedIDs) and none of its parts lacks
// an id: only then is the line one its readers have, whatever the acks hold.
func ackedExplicitly(sent *Sent) bool {
	return len(sent.IDs) > 0 && !slices.ContainsFunc(sent.IDs, func(id string) bool { return !slices.Contains(sent.AckedIDs, id) }) &&
		!slices.ContainsFunc(sent.Parts, func(p Part) bool { return len(p.IDs) == 0 })
}

// ackedWhole reports whether an in-flight record is acked in full: a line (no parts) when every id it carries is, a
// post made of parts when every part is. A part with no id is never acked, whatever its text says.
func (s *Shift) ackedWhole(ids []string, parts []Part) bool {
	if len(parts) == 0 {
		return s.acked(ids)
	}

	return !slices.ContainsFunc(parts, func(p Part) bool { return !s.acked(p.IDs) })
}

// acked reports whether every id of an item was acked meanwhile: it carries some, and none still waits. An item
// with no ids is never acked, whatever its text says.
func (s *Shift) acked(ids []string) bool {
	return len(ids) > 0 && !slices.ContainsFunc(ids, func(id string) bool { return s.State.Acks[id] != nil })
}

// giveBack puts what never reached a role back where it waited, each item with its own ids: a line or post to the
// dispatcher by its parts (its own queued lines back in its queue, signals back in the signals, notices back in the
// notes), any other line whole. An item whose every id its reader acked meanwhile stays out: the reader has it. It
// returns the lines for the head of the role's queue.
func (s *Shift) giveBack(name, line string, ids []string, parts []Part) []string {
	now := s.cardNow()

	if len(parts) == 0 {
		if s.acked(ids) {
			s.log(name, "acked-queued", "", line)
			s.cardClose(name, line, ClosedAcked, "its reader acked it before it went back", now)

			return nil
		}

		// A session change can return a post after the beat pruned the queue.
		if s.staleTaskPacket(name, line) {
			s.cardClose(name, line, ClosedDropped, "the task no longer needs this packet", now)
			return nil
		}

		s.carryIDs(name, line, ids)

		return []string{line}
	}

	// The composed line (signals and notes) does not go back as itself: its parts go back, each where it waited.
	if composedOf(parts) {
		s.cardClose(name, line, ClosedGivenBack, "its parts went back where they waited", now)
	}

	var lines, sigs, notes []string

	for _, p := range parts {
		switch {
		case s.acked(p.IDs):
			s.log(name, "acked-queued", "", p.Line+p.Signal)

			if p.Line != "" {
				s.cardClose(name, p.Line, ClosedAcked, "its reader acked it before it went back", now)
			}

		case s.staleTaskPacket(name, p.Line):
			s.cardClose(name, p.Line, ClosedDropped, "the task no longer needs this packet", now)
		case p.Line != "":
			lines = append(lines, p.Line)
			s.carryIDs(name, p.Line, p.IDs)
		case p.Signal != "":
			if slices.Contains(s.State.Signals, p.Signal) || slices.Contains(sigs, p.Signal) {
				continue
			}

			sigs = append(sigs, p.Signal)

			if p.Count > 1 {
				if s.State.SignalCounts == nil {
					s.State.SignalCounts = map[string]int{}
				}

				s.State.SignalCounts[p.Signal] = p.Count
			}

			if !p.Sent.IsZero() {
				if s.State.SignalSent == nil {
					s.State.SignalSent = map[string]time.Time{}
				}

				s.State.SignalSent[p.Signal] = p.Sent
			}
		default:
			for _, n := range p.Notes {
				if !slices.Contains(s.State.Notes, n) && !slices.Contains(notes, n) {
					notes = append(notes, n)
				}
			}
		}
	}

	s.State.Signals = append(sigs, s.State.Signals...)
	s.State.Notes = append(notes, s.State.Notes...)

	return lines
}

// QueuedSignalID is queuedSignalID for the node's reports.
func QueuedSignalID(sig string) string { return queuedSignalID(sig) }

// carryIDs keeps the S-ids a line given back to a role's queue carries, for when it goes again.
func (s *Shift) carryIDs(name, line string, ids []string) {
	if len(ids) == 0 {
		return
	}

	rs := s.State.Role(name)
	if rs.QueuedIDs == nil {
		rs.QueuedIDs = map[string][]string{}
	}

	for _, id := range ids {
		if !slices.Contains(rs.QueuedIDs[line], id) {
			rs.QueuedIDs[line] = append(rs.QueuedIDs[line], id)
		}
	}
}

// takeIDs are the S-ids a role's queued line carries, for a line that leaves the queue.
func (s *Shift) takeIDs(name, line string) []string {
	rs := s.State.Role(name)
	ids := slices.Clone(rs.QueuedIDs[line])
	delete(rs.QueuedIDs, line)

	return ids
}

// queuedSignalID is the id a dispatcher's signal waits under: the one at its head, "" for none.
func queuedSignalID(sig string) string {
	if m := signalID.FindStringSubmatch(sig); m != nil {
		return m[1]
	}

	return ""
}

// DropSignal is dropSignal for the node's reports.
func (s *Shift) DropSignal(sig string) { s.dropSignal(sig) }

// dropSignal takes a signal out of the dispatcher's queue with what is kept about it; the ack of one never delivered
// goes with it.
func (s *Shift) dropSignal(sig string) {
	s.State.Signals = slices.DeleteFunc(s.State.Signals, func(v string) bool { return v == sig })
	delete(s.State.SignalCounts, sig)
	delete(s.State.SignalSent, sig)

	if m := signalID.FindStringSubmatch(sig); m != nil {
		if a := s.State.Acks[m[1]]; a != nil && a.First.IsZero() {
			delete(s.State.Acks, m[1])
		}
	}
}

// stageIDs records a stage for the lines of other crews bound to these signal ids (MessageIDs), only those whose
// marker starts with prefix when one is given.
func (s *Shift) stageIDs(ids []string, stage string, prefix ...string) {
	for marker, id := range s.State.MessageIDs {
		if len(prefix) > 0 && !strings.HasPrefix(marker, prefix[0]) {
			continue
		}

		if slices.Contains(ids, id) {
			s.markerStage(marker, stage)
		}
	}
}

// BindMessage binds a line of another crew (its marker) to the signal it was queued as, by the signal's id.
func (s *Shift) BindMessage(marker, id string) {
	if id == "" {
		return
	}

	if s.State.MessageIDs == nil {
		s.State.MessageIDs = map[string]string{}
	}

	s.State.MessageIDs[marker] = id
}

// ForgetMessage drops what is kept of a line of another crew by its marker.
func (s *Shift) ForgetMessage(marker string) {
	delete(s.State.MessageStages, marker)
	delete(s.State.MessageLines, marker)
	delete(s.State.MessageIDs, marker)
}

// MessageStage is markerStage for a line taken from another node: its first stage, recorded where it was queued.
func (s *Shift) MessageStage(marker, stage string) { s.markerStage(marker, stage) }

// markerStage records a stage of a line from another crew by its marker, the first time it is reached.
func (s *Shift) markerStage(marker, stage string) {
	if s.State.MessageStages == nil {
		s.State.MessageStages = map[string]map[string]time.Time{}
	}

	if s.State.MessageStages[marker] == nil {
		s.State.MessageStages[marker] = map[string]time.Time{}
	}

	if _, ok := s.State.MessageStages[marker][stage]; !ok {
		s.State.MessageStages[marker][stage] = s.Now().UTC()
	}
}

// CrewPrefix opens the marker of a line a role of this crew on another node sent to a role here: "crew/<envelope id>".
// Its stages are the delivery track of mesh's typed body: queued, submitted, read.
const CrewPrefix = "crew/"

// TellPrefix opens the marker of a line another crew sent with plain zmina tell: "tell/<envelope id>".
const TellPrefix = "tell/"

// Pending is the lines that wait for an ack, oldest first; one role's, or every role's when role is empty.
func (s *Shift) Pending(role string) []Ack {
	var out []Ack

	for _, a := range s.State.Acks {
		if role == "" || a.Role == role {
			out = append(out, *a)
		}
	}

	slices.SortFunc(out, func(a, b Ack) int { return ackNum(a.ID) - ackNum(b.ID) })

	return out
}

// briefMax is how many unacked lines a brief lists, the newest; the rest are counted.
const briefMax = 20

// PendingBrief is what a role is told when its session starts, resumes, or has its context compacted or cleared: with
// tagRule the rule of its start's tag (the only way a Claude role learns it: its boot line, in a command line any local
// user can read, names none; the start saves the tag before the session runs, so this is the tag of that start), the
// lines it has not acked — the newest briefMax — for the dispatcher the watch keys that wait, and the doorbells it was
// rung whose lines it has not fetched. Empty when nothing is to be told.
func (s *Shift) PendingBrief(role string, tagRule bool) string {
	var parts []string

	for _, a := range s.Pending(role) {
		if a.First.IsZero() {
			continue // still queued: it comes anyway
		}

		parts = append(parts, a.ID+" (since "+s.clock(a.First)+") "+a.Text)
	}

	more := 0
	if len(parts) > briefMax {
		more, parts = len(parts)-briefMax, parts[len(parts)-briefMax:]
	}

	if role == s.Crew.Dispatcher {
		for _, k := range s.WaitingKeys() {
			parts = append(parts, "watch "+k.Watch+": "+k.Line()+" (ack: "+k.AckCommand()+")")
		}
	}

	var out []string

	if rs := s.State.Roles[role]; tagRule && rs != nil && rs.Inbound && rs.Tag != "" && role != "" {
		out = append(out, InboxRule(rs.Tag))
	}

	if len(parts) > 0 {
		list := "[zmina] These lines still wait for your ack — act on each, then ack it (zmina ack <ids>):\n- " +
			strings.Join(parts, "\n- ")
		if more > 0 {
			list += "\n- and " + strconv.Itoa(more) + " older ones: zmina pending"
		}

		out = append(out, list)
	}

	// The doorbells it was rung and has not read are listed with their commands (bell.go): never rung again by themselves.
	if bells := s.bellBrief(role); bells != "" {
		out = append(out, bells)
	}

	return strings.Join(out, "\n\n")
}

// readGuardTimeout is the read guard's timeout in seconds: it answers in milliseconds, and a guard that does not
// answer lets the call go as typed.
const readGuardTimeout = 3

// readGuard reports whether a role (or a copy of it, role#N) starts with the read guard.
func (s *Shift) readGuard(name string) bool {
	base, _, _ := strings.Cut(name, "#")

	r, ok := s.Crew.Roles[base]

	return ok && r.IsClaude() && s.Crew.ReadGuardFor(r)
}

// turnEndTimeout is the Stop hook's timeout in seconds; the hook itself returns in milliseconds (TurnEnd).
const turnEndTimeout = 5

// recordTimeout is the timeout in seconds of the hooks that only record what they are told (_permission-request,
// _stop-failure).
const recordTimeout = 5

// twinStopTimeout is the timeout in seconds of a twin's Stop hook, which reads the end of the transcript for the turn's entry.
const twinStopTimeout = 10

// hookBase is the zmina executable and the crew, as every hook and the status line of a role name them; empty when
// this zmina does not know its own path.
func (s *Shift) hookBase() string {
	if s.Self == "" {
		return ""
	}

	return shellWord(s.Self) + " --crew " + shellWord(s.Crew.Path)
}

// inboundSettings is zmina's own --settings of a role whose lines go to its own channel, started in dir: its hooks,
// the status line tap and the crew file's settings for it, and for a role with a kit what zmina relies on that the
// namespace's user settings no longer give (kitOwn). Other sessions' messages are let in; a hook tells it its tag and
// the lines it has not acked whenever its session starts, resumes, or is compacted or cleared (zmina pending --brief);
// a Stop hook has what waits for it posted once the turn is over (zmina _turn-end, silent, always exit 0); the status
// line is zmina _limits-tap, which records the plan limits and draws the owner's own line (tapStatusLine); a
// PermissionRequest hook records the question an AskUserQuestion puts on the screen (zmina _permission-request). The
// commands and flags these hooks and this line name are an API: a session keeps them for its life and runs them with
// every later zmina: a new line or flag goes into cmd/testdata/hook-lines.txt (TestHookCommandsResolve).
func (s *Shift) inboundSettings(name, dir string) map[string]any {
	settings := map[string]any{"crossSessionInbound": "accept"}

	// skills: the skill list trimmed (description cap, skills by name only or left out); output_cap.bash
	role, _, _ := strings.Cut(name, "#")
	if r, ok := s.Crew.Roles[role]; ok && r.IsClaude() {
		maps.Copy(settings, r.Settings())

		if s.Crew.KitHere(r) {
			kitOwn(r, settings)
		}

		// A twin's auto memory is a folder of its own on each node, which its copies share file by file (twin/<role>.memory).
		if s.Crew.Twins(r) {
			if dir, err := filepath.Abs(s.Crew.Layout().TwinMemory(role)); err == nil {
				settings["autoMemoryDirectory"] = dir
			}
		}
	}

	if base := s.hookBase(); base != "" {
		start := []any{map[string]any{"type": "command", "command": base + " pending --role " + shellWord(name) + " --brief"}}
		stop := []any{map[string]any{"type": "command", "timeout": turnEndTimeout,
			"command": base + " _turn-end --role " + shellWord(name) + " >/dev/null 2>&1 || true"}}
		// A compaction ends no turn, so no Stop hook runs after it: the start hook Claude Code runs once it is over
		// (source compact) has what waits posted too.
		hooks := map[string]any{
			"SessionStart": []any{map[string]any{"hooks": start}, map[string]any{"matcher": "compact", "hooks": stop}},
			"Stop":         []any{map[string]any{"hooks": stop}},
		}
		// The read guard (read_guard): a big cat, sed, head or tail becomes zmina read, a Read of a big file without
		// offset or limit is answered with its outline. Silent and exit 0 whenever it does not step in.
		if s.readGuard(name) {
			guard := []any{map[string]any{"type": "command", "timeout": readGuardTimeout,
				"command": base + " _read-guard --role " + shellWord(name)}}
			hooks["PreToolUse"] = []any{map[string]any{"matcher": "Bash|Read", "hooks": guard}}
		}

		// The ticker trims or restarts a role only between turns: inside a long turn, after each tool call, the in-turn check
		// (zmina _context-check) tells it once past its context_max (else restart_at) to end the turn. Silent, exit 0 always.
		if r, ok := s.Crew.Roles[role]; ok && (r.ContextLimit() > 0 || r.RestartContext() > 0 && role != s.Crew.Dispatcher) {
			hooks["PostToolUse"] = []any{map[string]any{"hooks": []any{map[string]any{"type": "command",
				"timeout": recordTimeout, "command": base + " _context-check --role " + shellWord(name)}}}}
		}

		// A twin's copy (twin: true) shares its turns with its other copies (zmina _twin-feed): the hook writes an entry when a
		// turn begins and when it ends, and tells the copy, at the start of a turn and after each tool call, what its twins did
		// since it last looked. Exit 0 always; it prints only the additionalContext of what it tells.
		var twinStopFailure map[string]any

		if r, ok := s.Crew.Roles[role]; ok && s.Crew.Twins(r) {
			feed := base + " _twin-feed --role " + shellWord(name)
			tell := []any{map[string]any{"type": "command", "timeout": recordTimeout, "command": feed}}
			hooks["UserPromptSubmit"] = []any{map[string]any{"hooks": tell}}
			post, _ := hooks["PostToolUse"].([]any)
			hooks["PostToolUse"] = append(post, map[string]any{"hooks": tell})
			end := map[string]any{"hooks": []any{map[string]any{"type": "command", "timeout": twinStopTimeout,
				"command": feed + " >/dev/null 2>&1 || true"}}}
			stop, _ := hooks["Stop"].([]any)
			hooks["Stop"] = append(stop, end)
			twinStopFailure = end
		}

		// The question a role puts to the owner (AskUserQuestion) is recorded as it is shown, so zmina need not read it
		// off the screen (zmina _permission-request). Silent, no decision, exit 0 always.
		hooks["PermissionRequest"] = []any{map[string]any{"hooks": []any{map[string]any{"type": "command",
			"timeout": recordTimeout, "command": base + " _permission-request --role " + shellWord(name) + " >/dev/null 2>&1 || true"}}}}

		// A turn that ends on an API error runs no Stop hook; its StopFailure hook records the error for the views and the
		// dispatcher's note, and has what waits for the role posted as a Stop hook would (zmina _stop-failure). Silent,
		// exit 0 always.
		hooks["StopFailure"] = []any{map[string]any{"hooks": []any{map[string]any{"type": "command",
			"timeout": recordTimeout, "command": base + " _stop-failure --role " + shellWord(name) + " >/dev/null 2>&1 || true"}}}}

		// A twin's turn that ends on an API error ends its busy entry too: the same hook, run on StopFailure.
		if twinStopFailure != nil {
			hooks["StopFailure"] = append(hooks["StopFailure"].([]any), twinStopFailure)
		}

		settings["hooks"] = hooks
		settings["statusLine"] = s.tapStatusLine(name, base, dir)
	}

	return settings
}

// latest is the later of two times.
func latest(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}

	return a
}
