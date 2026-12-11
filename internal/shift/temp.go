package shift

import (
	"fmt"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/alarm"
	"github.com/iamnikolie/zmina/internal/crew"
)

// tempGrace is how long a temporary role past its expires is given to park its tasks and go down by itself: past it, it is put
// down whatever it is doing, an attached terminal or a dialog on its screen included. It is counted from rs.Releasing.
const tempGrace = 15 * time.Minute

// errExpiredTemp refuses a start of a temporary role past its expires: every start of every kind passes it (start). More time
// is a seat set of its expires.
func (s *Shift) errExpiredTemp(name string, r *crew.Role) error {
	if s.Now == nil || !r.TempExpired(s.Now()) {
		return nil
	}

	return fmt.Errorf("%s: its temporary seat expired %s; zmina seat set %s expires=3d gives it more time", name, r.Expires, name)
}

// expireTemp releases a temporary role past its expires, as release does an idle one, except that nothing calls it off but a
// later expires: a role with tasks is asked to park them (the release's checkpoint request), and once releaseWait has passed and
// it sits idle at an empty input line with no terminal attached, what it did not park is parked and it goes down. Past
// tempGrace it goes down whatever it is doing. One that holds no task goes down at its first idle moment, or at the grace.
func (s *Shift) expireTemp(name string, r *crew.Role, now time.Time) (did, note string) {
	rs := s.State.Role(name)

	if !rs.Up || !rs.Downing.IsZero() || !r.TempExpired(now) {
		return "", ""
	}

	// The crew was read before the lock: a seat set that moved its expires, or a promote, may have come between.
	if _, ok := s.tempStillExpired(name, now); !ok {
		return "", ""
	}

	mine := s.heldTasks(name)
	ids := make([]string, 0, len(mine))

	for _, t := range mine {
		ids = append(ids, t.ID)
	}

	why := "its temporary seat expired " + r.Expires

	if rs.Releasing.IsZero() {
		rs.Releasing, rs.ReleaseTasks, rs.ReleaseIdle = now, ids, 0

		if len(mine) > 0 {
			request, err := s.releaseCheckpointRequest(name, mine)
			if err != nil {
				request = expiredLine(r.Expires, ids)
			}

			s.enqueue(name, request, Facts{From: "zmina"})
			s.log(name, "releasing", strings.Join(ids, ","), why)

			return fmt.Sprintf("%s: %s, released; asked to park %s", name, why, strings.Join(ids, ", ")), ""
		}

		s.log(name, "releasing", "", why)
	}

	since := now.Sub(rs.Releasing)
	if since < tempGrace && (len(mine) > 0 && since < releaseWait || !s.quietNow(name, now)) {
		return "", ""
	}

	for _, t := range mine {
		if _, err := s.Park(t, s.parkText(t, rs)); err != nil {
			return name + ": release: " + err.Error(), ""
		}
	}

	rs.ReleaseTasks = ids

	return s.putDownFor(name, why)
}

// quietNow reports a role that may be put down without cutting anything short: idle, its input line on screen and empty, no
// terminal attached.
func (s *Shift) quietNow(name string, now time.Time) bool {
	if !s.ready(name, now) {
		return false
	}

	draft, _, ok, err := s.Tmux.Input(name)
	if err != nil || !ok || draft != "" {
		return false
	}

	attached, err := s.Tmux.Attached(name)

	return err == nil && !attached
}

// expiredLine is what a temporary role past its expires is told when its checkpoint request cannot be made.
func expiredLine(expires string, ids []string) string {
	id := "<id>"
	if len(ids) == 1 {
		id = ids[0]
	}

	return fmt.Sprintf("[zmina] your temporary seat expired %s: you are released and go down in a few minutes. For each task you "+
		"hold (%s) write what remains in one or two lines: zmina task park %s --note \"<what remains>\". Then stop.",
		expires, strings.Join(ids, ", "), id)
}

