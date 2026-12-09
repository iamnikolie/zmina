package shift

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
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
// digest of the tag (which start's tag, never the tag), when, and what the hook ran for (Claude Code's source:
// startup, resume, clear, compact; argv for a start whose command named the tag). A compaction keeps the session and
// the tag but replaces the context that was told: what was recorded before it is no evidence for the context after
// it, save the record of that compaction's own hook (tagFresh), and once seen so a copy of it is kept apart
// (crew.Layout.HookTagStale) until a hook tells the new context.
type tagRecord struct {
	SessionID string    `json:"session_id"`
	Tag       string    `json:"tag"`
	At        time.Time `json:"at"`
	Source    string    `json:"source,omitempty"`
	// Prior is, for a compact hook, the newest compaction boundary the session's transcript showed when it ran: Claude
	// Code runs the hook before it writes its own compaction's boundary, so this is the one before, and the record
	// answers the compaction after it. Zero when none was read.
	Prior time.Time `json:"prior,omitzero"`
	// Clean is, for an argv record, how much of the session's transcript was read from its start and showed no
	// compaction when it was made: the place a later read for a compaction goes on from (argvCompacted). Zero for an
	// earlier zmina's, which read only the end: its transcript is read from the start.
	Clean int64 `json:"clean,omitempty"`
}

// same reports whether two tag records are one record.
func (r tagRecord) same(o tagRecord) bool {
	return r.SessionID == o.SessionID && r.Tag == o.Tag && r.At.Equal(o.At) && r.Source == o.Source && r.Prior.Equal(o.Prior) &&
		r.Clean == o.Clean
}

// sourceArgv is the source of a record made from a start's command line, which named its tag (tagKnown).
const sourceArgv = "argv"

// sourceCompact is the source of a session-start hook Claude Code runs for a compaction.
const sourceCompact = "compact"

// tagDigest is the digest a tag record names a tag by.
func tagDigest(tag string) string {
	sum := sha256.Sum256([]byte("zmina-tag:" + tag))

	return hex.EncodeToString(sum[:])
}

// RecordTagTold records that a role's session-start hook, run for source, told its session, sessionID, the tag of its
// start: run by the hook (zmina pending --brief) only after it printed the rule with the tag. Nothing is recorded for a
// role whose lines are not on its own channel, or that has no tag.
func (s *Shift) RecordTagTold(role, sessionID, source string) error {
	rs := s.State.Roles[role]
	if rs == nil || !rs.Inbound || rs.Tag == "" || sessionID == "" || !hookRole(role) {
		return nil
	}

	l := s.Crew.Layout()

	rec := tagRecord{SessionID: sessionID, Tag: tagDigest(rs.Tag), At: s.Now(), Source: source}
	if source == sourceCompact {
		turn, _ := s.registryFor(role).Last(sessionID)
		rec.Prior = turn.Compacted
	}

	return writeRecord(l, l.HookTag(role), rec)
}

