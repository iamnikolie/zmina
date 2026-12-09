package shift

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/alarm"
)

// beatGapPrefix keys a silence the dispatcher was told of, as a key of RecordNotified (no field of its own):
// beat-gap/<since>/<until>/<seats that ended, comma-separated>, the times in Unix seconds. BeatGaps reads the newest for
// beatGapTold after it; the beat drops older ones.
const beatGapPrefix = "beat-gap/"

// beatGapOwnerKey keys a silence the owner was told of, as a key of RecordNotified: beat-gap/owner/<since in Unix seconds>. One
// push for each silence; the beat drops the keys of silences older than beatGapOwnerKeep.
const (
	beatGapOwnerKey  = beatGapPrefix + "owner/"
	beatGapOwnerKeep = 48 * time.Hour
)

// beatGapOwnerMin is the silence of the ticker the owner is told of: the machine is kept awake on purpose, so a gap longer
// than this is news whether or not it slept.
const beatGapOwnerMin = 15 * time.Minute

// beatGapBy is who set the owner's reminder of a silence: it is pushed, and not put on the todo (remindOwner).
const beatGapBy = "beat-gap"

// beatGapTold is how long after the beat that ended it a silence stays on the record BeatGaps reads.
const beatGapTold = 30 * time.Minute

// BeatGap is a silence of the crew's own ticker as the first beat after it found it: from the beat before to that beat, and the
// seats that had ended meanwhile.
type BeatGap struct {
	Since, Until time.Time
	Ended        []string
}

// Words is the silence in words: "the ticker was silent 85h (since 11-22 07:04); ended meanwhile: dispatcher, dev".
func (g BeatGap) Words(loc *time.Location) string {
	w := fmt.Sprintf("the ticker was silent %s (since %s)", span(g.Until.Sub(g.Since)), g.Since.In(loc).Format("01-02 15:04"))
	if len(g.Ended) == 0 {
		return w + "; no seat ended meanwhile"
	}

	return w + "; ended meanwhile: " + strings.Join(g.Ended, ", ")
}

// OwnerWords is the silence as the owner reads it, plain: "The shift stood still 50m (22:02-22:52): the machine slept." or "...: the
// ticker did not run.", and "Seats that ended: dev, harvester." when some did. Slept says the machine's sleep explains it.
func (g BeatGap) OwnerWords(loc *time.Location, slept bool) string {
	since, until := g.Since.In(loc), g.Until.In(loc)

	from, to := since.Format("15:04"), until.Format("15:04")
	if since.YearDay() != until.YearDay() || since.Year() != until.Year() {
		from, to = since.Format("01-02 15:04"), until.Format("01-02 15:04")
	}

	cause := "the ticker did not run"
	if slept {
		cause = "the machine slept"
	}

	w := fmt.Sprintf("The shift stood still %s (%s\u2013%s): %s.", ownerSpan(g.Until.Sub(g.Since)), from, to, cause)
	if len(g.Ended) > 0 {
		w += " Seats that ended: " + strings.Join(g.Ended, ", ") + "."
	}

	return w
}

// ownerSpan is a silence in the words the owner reads: 50m, 1h50m, 3h, 3d.
func ownerSpan(d time.Duration) string {
	switch {
	case d >= 48*time.Hour:
		return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
	case d >= time.Hour:
		if m := int(d % time.Hour / time.Minute); m > 0 {
			return fmt.Sprintf("%dh%dm", int(d/time.Hour), m)
		}

		return fmt.Sprintf("%dh", int(d/time.Hour))
	}

	return fmt.Sprintf("%dm", int(d/time.Minute))
}

