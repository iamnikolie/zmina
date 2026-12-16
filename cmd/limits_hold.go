package cmd

import (
	"fmt"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/limits"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
)

// holdWords is a hold in one line, as zmina limits and zmina ls say it: `claude 5h window at 97%, until 14:00 (6 roles, 14
// lines waiting)`.
func holdWords(h limits.HoldInfo, now time.Time) string {
	roles := fmt.Sprintf("%d %s", len(h.Roles), txt.Plural(len(h.Roles), "role", "roles"))

	return fmt.Sprintf("%s (%s, %d %s waiting)", shift.PlanHoldWords(h.Hold, now, h.Reset.Location()), roles, h.Lines,
		txt.Plural(h.Lines, "line", "lines"))
}

// holdFooter is the line zmina ls ends with for each plan hold that is on: nothing is delivered to the plan's roles until the
// window resets, and the owner's own line goes through.
func holdFooter(s *shift.Shift) []string {
	now := s.Now()

	var out []string

	for _, h := range s.PlanHolds(now) {
		out = append(out, "hold: "+holdWords(h, now)+"; the owner's own line passes (zmina limits)")
	}

	for _, line := range cli.WaitLines(s.PlanWaits(now), now) {
		out = append(out, "release: "+line)
	}

	return out
}
