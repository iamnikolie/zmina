package shift

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/antigravity"
	"github.com/iamnikolie/zmina/internal/codex"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/peer"
	"github.com/iamnikolie/zmina/internal/registry"
)

// postedWait is how long a line posted to a role's inbox socket may go unseen in its conversation, the role sitting
// idle, before it is kept as failed: the session held or dropped it.
const postedWait = 10 * time.Minute

// postedNever is the failure of a posted line the conversation never showed.
const postedNever = "posted to its inbox socket, never seen in its conversation (held or dropped); inspect before retry"

// channel is a role's agent's own channel and the place its deliveries are looked up in: a Claude session's inbox
// socket (the namespace), a Codex or Antigravity bridge's inbox (its directory). Nil: lines are typed.
func (s *Shift) channel(r *crew.Role) (Peer, string) {
	if r.IsCodex() {
		return s.CodexInbox, codex.InboxDir(filepath.Join(s.Crew.StateDir(), "codex"), r.Session)
	}

	if r.IsAntigravity() {
		return s.AntigravityInbox, antigravity.InboxDir(s.antigravityDir(), r.Session)
	}
	if r.IsPass() {
		return s.CodexInbox, codex.InboxDir(s.PassDir(), r.Session)
	}

	return s.Peer, s.Crew.Namespace
}

// peerFor is channel by role name. An old name's entry (was:), which the fold settles before it joins the role, is
// looked up where the old name ran (wasRole): its bridge's inbox is its own session's, not the role's.
func (s *Shift) peerFor(name string) (Peer, string) {
	r, err := s.Role(name)
	if err != nil {
		return nil, ""
	}

	if s.Crew.Canonical(name) != name {
		r = s.wasRole(name, r)
	}

	return s.channel(r)
}

// inbound reports whether a role's lines go to its own channel: a Claude role starts with zmina's settings, and
// either is told so at boot.
func (s *Shift) inbound(r *crew.Role) bool {
	p, _ := s.channel(r)

	return p != nil && s.Crew.DeliveryFor(r) == crew.DeliveryNative
}

// native is the session a role's lines are posted to: a role started on its own channel, its boot over (booted), whose
// session takes posts (a Claude inbox socket zmina can write, a bridge with an inbox) and was told the tag of its start
// (tagKnown). Nil: its lines are typed, or for a session not told its tag held (tagHeld).
func (s *Shift) native(name string, now time.Time) *registry.Session {
	p, _ := s.peerFor(name)
	if p == nil {
		return nil
	}

	rs := s.State.Role(name)
	if !rs.Inbound || rs.Tag == "" || !s.booted(name, now) {
		return nil
	}

	sess := s.session(name)
	if sess == nil || !p.Usable(sess) {
		return nil
	}

	if r, err := s.Role(name); err != nil || !s.tagKnown(name, r, sess) {
		return nil
	}

	return sess
}

// quiet reports whether a posted line would start a turn rather than join one: the session is idle, or its last turn
// is over while a background shell or agent keeps its status off idle. Never while it shows a dialog.
func (s *Shift) quiet(name string, sess *registry.Session) bool {
	switch sess.Status {
	case "idle":
		return true
	case "waiting":
		return false
	}

	turn, err := s.registryFor(name).Last(sess.SessionID)

	return err == nil && turn.Ended
}

// post posts a line to the role's own channel, behind this start's tag, and follows it until its conversation shows
// it. A post whose write broke after it started is followed the same way (the session may have it), never posted
// again; an error wrapping peer.ErrUnavailable means nothing reached the session.
func (s *Shift) post(name string, sess *registry.Session, line string, now time.Time) error {
	return s.postAs(name, sess, line, line, now)
}

// postAs is post for a text whose events say something else of it than the text itself: what, which a joined post gives as
// how many lines it joins (postJoined).
func (s *Shift) postAs(name string, sess *registry.Session, line, what string, now time.Time) error {
	return s.postText(name, sess, line, line, what, now, deliveryPlan{})
}

