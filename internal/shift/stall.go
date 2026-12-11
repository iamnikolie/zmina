package shift

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/task"
)

const (
	loopNotice  = "repeated tool failure "
	stallPrefix = "stall/"
	stallWait   = 10 * time.Minute
)

// Each accepted handout owns one budget, shared by idle and looping signals.
// MessageStages is saved under the crew lock alongside the post reservation.
// Neither session restarts nor another beat can replenish the budget.
func stallKey(t task.Task) string {
	return stallPrefix + t.ID + "/" + strconv.Itoa(t.Delivery.Gen)
}

func (s *Shift) pruneStallRecovery() {
	if s.Tasks == nil {
		return
	}
	for k := range s.State.MessageStages {
		if raw, ok := strings.CutPrefix(k, stallPrefix); ok {
			id, _, _ := strings.Cut(raw, "/")
			t, err := s.Tasks.Get(id)
			if err == nil && (!t.State.Active() || t.Delivery == nil || k != stallKey(t)) {
				s.ForgetMessage(k)
			}
		}
	}
}

// Report identical failed calls only in the current busy stretch. A long
// running command and a series of different failures are not such a loop.
func (s *Shift) checkStall(b *tickBeat, st *roleBeat) {
	name, rs, now := st.name, st.rs, b.now
	ids := b.held[name]
	if b.stopped || !st.up || name == s.Crew.Dispatcher || len(ids) != 1 || s.Tasks == nil {
		return
	}
	sess := s.session(name)
	if sess == nil || sess.SessionID == "" || sess.StatusUpdatedAt <= 0 {
		return
	}
	isLoop := false
	var count int
	var started time.Time
	switch sess.Status {
	case "busy":
		turn, err := s.registryFor(name).Last(sess.SessionID)
		if err != nil || turn.Ended || turn.Loop == nil || turn.Loop.Count < 3 || turn.Loop.Last.Before(sess.StatusSince()) ||
			turn.Loop.Last.After(now) || now.Sub(turn.Loop.Last) > 5*time.Minute {
			return
		}
		isLoop, count, started = true, turn.Loop.Count, turn.Loop.Since
	case "idle":
		minutes := s.Crew.IdleTaskMinutes
		if !s.Crew.RecoverStalls || minutes <= 0 || now.Sub(sess.StatusSince()) < time.Duration(minutes)*time.Minute {
			return
		}
	default:
		return
	}

	t, err := s.Tasks.Get(ids[0])
	if err != nil || t.State != task.Open || t.Role != name || t.On != "" || t.Result != nil || isLoop && t.Updated.After(started) {
		return
	}
	if isLoop && !s.loopTold(t, sess, rs) {
		rs.StuckAt = sess.StatusUpdatedAt
		line := fmt.Sprintf("%s: %s(%d identical calls and errors) on %s", name, loopNotice, count, t.ID)
		b.notes = append(b.notes, line)
		s.log(name, "tool-loop", t.ID, line)
	}
	d := t.Delivery
	if !s.Crew.RecoverStalls || s.flushErr != nil || d == nil || d.Gen <= 0 || d.ID == "" || d.Role != name ||
		d.Session != sess.SessionID || d.AcceptedAt.IsZero() || !s.packetCurrent(t, d) {
		return
	}
	runtime, home := s.runtimeScope(st.r)
	if d.Runtime != runtime || d.Home != home {
		return
	}
	key := stallKey(t)
	stages := s.State.MessageStages[key]
	if !stages["escalated"].IsZero() {
		return
	}
	if _, err := s.ExecutionReview(t); err != nil {
		s.stallEscalate(b, t, key, "execution needs review before recovery")
		return
	}
	if !s.stallSafe(st, sess, t, now) {
		return
	}
	stage, line := "nudge", "[zmina recovery] Check "+t.ID+" now. Stop repeating the same operation. Try a different approach or record the blocker and who can unblock it."
	if at := stages[stage]; !at.IsZero() {
		if !s.stallUnchanged(name, sess, t, stages, stage, now) {
			return
		}
		if !stages["resume"].IsZero() {
			if s.stallUnchanged(name, sess, t, stages, "resume", now) {
				s.stallEscalate(b, t, key, "no task progress after checkpoint resume")
			}
			return
		}
		// Never start another conversation or send a checkpoint into a
		// live turn. Leave an unresolved busy loop to the dispatcher.
		if isLoop {
			s.stallEscalate(b, t, key, "still busy with repeated tool failures")
			return
		}
		if !s.checkpointCurrent(t) || t.Checkpoint.Gen != d.Gen {
			s.stallEscalate(b, t, key, "no current readable checkpoint")
			return
		}
		path, _, _, err := s.packetFile(name, t)
		if err != nil {
			s.stallEscalate(b, t, key, "could not prepare a current packet")
			return
		}
		stage = "resume"
		line = fmt.Sprintf("[zmina recovery] Resume %s from the current handoff packet %q. Read zmina --crew %s task checkpoint %s "+
			"and check for revision %s. Verify ownership and what already landed before continuing. Report any blocker.",
			t.ID, path, shellWord(s.Crew.Path), t.ID, t.Checkpoint.Revision)
	}
	s.MessageStage(key, stage)
	if err := s.post(name, sess, line, now); err != nil {
		// Keep the attempt spent on failure. Automatic recovery never
		// retries an action whose effect cannot be established.
		s.stallEscalate(b, t, key, "recovery post failed or unconfirmed")
		return
	}
	p := rs.Posted[len(rs.Posted)-1]
	s.MessageStage(key, stage+"/"+p.MsgID)
	if sess.Status == "idle" {
		rs.IdleAt = sess.StatusUpdatedAt
	}
	s.flush()
	if s.flushErr == nil {
		b.typed[name] = true
		b.did = append(b.did, name+": recovery "+stage+" for "+t.ID)
		s.log(name, "recovery-"+stage, t.ID, "generation "+strconv.Itoa(d.Gen))
	}
}

