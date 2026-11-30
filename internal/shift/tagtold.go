package shift

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/registry"
)

// A Claude role learns the tag of its start from its session-start hook alone (zmina pending --brief): its boot line,
// in a command line any local user can read, names none. A line posted to it before the hook told it cannot be told
// from a peer's, so none goes until the hook says it told this start's tag to the session the line would go to: the
// tag record (crew.Layout.HookTag). A hook that is missing, failed, or has not run yet leaves the lines queued; once
// the session has been up its boot (booted) without it, the dispatcher is told (hooksNote).

// untoldWhy is why a line is not given to a role whose session was not told its tag.
const untoldWhy = "its session was not told its start's tag yet (zmina's session-start hook)"

// tagRecord is what the session-start hook records once it has printed the tag rule: the session it was told in, a
// digest of the tag (which start's tag, never the tag) and when.
type tagRecord struct {
	SessionID string    `json:"session_id"`
	Tag       string    `json:"tag"`
	At        time.Time `json:"at"`
}

// tagDigest is the digest a tag record names a tag by.
func tagDigest(tag string) string {
	sum := sha256.Sum256([]byte("zmina-tag:" + tag))

	return hex.EncodeToString(sum[:])
}

// RecordTagTold records that a role's session-start hook told its session, sessionID, the tag of its start: run by
// the hook (zmina pending --brief) only after it printed the rule with the tag. Nothing is recorded for a role whose
// lines are not on its own channel, or that has no tag.
func (s *Shift) RecordTagTold(role, sessionID string) error {
	rs := s.State.Roles[role]
	if rs == nil || !rs.Inbound || rs.Tag == "" || sessionID == "" || !hookRole(role) {
		return nil
	}

	l := s.Crew.Layout()

	return writeRecord(l, l.HookTag(role), tagRecord{SessionID: sessionID, Tag: tagDigest(rs.Tag), At: s.Now()})
}

// tagKnown reports whether the session a Claude role's lines would go to was told the tag of the role's start: its
// session-start hook recorded so for that session and that tag, or — a start by an earlier zmina, whose boot line in
// the command named the tag — the process's command line names it, which is then recorded as if the hook had. A Codex
// role's boot names its tag (codexBoot), and is always known.
func (s *Shift) tagKnown(name string, r *crew.Role, sess *registry.Session) bool {
	rs := s.State.Role(name)
	if r.IsCodex() {
		return true
	}

	if rs.Tag == "" || sess == nil || sess.SessionID == "" || !hookRole(name) {
		return false
	}

	l := s.Crew.Layout()

	var rec tagRecord
	if readRecord(l.HookTag(name), &rec) && rec.SessionID == sess.SessionID && rec.Tag == tagDigest(rs.Tag) {
		return true
	}

	if s.ProcArgs == nil || sess.PID <= 0 {
		return false
	}

	// The process is asked once a session per run: a role whose hook failed is looked at every pass.
	key := sess.SessionID + "\x00" + rs.Tag
	if s.tagAsked[name] == key {
		return false
	}

	if s.tagAsked == nil {
		s.tagAsked = map[string]string{}
	}

	s.tagAsked[name] = key

	args, err := s.ProcArgs(sess.PID)
	if err != nil || !strings.Contains(args, tagMark(rs.Tag)) {
		return false
	}

	_ = writeRecord(l, l.HookTag(name), tagRecord{SessionID: sess.SessionID, Tag: tagDigest(rs.Tag), At: s.Now()})

	return true
}

// tagHeld reports whether a role's lines wait for its session to be told its tag: a role on its own channel, up in a
// session, which was not told it (tagKnown). Such a role takes no line of zmina's, posted or typed: typed it would pass
// for the owner's own. A slash command and the owner's own line are typed as before.
func (s *Shift) tagHeld(name string) bool {
	rs := s.State.Role(name)
	if !rs.Inbound || rs.Tag == "" { // started before tags: typed, as it always was
		return false
	}

	r, err := s.Role(name)
	if err != nil || r.IsCodex() {
		return false
	}

	if p, _ := s.channel(r); p == nil {
		return false
	}

	sess := s.session(name)

	return sess != nil && !s.tagKnown(name, r, sess)
}