// tickTemps ends the temporary roles past their expires that this beat saw down: what they still hold is parked, and each is
// removed from the store (crew.RemoveTempIf, which reads it again under the lock and keeps a role whose expires moved), with its
// tombstone, its alarms taken off, an event and a note for the dispatcher; and the entries the load left out, once their deadline
// has passed. It also drops the store's entries the crew file has too, which a promote cut short leaves.
func (s *Shift) tickTemps(b *tickBeat) {
	if s.Crew.Path == "" {
		return
	}

	if dropped, err := crew.PruneTemp(s.Crew.Path, s.fileHas); err != nil {
		b.did = append(b.did, "temporary roles: "+err.Error())
	} else if len(dropped) > 0 {
		s.log("", "temp-pruned", "", strings.Join(dropped, ", ")+": in the crew file now")
	}

	add := func(line, note string) {
		if line != "" {
			b.did = append(b.did, line)
		}

		if note != "" {
			b.notes = append(b.notes, note)
		}
	}

	for _, name := range b.tempDown {
		add(s.removeExpired(name, b.now))
	}

	for _, l := range s.Crew.TempLeftOut() {
		add(s.removeLeftOut(l, b.now))
	}
}

// fileHas reports a role of the crew file: one the crew has that is not temporary.
func (s *Shift) fileHas(name string) bool {
	r := s.Crew.Roles[name]

	return r != nil && !r.Temp()
}

// tempStillExpired reads the store and the crew file again, under the lock the beat holds, and says whether the temporary role is
// still past its expires there and not promoted, with the expires the store has now.
func (s *Shift) tempStillExpired(name string, now time.Time) (string, bool) {
	exp, inFile, err := crew.TempNow(s.Crew.Path, name)
	if err != nil || inFile || exp == "" {
		return "", false
	}

	at, err := crew.ParseTime(exp)
	if err != nil || now.Before(at) {
		return "", false
	}

	return exp, true
}

// removeExpired removes one temporary role past its expires that is down; see tickTemps. did is a line for the log when it could
// not, note the dispatcher's note when it did. Nothing is parked or removed before the store, read again under the lock, says
// the role is still expired.
func (s *Shift) removeExpired(name string, now time.Time) (did, note string) {
	r := s.Crew.Roles[name]
	if !r.TempExpired(now) || s.registryFor(name).LiveByName(r.Session) != nil {
		return "", ""
	}

	exp, ok := s.tempStillExpired(name, now)
	if !ok {
		return "", ""
	}

	return s.endTemp(name, r.Session, exp, "expired "+exp, now)
}

// removeLeftOut removes an entry of the store the load left out (crew.TempLeft) once its deadline has passed and nothing of it runs:
// it ran as no role, so it would otherwise stay in the store, and its spend would drop out of usage, for ever.
func (s *Shift) removeLeftOut(l crew.TempLeft, now time.Time) (did, note string) {
	if now.Before(l.Deadline) || s.Reg == nil || s.Reg.LiveByName(l.Session) != nil || s.State.Role(l.Role).Up {
		return "", ""
	}

	return s.endTemp(l.Role, l.Session, l.Expires, "left out of the crew, past "+l.Deadline.Format("2006-01-02 15:04"), now)
}

// endTemp parks what the temporary role still holds and removes it from the store when its expires there is still exp, with its
// tombstone, its alarms taken off, a temp-removed event and a note for the dispatcher. The caller holds the state lock.
func (s *Shift) endTemp(name, session, exp, why string, now time.Time) (did, note string) {
	rs := s.State.Role(name)

	for _, t := range s.heldTasks(name) {
		if _, err := s.Park(t, s.parkText(t, rs)+"; its temporary seat ended ("+why+")"); err != nil {
			return name + ": temporary seat ended, not removed: " + err.Error(), ""
		}
	}

	removed, err := crew.RemoveTempIf(s.Crew.Path, name, exp, crew.Gone{Role: name, Session: session, Expires: exp, Removed: now})

	switch {
	case err != nil:
		return name + ": temporary seat ended, not removed: " + err.Error(), ""
	case !removed:
		return "", ""
	}

	off := s.alarmsOff(name, now)
	detail := why
	if len(off) > 0 {
		detail += "; alarms taken off: " + strings.Join(off, ", ")
	}

	s.log(name, "temp-removed", "", detail)

	line := fmt.Sprintf("%s: temporary seat %s; released and removed", name, why)
	if len(off) > 0 {
		line += ", its alarms " + strings.Join(off, ", ") + " taken off"
	}

	return "", line
}

// alarmsOff takes off the alarms still set for the role, and names them.
func (s *Shift) alarmsOff(name string, now time.Time) []string {
	if s.Alarms == nil {
		return nil
	}

	var off []string

	for _, a := range s.Alarms.Pending() {
		if a.Role != name || a.To != "" || a.Owed != "" {
			continue
		}

		a.State, a.Updated = alarm.Off, now
		if s.Alarms.Put(a) == nil {
			off = append(off, a.ID)
		}
	}

	return off
}