// Keep a loop alert distinct from the timer that may already have fired.
func (s *Shift) loopTold(t task.Task, sess *registry.Session, rs *RoleState) bool {
	if t.Delivery == nil || t.Delivery.Gen == 0 {
		return rs.StuckAt == sess.StatusUpdatedAt
	}
	key := stallKey(t)
	if !s.State.MessageStages[key]["loop"].IsZero() {
		return true
	}
	s.MessageStage(key, "loop")
	return false
}

func (s *Shift) stallSafe(st *roleBeat, sess *registry.Session, t task.Task, now time.Time) bool {
	name, rs := st.name, st.rs
	if !rs.Up || rs.Held || rs.Broken || len(rs.Inbox)+len(rs.Posted)+len(rs.Failed) > 0 || rs.Sent != nil ||
		!rs.Downing.IsZero() || !rs.Releasing.IsZero() || !rs.RestartAsked.IsZero() || rs.GoOn != nil || rs.GoOnDue != nil ||
		s.deliveryHeld(name, now) || s.releases(st.r) || st.r.TempExpired(now) {
		return false
	}
	live := s.native(name, now)
	if live == nil || live.SessionID != sess.SessionID || live.Status != sess.Status {
		return false
	}
	if open, err := s.openHeld(name); err != nil || len(open) != 1 || open[0] != t.ID {
		return false
	}
	if attached, err := s.Tmux.Attached(name); err != nil || attached {
		return false
	}
	if draft, _, ok, err := s.Tmux.Input(name); err != nil || !ok || draft != "" {
		return false
	}
	if a, ok := s.registryFor(name).(activityReader); ok {
		act, err := a.Activity(sess.SessionID)
		if err != nil || act.Prompt.IsZero() || len(act.Background) != 0 || now.Sub(act.Owner) < restartOwnerQuiet {
			return false
		}
	} else {
		return false
	}
	return now.Sub(s.lastOwnerChat(name)) >= restartOwnerQuiet
}

// Positive evidence for this exact receiver and wire attempt is required to
// advance the ladder. A later update can only stop recovery, never trigger it.
func (s *Shift) stallUnchanged(name string, sess *registry.Session, t task.Task, stages map[string]time.Time, stage string, now time.Time) bool {
	at := stages[stage]
	if at.IsZero() || now.Sub(at) < stallWait || t.Updated.After(at) || t.Delivery.AcceptedAt.After(at) ||
		t.Checkpoint != nil && t.Checkpoint.At.After(at) {
		return false
	}
	ch, ns := s.peerFor(name)
	for k := range stages {
		if id, ok := strings.CutPrefix(k, stage+"/"); ok && id != "" && ch != nil {
			seen, err := ch.Delivered(ns, sess.SessionID, id)
			return err == nil && seen
		}
	}
	return false
}

func (s *Shift) stallEscalate(b *tickBeat, t task.Task, key, reason string) {
	s.MessageStage(key, "escalated")
	note := fmt.Sprintf("%s: recovery stopped on %s, %s. Inspect before another action.", t.Role, t.ID, reason)
	s.log(t.Role, "recovery-held", t.ID, reason)
	b.notes = append(b.notes, note)
}