// tagKnown reports whether the session a Claude role's lines would go to was told the tag of the role's start in the
// context it has now: its session-start hook recorded so for that session and that tag after the session's latest
// compaction (tagFresh), or — a start by an earlier zmina, whose boot line in the command named the tag — the
// process's command line names it and the session was never compacted (its transcript read whole when the end Last
// reads is cut), which is then recorded as if the hook had. Such a record holds only while no compaction comes after
// it: one whose boundary is already past the end Last reads is looked for in what was written since (argvCompacted).
// A Codex role's boot names its tag (codexBoot), and is always known.
func (s *Shift) tagKnown(name string, r *crew.Role, sess *registry.Session) bool {
	rs := s.State.Role(name)
	if r.IsBridge() {
		return true
	}

	if rs.Tag == "" || sess == nil || sess.SessionID == "" || !hookRole(name) {
		return false
	}

	l := s.Crew.Layout()
	turn, _ := s.registryFor(name).Last(sess.SessionID)

	var rec tagRecord
	if readRecord(l.HookTag(name), &rec) && rec.SessionID == sess.SessionID && rec.Tag == tagDigest(rs.Tag) {
		var stale tagRecord
		if readRecord(l.HookTagStale(name), &stale) && stale.same(rec) {
			return false
		}

		fresh := tagFresh(rec, turn)
		if fresh && rec.Source == sourceArgv && turn.Cut && turn.Compacted.IsZero() {
			// No compaction in the end Last reads says nothing of the rest: one whose hook failed may have fallen out of
			// that end since the record was made, or, for an earlier zmina's record made from the end alone, came before
			// it. What was written past the part read clean says.
			compacted, known := s.argvCompacted(name, rec)
			if !known {
				return false // held this pass, asked again the next
			}

			fresh = !compacted
		}

		if fresh {
			return true
		}

		// Told before a compaction its hook did not follow: kept stale for good, so a compaction that later falls out of
		// the part of the transcript read does not make it evidence again, nor is the command line asked. The copy goes
		// to a file of its own: a hook that records meanwhile is not written over, and its record is read on its own.
		_ = writeRecord(l, l.HookTagStale(name), rec)
		s.log(name, "tag-untold", "", "compacted after its session was told its start's tag, and no session-start "+
			"hook told the new context")

		return false
	}

	if s.ProcArgs == nil || sess.PID <= 0 || !turn.Compacted.IsZero() {
		// Compacted, the boot line that named the tag may be gone from the context.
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

	// A compaction older than the part read: the boot line may be gone all the same. A transcript that cannot be read
	// whole is no evidence when the part read was cut; one that was not, Last read whole.
	compacted, clean, err := s.compactedFrom(name, sess.SessionID, 0)
	if compacted || (err != nil && turn.Cut) {
		return false
	}

	rec = tagRecord{SessionID: sess.SessionID, Tag: tagDigest(rs.Tag), At: s.Now(), Source: sourceArgv, Clean: clean}
	_ = writeRecord(l, l.HookTag(name), rec)

	return true
}

// errNoWholeRead is the error of a registry that cannot read a transcript past the end Last reads.
var errNoWholeRead = errors.New("the registry reads no transcript whole")

// compactedFrom reports whether a session's transcript shows a compaction at or after byte from, and where the read
// ended (registry.Registry.CompactedFrom).
func (s *Shift) compactedFrom(name, sessionID string, from int64) (compacted bool, end int64, err error) {
	whole, ok := s.registryFor(name).(interface {
		CompactedFrom(sessionID string, from int64) (bool, int64, error)
	})
	if !ok {
		return false, 0, errNoWholeRead
	}

	return whole.CompactedFrom(sessionID, from)
}

// argvRead is how far a role's transcript was read clean for an argv record this run (argvCompacted).
type argvRead struct {
	key string
	end int64
}

// argvCompacted reports whether the transcript of an argv record's session shows a compaction past the part read clean
// (the record's Clean, or further this run), and whether that is known: a registry that cannot read it counts as
// compacted, a read that fails is not known. Each read goes on from where the last ended, so the lines written since
// are what is read each pass; one found compacted is kept stale by tagKnown and not read again.
func (s *Shift) argvCompacted(name string, rec tagRecord) (compacted, known bool) {
	key := rec.SessionID + "\x00" + rec.At.String()

	from := rec.Clean
	if read, ok := s.argvClean[name]; ok && read.key == key {
		from = max(from, read.end)
	}

	compacted, end, err := s.compactedFrom(name, rec.SessionID, from)
	if errors.Is(err, errNoWholeRead) {
		return true, true
	}

	if err != nil {
		return false, false
	}

	if !compacted {
		if s.argvClean == nil {
			s.argvClean = map[string]argvRead{}
		}

		s.argvClean[name] = argvRead{key: key, end: end}
	}

	return compacted, true
}

// tagFresh reports whether a tag record speaks for the context a session has now: no compaction is read in it, or the
// record was made after the latest one, or it is that compaction's own hook's — a compact hook's record that answers
// it, not an earlier one. Claude Code runs the hook before it writes the boundary, so its record is older than the
// boundary; what tells it from an earlier compaction's record is the compaction it answers, not how near it is:
//   - the boundary before the latest, when it is read, is the one the hook saw (Prior): else another compaction came
//     between them, and the record answers that one;
//   - when the boundary says how long the compaction took, the record was made within that time: compactions do not
//     overlap, so an earlier compaction's hook ran before this one began;
//   - when it does not say, the boundary before it must have been read and be the hook's, or the transcript must have
//     been read whole with no compaction before the latest and the hook have seen none: else nothing tells which
//     compaction the record answers, and it is no evidence.
//
// A record of the start, of a resume, of a clear or from the command line made before the latest compaction is none.
func tagFresh(rec tagRecord, turn registry.Turn) bool {
	if turn.Compacted.IsZero() || !rec.At.Before(turn.Compacted) {
		return true
	}

	if rec.Source != sourceCompact {
		return false
	}

	if !turn.PrevCompacted.IsZero() && !turn.PrevCompacted.Equal(rec.Prior) {
		return false
	}

	if turn.CompactTook > 0 {
		return !rec.At.Before(turn.Compacted.Add(-turn.CompactTook))
	}

	return !turn.PrevCompacted.IsZero() || (!turn.Cut && rec.Prior.IsZero())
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
	if err != nil || r.IsBridge() {
		return false
	}

	if p, _ := s.channel(r); p == nil {
		return false
	}

	sess := s.session(name)

	return sess != nil && !s.tagKnown(name, r, sess)
}

// TagHold is a Claude role whose lines are held because its session was not told its start's tag (tagHeld), past its
// boot: Waiting lines are queued for it.
type TagHold struct {
	Role    string
	Waiting int
}

// TagHolds are the roles whose lines are held for their tag at now, by the test the delivery uses: a role started by a
// zmina that kept no tag record and compacted since, or whose session-start hook did not run or failed. Only a restart
// on its conversation (zmina restart <role> --continue) tells it again. A role still in its boot is not one: its hook
// may yet tell it.
func (s *Shift) TagHolds(now time.Time) []TagHold {
	names := make([]string, 0, len(s.State.Roles))
	for name := range s.State.Roles {
		names = append(names, name)
	}

	slices.Sort(names)

	var out []TagHold

	for _, name := range names {
		if s.State.Roles[name].Up && s.tagHeld(name) && s.booted(name, now) {
			out = append(out, TagHold{Role: name, Waiting: len(s.State.Roles[name].Inbox)})
		}
	}

	return out
}
