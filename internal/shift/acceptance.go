package shift

import (
	"errors"
	"fmt"
	"github.com/iamnikolie/zmina/internal/task"
	"slices"
	"time"
)

func (s *Shift) submittedTask(name, line string) {
	if s.Tasks == nil {
		return
	}
	sess := s.session(name)
	if sess == nil || sess.SessionID == "" {
		return
	}
	for _, t := range s.Tasks.Active() {
		if t.Delivery == nil || t.Role != name || t.Delivery.Line != line {
			continue
		}
		s.recordSubmission(t, sess.SessionID, s.Now())
	}
}

func (s *Shift) recordSubmission(t task.Task, session string, now time.Time) {
	t.Delivery.SentAt = now.UTC()
	t.Delivery.AlertedAt = time.Time{}
	t.Delivery.Session = session
	// A fresh submission supersedes a legacy marker that lacked submission identity.
	delete(s.State.AcceptanceNotified, t.ID+"/"+t.Delivery.ID)
	if err := s.Tasks.Put(t); err != nil && s.Warn != nil {
		s.Warn(err)
	}
}

// ErrSubmissionPending marks AcceptTask's refusal whose only cause is that the submission of the packet is not recorded yet:
// everything else matches (the active task, the handoff, its role, runtime and home, the live session), but the beat has not
// seen the line typed (submittedTask sets the delivery's SentAt and session). The caller may wait and ask again; a session
// that is not this one is never this error.
var ErrSubmissionPending = errors.New("submission not recorded yet")

type submissionPending struct{ error }

func (p submissionPending) Unwrap() []error { return []error{p.error, ErrSubmissionPending} }

// AcceptTask binds explicit acceptance to the exact task packet, assigned role and live runtime session.
func (s *Shift) AcceptTask(id, handoff string) error {
	t, err := s.Tasks.Get(id)
	if err != nil {
		return err
	}
	d := t.Delivery
	// A packet of a task dropped since it was handed is not to be begun on, nor handed again by its seat.
	if t.State == task.Dropped {
		return fmt.Errorf("%s is dropped: do not begin on it, and stop work on it if you did (zmina task show %s says why)", t.ID, t.ID)
	}
	if !t.State.Active() || d == nil || d.ID != handoff {
		return fmt.Errorf("%s: handoff missing or superseded; refresh with zmina task handoff %s --queue", t.ID, t.ID)
	}
	if s.By != t.Role || d.Role != t.Role {
		return fmt.Errorf("%s: only assigned role %s can accept this handoff", t.ID, t.Role)
	}
	sess := s.session(t.Role)
	r, err := s.Role(t.Role)
	if err != nil {
		return err
	}
	runtime, home := s.runtimeScope(r)
	if sess == nil || sess.SessionID == "" || d.Session == "" || sess.SessionID != d.Session || d.Runtime != runtime || d.Home != home || d.SentAt.IsZero() {
		err := fmt.Errorf("%s: handoff is not confirmed for this live session; refresh with zmina task handoff %s --queue", t.ID, t.ID)
		// The one refusal that is only early: the packet is this live session's, the beat has not yet seen its line typed and
		// recorded it (submittedTask). A recorded session that is not this one, or another runtime or home, is the binding
		// itself refusing, and stays refused at once.
		if sess != nil && sess.SessionID != "" && d.Runtime == runtime && d.Home == home && (d.Session == "" || d.Session == sess.SessionID) {
			return submissionPending{err}
		}

		return err
	}
	if !s.packetCurrent(t, d) {
		return fmt.Errorf("%s: task changed; refresh with zmina task handoff %s --queue", t.ID, t.ID)
	}
	if !d.AcceptedAt.IsZero() {
		return nil
	}
	d.AcceptedAt = s.Now().UTC()
	if err := s.Tasks.Put(t); err != nil {
		return err
	}
	s.log(t.Role, "accepted", t.ID, handoff)
	s.rotationEvidence(t.Role, EvidenceAccepted, t.ID, sess.SessionID)
	return nil
}