// postText is postAs for a line that goes out as another text: sent is what is posted, and line what the record of the
// post keeps, which every later step (shown, given back, failed, acked) acts on. A queued line that carries a crossing
// mark (crossing.go) is posted behind it and recorded as it was queued. A post is found shown by the message's id, never
// by its text, so what goes in front of the line changes nothing there.
func (s *Shift) postText(name string, sess *registry.Session, sent, line, what string, now time.Time, plan deliveryPlan) error {
	p, ns := s.peerFor(name)
	rs := s.State.Role(name)

	n := 1
	if last := rs.LastPost; last != nil && last.Session == sess.SessionID && last.Sum == postSum(sent) {
		n = last.N + 1
	}

	out := tagMark(rs.Tag) + " " + againMark(n) + sent
	post := p.Post
	receipt := postReceipt{Session: sess.SessionID}
	if channel, ok := p.(reservingPeer); ok {
		id, err := channel.NewPostID()
		if err != nil {
			return err
		}
		receipt.ID = id
		receipt.Packets = s.packetReceipts(name, rs.Inbox[:plan.inbox])
		post = func(ns string, sess *registry.Session, text string) (string, error) {
			return channel.PostWithID(ns, sess, text, id)
		}
	}
	if err := s.reserveDelivery(name, line, receipt.reason(), now, plan); err != nil {
		return err
	}
	id, err := post(ns, sess, out)

	var broke *peer.Committed
	if err != nil && (!errors.As(err, &broke) || id == "") {
		// A direct refusal can return without a final save. Undo its
		// reservation only when the channel has started no write.
		if broke == nil && plan.inbox == 0 && len(plan.took) == 0 {
			s.flush()
		}
		return err
	}

	rs.LastPost = &LastPost{Session: sess.SessionID, Sum: postSum(sent), N: n}

	rs.Posted = append(rs.Posted, Posted{Line: line, MsgID: id, Session: sess.SessionID, At: now})

	// A role's line is posted between turns and starts one: its batch window starts again (batch.go). The dispatcher's post may
	// go into a turn it is in, and says so itself.
	if name != s.Crew.Dispatcher {
		s.batched(name, now)
	}

	if broke != nil {
		s.log(name, "post-broken", "", broke.Error()+"; followed until it shows or "+span(postedWait)+" pass: "+what)
	} else {
		s.log(name, "posted", "", what)
	}

	return nil
}

// againMark is what a line posted to a session the n-th time in a row goes out with behind the tag: "[again n] " from the
// second, "" for the first. Claude Code drops a peer message identical to the previous one from the same sender, and
// zmina is the one sender of all it posts, so a line said again (a hand-off refreshed, a nudge, a signal said again)
// must differ from the one before it. The transcript's readers take it off with the tag (registry.cutTag).
func againMark(n int) string {
	if n < 2 {
		return ""
	}

	return "[again " + strconv.Itoa(n) + "] "
}

// postSum is the digest of a posted text that LastPost keeps of it: the text itself is not kept.
func postSum(text string) string {
	sum := sha256.Sum256([]byte(text))

	return hex.EncodeToString(sum[:16])
}

// tagMark is what opens every line posted to a role: zmina and the tag of the role's start.
func tagMark(tag string) string { return "[zmina:" + tag + "]" }

// tag is the tag of a role's start, made the first time it is asked for: by the start itself, which clears the one
// before, so each start has its own.
func (s *Shift) tag(name string) string {
	rs := s.State.Role(name)
	if rs.Tag == "" {
		rs.Tag = s.random(12)
	}

	return rs.Tag
}

// random is n random characters of lower-case base32 (n at most 26): from Random when set, else crypto/rand.
func (s *Shift) random(n int) string {
	if s.Random != nil {
		return s.Random(n)
	}

	return strings.ToLower(rand.Text()[:n])
}

// followPosted settles the role's posted lines: one its conversation shows is done; one that went to a conversation
// that is over (the role restarted) goes back to the head of its queue; one an idle session never showed within
// postedWait is kept as failed (zmina queue). It reports whether a posted line is still unseen.
func (s *Shift) followPosted(name string, now time.Time) bool {
	return s.followPostedAs(name, now, false)
}

