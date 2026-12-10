package todoflow

import (
	"fmt"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/alarm"
)

// untilLead is how far ahead an --until given as a time of day must be: one sooner is the next day's.
const untilLead = 2 * time.Hour

// AskUntil reads todo add --until as an absolute time: HH:MM is the next such time on the crew's clock at least untilLead
// ahead; anything else is a span (6h, 90m, 2d, also +6h), read as an alarm's +6h is.
func AskUntil(text string, now time.Time, c alarm.Clock) (time.Time, error) {
	bad := fmt.Errorf("--until %q: HH:MM (the next such time at least 2h ahead) or a span (6h, 90m, 2d)", text)

	words := strings.Fields(text)
	if len(words) != 1 {
		return time.Time{}, bad
	}

	if strings.Contains(words[0], ":") {
		at, ok := nextClock(words[0], now, c.Loc)
		if !ok {
			return time.Time{}, bad
		}

		return at, nil
	}

	at, err := alarm.When("+"+strings.TrimPrefix(words[0], "+"), now, c)
	if err != nil {
		return time.Time{}, bad
	}

	return at, nil
}

// nextClock is the earliest moment at least untilLead after now whose wall clock in loc (nil: this machine's) reads clock
// (HH:MM or H:MM). A day whose clock skips that time (a DST gap) has none; one whose clock reads it twice (a DST fold)
// has both, each taken on its own.
func nextClock(clock string, now time.Time, loc *time.Location) (time.Time, bool) {
	hm, err := time.Parse("15:04", clock)
	if err != nil {
		if hm, err = time.Parse("3:04", clock); err != nil {
			return time.Time{}, false
		}
	}

	if loc == nil {
		loc = time.Local
	}

	earliest := now.Add(untilLead)
	local := now.In(loc)

	// time.Date picks one reading of a wall clock; the moments around it (no zone moves its clock by more than a few
	// hours) find a fold's other one, and a gap's is none of them.
	const step, reach = 15 * time.Minute, 4 * time.Hour

	// The days are counted on the calendar alone: the current wall time a day on can fall into a gap at midnight and
	// read as the day before.
	y0, m0, d0 := local.Date()

	for d := range 4 {
		y, m, day := time.Date(y0, m0, d0+d, 12, 0, 0, 0, time.UTC).Date()
		guess := time.Date(y, m, day, hm.Hour(), hm.Minute(), 0, 0, loc)

		for off := -reach; off <= reach; off += step {
			t := guess.Add(off)
			ty, tm, td := t.In(loc).Date()

			if ty == y && tm == m && td == day && t.In(loc).Hour() == hm.Hour() && t.In(loc).Minute() == hm.Minute() &&
				!t.Before(earliest) {
				return t, true
			}
		}
	}

	return time.Time{}, false
}

// UntilClause is an ask's --until as todo ls says it: the time alone on today's date, else its weekday too.
func UntilClause(until, now time.Time, loc *time.Location) string {
	until, now = until.In(loc), now.In(loc)
	if until.Format(time.DateOnly) == now.Format(time.DateOnly) {
		return "until " + until.Format("15:04")
	}

	return "until " + until.Format("Mon 15:04")
}