// acceptanceDue requires a current submission, never merely a queued assignment. Busy or unavailable seats
// cannot act on an acceptance reminder; recheck the same conditions before delivering a queued notice.
func (s *Shift) acceptanceDue(t task.Task) bool {
	d := t.Delivery
	if t.State != task.Open || d == nil || d.Role != t.Role || !d.AcceptedAt.IsZero() || d.SentAt.IsZero() ||
		s.Now().Sub(d.SentAt) < 5*time.Minute || !s.packetCurrent(t, d) || !s.State.Stopped.IsZero() {
		return false
	}
	r, err := s.Role(t.Role)
	if err != nil {
		return false
	}
	rs := s.State.Role(t.Role)
	if rs.Held || !rs.Downing.IsZero() || !rs.Releasing.IsZero() || !s.Asleep(t.Role).IsZero() ||
		rs.Started.After(d.SentAt) || slices.Contains(rs.Inbox, d.Line) {
		return false
	}
	for _, f := range rs.Failed {
		if f.Line == d.Line {
			return false
		}
	}
	sess := s.session(t.Role)
	if sess == nil || sess.Status != "idle" || d.Session == "" || sess.SessionID != d.Session {
		return false
	}
	runtime, home := s.runtimeScope(r)
	if d.Runtime != runtime || d.Home != home {
		return false
	}
	// A task a rotation handed out, which the rotation tells as lost if it is not accepted, is told once, by it.
	return !s.rotationOwns(t)
}

// The durable marker includes the actual submission, so resubmitting identical packet content starts a new
// alert without relying on a separate task-file timestamp write and state commit being atomic.
func acceptanceAlertKey(t task.Task) string {
	d := t.Delivery
	return fmt.Sprintf("%s/%s/%q/%s", t.ID, d.ID, d.Session, d.SentAt.UTC().Format(time.RFC3339Nano))
}

func (s *Shift) acceptanceAlertCommitted(t task.Task) bool {
	d := t.Delivery
	for _, key := range []string{acceptanceAlertKey(t), t.ID + "/" + d.ID} {
		if queuedAt, ok := s.State.AcceptanceNotified[key]; ok && queuedAt.Equal(d.QueuedAt) {
			return true
		}
	}
	return false
}

// refreshStalePackets hands a task again when the packet its live session was given went stale before it accepted it: the
// task changed since in more than its checkpoint (packetCurrent), so that its accept would be refused. Nobody is waited for
// to ask for a new one (zmina task handoff --queue): the new packet is queued for the same session, and its accept counts as
// the old one's would have, also for a rotation that waits on it. A packet still in the queue, a role that is held, going
// down, asleep or started since, and a session that is not the one the packet went to are left as they are.
func (s *Shift) refreshStalePackets() {
	if s.Tasks == nil || !s.State.Stopped.IsZero() {
		return
	}

	for _, t := range s.Tasks.Active() {
		d := t.Delivery
		if t.State != task.Open || d == nil || d.Role != t.Role || !d.AcceptedAt.IsZero() || d.SentAt.IsZero() || d.Session == "" {
			continue
		}

		if _, err := s.Role(t.Role); err != nil {
			continue
		}

		rs := s.State.Role(t.Role)
		if !rs.Up || rs.Held || !rs.Downing.IsZero() || !rs.Releasing.IsZero() || !s.Asleep(t.Role).IsZero() ||
			rs.Started.After(d.SentAt) || slices.Contains(rs.Inbox, d.Line) ||
			slices.ContainsFunc(rs.Failed, func(f Failed) bool { return f.Line == d.Line }) {
			continue
		}

		if sess := s.session(t.Role); sess == nil || sess.SessionID != d.Session || s.packetCurrent(t, d) {
			continue
		}

		// No room in its queue: the next beat tries again, the delivery left as it is until the line can go in.
		if len(rs.Inbox) >= inboxMax {
			continue
		}

		was := d.ID
		before := *d

		if _, err := s.HandTask(t.Role, t); err != nil {
			// The new delivery was written before its line was refused: the old one is put back, so that the next beat finds
			// the packet stale again and hands it once more, rather than a delivery no line went out for.
			s.restoreDelivery(t.ID, before)

			if s.Warn != nil {
				s.Warn(fmt.Errorf("%s: refresh its stale packet: %w", t.ID, err))
			}

			continue
		}

		s.log(t.Role, "packet-refreshed", t.ID, "the task changed before packet "+was[:min(12, len(was))]+" was accepted")
	}
}