// followPostedAs is followPosted for a role whose session is known to be gone (gone: the role is not up, so no
// conversation will ever show its posted lines): a line that is not shown is settled as one whose conversation ended
// (settleEnded).
func (s *Shift) followPostedAs(name string, now time.Time, gone bool) bool {
	rs := s.State.Role(name)
	ch, ns := s.peerFor(name)

	if len(rs.Posted) == 0 || ch == nil {
		return false
	}

	sess := s.session(name)

	var keep, back []Posted

	for _, p := range rs.Posted {
		seen, err := ch.Delivered(ns, p.Session, p.MsgID)
		ended := gone || sess != nil && sess.SessionID != p.Session

		switch {
		case err == nil && seen:
			s.postShown(name, p)
		case ended && stillQueued(ch, ns, p):
			// Its file waits in a bridge's inbox: the next bridge takes it, and this record closes then. Unless it meant
			// the session that is gone alone: its file is taken out, so that no bridge runs it in the next one (a bridge
			// that lives and changed its thread takes it in that thread). When the file could not be taken out (a bridge
			// took it meanwhile) the record stays, and closes on Delivered.
			if gone && s.postedBound(name, p) && withdraw(ch, ns, p) {
				s.log(name, "dropped", "", "withdrawn from its bridge's inbox, meant for the conversation that ended: "+p.Line)
				s.cardsClosed(name, p.Line, p.Parts, ClosedDropped, "withdrawn from its bridge's inbox, meant for the conversation that ended")

				break
			}

			keep = append(keep, p)
		case ended:
			// A live bridge may have taken the file between the look above and the one at the file: look once more
			// before the line goes back, or it would run twice.
			again, checkErr := ch.Delivered(ns, p.Session, p.MsgID)
			if checkErr == nil && again {
				s.postShown(name, p)
				break
			}
			if checkErr != nil || err != nil {
				// A failed receipt read is not evidence that the line went
				// nowhere. Preserve its identity through receiver recovery.
				why := postReceipt{Session: p.Session, ID: p.MsgID}.reason()
				s.addFailed(name, Failed{Line: p.Line, At: p.At, IDs: p.IDs, Parts: p.Parts, Error: why})
				for _, id := range p.IDs {
					if a := s.State.Acks[id]; a != nil {
						a.Last = time.Time{}
					}
				}
				s.log(name, "type-failed", "", why+": "+p.Line)
				break
			}
			back = append(back, p)
		case sess != nil && now.Sub(p.At) >= postedWait && s.quiet(name, sess):
			s.addFailed(name, Failed{Line: p.Line, Error: postedNever, At: now, IDs: p.IDs, Parts: p.Parts})
			s.log(name, "type-failed", "", postedNever+": "+p.Line)
			s.deliveryFailure(name, p.Line, postedNever)
		default:
			keep = append(keep, p)
		}
	}

	rs.Posted = keep

	if len(back) > 0 {
		lines := make([]string, 0, len(back)+len(rs.Inbox))
		for _, p := range back {
			lines = append(lines, s.requeuePosted(name, p, gone)...)
		}

		s.giveBackHead(name, "its conversation ended before it showed", lines)
	}

	return len(keep) > 0
}

// postShown closes a posted line its conversation showed.
func (s *Shift) postShown(name string, p Posted) {
	// A bell shown is the bell shown, not its lines: they are seen when their body is fetched (syncBells).
	if id := s.bellRecord(name, p.Line, p.Parts); id != "" {
		s.log(name, "bell-shown", "", bellWhat(len(p.Parts), p.Line))
		s.cardsBellShown(name, id, s.cardNow())

		return
	}

	// A joined post is one record of several lines (postJoined): each is seen, and says so.
	if name != s.Crew.Dispatcher && len(p.Parts) > 0 {
		for _, part := range p.Parts {
			s.log(name, "seen", "", part.Line)
		}
	} else {
		s.log(name, "seen", "", p.Line)
	}

	at, by := s.cardNow(), s.seenBy(name)
	for _, line := range postedLines(p.Line, p.Parts) {
		s.cardSeen(name, line, by, at)
	}

	if name == s.Crew.Dispatcher {
		s.stageIDs(p.IDs, "submitted")
		s.closeInfo(name, p.Parts, "seen")
	}
}