// beatGap is what the first beat after a gap does: the gap goes in the log (beat-gap, with the seats that ended), the
// dispatcher hears it (kept for BeatGaps) unless sleep explains it and no seat ended: a laptop asleep at night is no news
// to a role. The owner hears every gap longer than beatGapOwnerMin, slept through or not (beatGapOwner).
// Sleep explains it when the machine woke after the last beat, not after this one, and this beat came within beatGapMax
// of the wake; a ticker silent longer than that after the wake was silent awake, however briefly the machine slept before.
// A wake that is not between the two beats (a clock set back since, a time that cannot be) proves no sleep. Woke is when
// the machine last woke (zero: not known, as on Linux, where it is told).
func (s *Shift) beatGap(gap time.Duration, now time.Time, ended []string) []string {
	g := BeatGap{Since: s.lastBeat, Until: now, Ended: ended}

	detail := fmt.Sprintf("no beat for %s, since %s", gap.Round(time.Minute), s.lastBeat.Format("01-02 15:04"))
	if len(ended) > 0 {
		detail += "; ended meanwhile: " + strings.Join(ended, ", ")
	}

	s.log("", "beat-gap", "", detail)

	slept := !s.Woke.IsZero() && s.Woke.After(s.lastBeat) && !s.Woke.After(now) && now.Sub(s.Woke) <= beatGapMax

	var notes []string

	if !slept || len(ended) > 0 {
		for key := range s.State.RecordNotified {
			if strings.HasPrefix(key, beatGapPrefix) {
				delete(s.State.RecordNotified, key)
			}
		}

		if s.State.RecordNotified == nil {
			s.State.RecordNotified = map[string]bool{}
		}

		s.State.RecordNotified[beatGapPrefix+strconv.FormatInt(g.Since.Unix(), 10)+"/"+strconv.FormatInt(g.Until.Unix(), 10)+"/"+
			strings.Join(ended, ",")] = true

		notes = []string{g.Words(s.Crew.Location())}
	}

	if gap > beatGapOwnerMin {
		s.beatGapOwner(g, slept)
	}

	return notes
}

// beatGapOwner tells the owner of a silence once: a reminder that rings on the next beat, so it goes the way every reminder
// does (the todo, the crew's notify command, the plugins) with no channel of its own. Keyed by the silence's start
// (RecordNotified), so a beat that comes to it again says nothing more; the keys of old silences are dropped here.
func (s *Shift) beatGapOwner(g BeatGap, slept bool) {
	for key := range s.State.RecordNotified {
		rest, ok := strings.CutPrefix(key, beatGapOwnerKey)
		if !ok {
			continue
		}

		if at, err := strconv.ParseInt(rest, 10, 64); err != nil || g.Until.Sub(time.Unix(at, 0)) > beatGapOwnerKeep {
			delete(s.State.RecordNotified, key)
		}
	}

	key := beatGapOwnerKey + strconv.FormatInt(g.Since.Unix(), 10)
	if s.Alarms == nil || s.State.RecordNotified[key] {
		return
	}

	line := g.OwnerWords(s.Crew.Location(), slept)

	if _, err := s.Alarms.Add(alarm.Alarm{Kind: alarm.Remind, At: g.Until, When: "now", Text: line, By: beatGapBy}, g.Until); err != nil {
		s.log("", "beat-gap", "", "the owner was not told: "+err.Error())

		return
	}

	if s.State.RecordNotified == nil {
		s.State.RecordNotified = map[string]bool{}
	}

	s.State.RecordNotified[key] = true
}

// BeatGaps is the silence of the crew's own ticker the dispatcher was last told of, when the beat that ended it was within
// beatGapTold of now.
func (st *State) BeatGaps(now time.Time) []BeatGap {
	var out []BeatGap

	for key := range st.RecordNotified {
		rest, ok := strings.CutPrefix(key, beatGapPrefix)
		if !ok {
			continue
		}

		parts := strings.SplitN(rest, "/", 3)
		if len(parts) != 3 {
			continue
		}

		since, err1 := strconv.ParseInt(parts[0], 10, 64)
		until, err2 := strconv.ParseInt(parts[1], 10, 64)

		if err1 != nil || err2 != nil || now.Sub(time.Unix(until, 0)) > beatGapTold {
			continue
		}

		g := BeatGap{Since: time.Unix(since, 0), Until: time.Unix(until, 0)}
		if parts[2] != "" {
			g.Ended = strings.Split(parts[2], ",")
		}

		out = append(out, g)
	}

	return out
}
