package shift

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// A role whose session ends before its boot turn is over, and the host short of memory: two reasons for the beat not to start a
// role again at once. Both are kept as keys of RecordNotified (no field of their own), as reconcile's restarts are.

const (
	// bootLostPrefix keys a role's start whose session ended before its boot turn was over, by when that was seen.
	bootLostPrefix = "boot-lost/"
	// bootLostFirst is how long the beat waits after the first such end before it starts the role again; bootLostAgain after
	// each one more in a row.
	bootLostFirst = 5 * time.Minute
	bootLostAgain = 15 * time.Minute
	// memoryLowKey marks that the dispatcher was told the host is short of memory and the beat starts nothing: said once,
	// until a beat finds memory enough again.
	memoryLowKey = "memory-low"
)

// bootEnded records the end of a role's session against its boot: an end soon after its start (quickEnd, the window of dying on
// boot) before a turn of this start was over is one more lost boot in a row (and true); any other end clears the row. A role
// zmina never started has no boot to judge, and one that sat up longer at its prompt without a turn (a seat with nothing to do)
// did start.
func (s *Shift) bootEnded(name string, now time.Time) bool {
	rs := s.State.Role(name)

	if rs.Started.IsZero() || now.Sub(rs.Started) >= quickEnd || s.bootTurnSeen(name) {
		s.clearBootLost(name)

		return false
	}

	if s.State.RecordNotified == nil {
		s.State.RecordNotified = map[string]bool{}
	}

	s.State.RecordNotified[bootLostPrefix+name+"/"+strconv.FormatInt(now.Unix(), 10)] = true

	return true
}

// bootTurnSeen reports whether the role's current start finished a turn: its boot as the beat kept it (Booted), else the last
// turn of the conversation it was last seen on, ended at its start or after.
func (s *Shift) bootTurnSeen(name string) bool {
	rs := s.State.Role(name)

	if !rs.Booted.IsZero() && !rs.Booted.Before(rs.Started) {
		return true
	}

	if rs.LastSession == "" {
		return false
	}

	turn, err := s.registryFor(name).Last(rs.LastSession)

	return err == nil && turn.Ended && !turn.At.IsZero() && !turn.At.Before(rs.Started)
}

// bootLost is how many lost boots in a row the role has, and when the last was seen.
func (s *Shift) bootLost(name string) (n int, last time.Time) {
	for key := range s.State.RecordNotified {
		rest, ok := strings.CutPrefix(key, bootLostPrefix+name+"/")
		if !ok {
			continue
		}

		if at, err := strconv.ParseInt(rest, 10, 64); err == nil {
			n++

			if t := time.Unix(at, 0); t.After(last) {
				last = t
			}
		}
	}

	return n, last
}

func (s *Shift) clearBootLost(name string) {
	for key := range s.State.RecordNotified {
		if strings.HasPrefix(key, bootLostPrefix+name+"/") {
			delete(s.State.RecordNotified, key)
		}
	}
}

// bootWait is how long the beat still waits before it starts the role again after lost boots: bootLostFirst after one,
// bootLostAgain after more, from the last; zero when it may.
func (s *Shift) bootWait(name string, now time.Time) time.Duration {
	n, last := s.bootLost(name)
	if n == 0 {
		return 0
	}

	wait := bootLostFirst
	if n > 1 {
		wait = bootLostAgain
	}

	return max(0, last.Add(wait).Sub(now))
}

// bootLostNote is what the end of a role says of a lost boot: how many in a row, and when it is started again.
func (s *Shift) bootLostNote(name string, now time.Time) string {
	n, _ := s.bootLost(name)

	return fmt.Sprintf("; it ended before its boot turn was over (%d in a row): not started again for %s", n,
		span(s.bootWait(name, now)))
}

// memoryRearm is what every beat that finds memory enough does, whether or not it has a role to start: it clears the shortage
// the dispatcher was told of, so the next one is told again.
func (s *Shift) memoryRearm() {
	if s.MemoryLow == "" {
		delete(s.State.RecordNotified, memoryLowKey)
	}
}

// memoryHeld reports whether the beat starts nothing for the host being short of memory (MemoryLow, read before the beat), with
// the note for the dispatcher the first time in a row (memoryRearm ends the row).
func (s *Shift) memoryHeld(name string) (bool, []string) {
	if s.MemoryLow == "" {
		return false, nil
	}

	if s.State.RecordNotified[memoryLowKey] {
		return true, nil
	}

	if s.State.RecordNotified == nil {
		s.State.RecordNotified = map[string]bool{}
	}

	s.State.RecordNotified[memoryLowKey] = true
	note := fmt.Sprintf("%s: not started, the host is short of memory (%s); the ticker starts nothing until it is not", name, s.MemoryLow)
	s.log(name, "start-held", "", note)

	return true, []string{note}
}
