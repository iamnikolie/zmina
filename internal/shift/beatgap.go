package shift

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// beatGapPrefix keys a silence the dispatcher was told of, as a key of RecordNotified (no field of its own):
// beat-gap/<since>/<until>/<seats that ended, comma-separated>, the times in Unix seconds. BeatGaps reads the newest for
// beatGapTold after it; the beat drops older ones.
const beatGapPrefix = "beat-gap/"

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

// beatGap is what the first beat after a gap does: the gap goes in the log (beat-gap, with the seats that ended), and the
// dispatcher hears it (kept for BeatGaps), unless sleep explains it and no seat ended: a laptop asleep at night is no news.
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
	if slept && len(ended) == 0 {
		return nil
	}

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

	return []string{g.Words(s.Crew.Location())}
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