// postable reports whether a queued line can go to the inbox socket: a slash command is typed, since a posted one
// arrives as plain text.
func postable(line string) bool { return !slashCommand(line) }

// ownerChat reports a queued line that is the owner's own message from Chat: a line its receipt was made for when the
// owner sent it (only Chat's send writes receipts, so no other sender's text is one, whatever it starts with). It is
// typed into a Claude role's input line, as the owner types at its prompt, so the role reads it as his own turn — never
// posted, where Claude Code frames it as another session's message. A Codex bridge takes it as it takes any line.
func (s *Shift) ownerChat(name, line string) bool {
	if r, err := s.Role(name); err != nil || r.IsBridge() {
		return false
	}

	return s.State.Role(name).ownerMessage(line)
}

// postableFor is postable for a line queued for a role: never the owner's own message (ownerChat), which is typed.
func (s *Shift) postableFor(name, line string) bool {
	return postable(line) && !s.ownerChat(name, line)
}

// slashCommand reports a line the session runs as a command (/compact, /clear) rather than reads.
func slashCommand(line string) bool { return strings.HasPrefix(strings.TrimSpace(line), "/") }

// unavailable reports a post that never started.
func unavailable(err error) bool { return errors.Is(err, peer.ErrUnavailable) }

// TurnOver reports whether a role's session is the one a Stop hook ran for and its turn is over: status idle and
// the transcript showing the turn closed. Claude Code reports idle while its Stop hooks run, before the turn's last
// lines reach the transcript; read then, a boot turn looks unfinished and its first line would wait for the beat.
func (s *Shift) TurnOver(name, sessionID string) bool {
	sess := s.session(name)
	if sess == nil || sess.SessionID != sessionID || sess.Status != "idle" {
		return false
	}

	turn, err := s.registryFor(name).Last(sessionID)

	return err == nil && turn.Ended
}

// TurnEnd posts what waits for a role whose turn just ended (its Stop hook), the way a beat would post it: only to
// its own channel, only past its boot and between turns, each line once the one before it showed, the dispatcher's
// signals before its queue. The only line it types is the owner's own message from Chat (ownerChat), which he waits
// on; a slash command, or a role whose lines are typed, waits for the beat. Before that it decides the role's restart
// for its context (restartAtTurnEnd): the flag the next beat acts on, and the request for its note.
// It returns the lines for the log.
func (s *Shift) TurnEnd(name, sessionID string) []string {
	defer s.FlushCards()

	now := s.Now()

	sess := s.native(name, now)
	if sess == nil || sess.SessionID != sessionID {
		return nil
	}

	// The hook ran for this session: the turn, or the compaction a slash command started, is over, and the command
	// typed before it is done with. What waits for it goes now, not after slashSettle.
	s.State.Role(name).SlashAt = time.Time{}

	if name == s.Crew.Dispatcher {
		if line := s.deliver(now); line != "" {
			return []string{"told the dispatcher: " + line}
		}
	}

	// Pruned first, as deliverInbox prunes: an obsolete task packet must not leave a slash command at the head
	// for deliverInbox to type.
	s.pruneTaskInbox(name)

	// A turn's end is where a busy role is between turns: its restart for its context is decided here, and the note
	// it asks for goes with what follows.
	restart := s.restartAtTurnEnd(name, sess, now)

	// The owner's own message is typed now too, not at the next beat: he waits for the answer.
	rs := s.State.Role(name)
	var did []string
	if restart != "" {
		did = append(did, restart)
	}

	if rs.Sent != nil || len(rs.Inbox) == 0 || (!postable(rs.Inbox[0]) && !s.ownerChat(name, rs.Inbox[0])) {
		return did
	}

	if line := s.deliverInbox(name, now); line != "" {
		did = append(did, line)
	}

	return did
}