// restoreDelivery puts a task's delivery back as it was, when a hand-out that replaced it did not get its line queued.
func (s *Shift) restoreDelivery(id string, before task.Delivery) {
	t, err := s.Tasks.Get(id)
	if err != nil || t.Delivery == nil || t.Delivery.ID == before.ID {
		return
	}

	t.Delivery = &before

	if err := s.Tasks.Put(t); err != nil && s.Warn != nil {
		s.Warn(err)
	}
}

func (s *Shift) acceptanceAlerts() {
	if s.Tasks == nil {
		return
	}
	for _, t := range s.Tasks.Active() {
		if !s.acceptanceDue(t) {
			continue
		}
		d := t.Delivery
		key := acceptanceAlertKey(t)
		if s.acceptanceAlertCommitted(t) {
			continue
		}
		text := fmt.Sprintf("%s: %s has no acceptance after 5 min: submitted to live idle seat, worker has not accepted the task; inspect task show and lines ls", t.Role, t.ID)
		s.addNotes([]string{text})
		meta := s.State.NoticeMeta[text]
		meta.Kind, meta.Role, meta.Task, meta.Handoff = "acceptance", t.Role, t.ID, d.ID
		meta.QueuedAt = d.QueuedAt
		meta.Session, meta.Since = d.Session, d.SentAt.UnixMilli()
		s.State.NoticeMeta[text] = meta
		if s.State.AcceptanceNotified == nil {
			s.State.AcceptanceNotified = map[string]time.Time{}
		}
		s.State.AcceptanceNotified[key] = d.QueuedAt
		// Informational only: this separate task write is not proof of a committed notice.
		d.AlertedAt = s.Now().UTC()
		if err := s.Tasks.Put(t); err != nil && s.Warn != nil {
			s.Warn(err)
		}
	}
}

// A withdrawn pending notice was not delivered. It must not spend the one alert for a later eligible seat.
func (s *Shift) withdrawAcceptanceNotice(n NoticeMeta) {
	if n.Kind != "acceptance" || s.Tasks == nil {
		return
	}
	t, err := s.Tasks.Get(n.Task)
	if err != nil || t.State != task.Open || t.Delivery == nil || t.Delivery.ID != n.Handoff || !t.Delivery.AcceptedAt.IsZero() {
		return
	}
	d := t.Delivery
	if !n.QueuedAt.IsZero() && !n.QueuedAt.Equal(d.QueuedAt) {
		return
	}
	if d.Session != n.Session || d.SentAt.UnixMilli() != n.Since {
		if n.Session != "" || n.Since != 0 {
			return // Another submitted attempt owns the current alert flag.
		}
		// Legacy pending notices had no session/time binding. Retire their old flag unless a newly bound
		// notice already owns it, so upgrading neither repeats nor permanently swallows the valid alert.
		for _, current := range s.State.NoticeMeta {
			if current.Kind == "acceptance" && current.Task == n.Task && current.Handoff == d.ID &&
				current.Session == d.Session && current.Since == d.SentAt.UnixMilli() &&
				(current.QueuedAt.IsZero() || current.QueuedAt.Equal(d.QueuedAt)) {
				return
			}
		}
	}
	// This withdrawal and marker removal commit with removal of the pending queue entry.
	for _, key := range []string{acceptanceAlertKey(t), t.ID + "/" + d.ID} {
		if queuedAt, ok := s.State.AcceptanceNotified[key]; ok && queuedAt.Equal(d.QueuedAt) {
			delete(s.State.AcceptanceNotified, key)
		}
	}
	d.AlertedAt = time.Time{}
	if err := s.Tasks.Put(t); err != nil && s.Warn != nil {
		s.Warn(err)
	}
}
