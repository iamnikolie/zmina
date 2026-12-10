package doctor

import (
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
)

// rotationStale is how long a rotation may stay open before doctor says so: the beat tells the dispatcher of one at 15 min and
// closes it once it confirmed or its time ran out, never while the role is at work; one open for an hour is a role at work
// all that time, a ticker that is not running, or a record and a state that do not agree.
const rotationStale = time.Hour

// CheckRotations warns of each rotation of the crew that is open past rotationStale. It only reads the records, and says nothing
// when none is.
func CheckRotations(c *crew.Crew, now time.Time, add func(name, level, format string, args ...any)) {
	rots, err := shift.ReadRotations(c.Layout(), "")
	if err != nil {
		add("rotations", "warn", "%v", err)

		return
	}

	for _, r := range rots {
		base, _, _ := strings.Cut(r.Role, "#")
		if _, ok := c.Roles[base]; !ok || !r.Open() || r.Trim() || now.Sub(r.Prepared) < rotationStale {
			continue
		}

		since := r.Prepared
		if !r.Started.IsZero() {
			since = r.Started
		}

		// What it is, and where to look: an abort is the owner's to decide, never a hint of a check (the role may be at work).
		add("rotations", "warn", "%s: rotation %s (%s) has been open for %s, %s: its fresh conversation was not confirmed to have its "+
			"context, and the role may be at work in it; zmina sys rotation show %s", r.Role, r.ID, r.Kind, txt.Age(now.Sub(since)), r.Phase,
			r.Role)
	}
}
