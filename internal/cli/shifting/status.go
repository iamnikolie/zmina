package shifting

import (
	"fmt"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli/ops/budget"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
)

// sourceFooter is what zmina ls says of the crew file against git: nothing while it is committed and level with its remote, else
// why no role starts and each drift, a line each.
func sourceFooter(s *shift.Shift) []string {
	startErr, drift := s.SourceTrouble()

	var out []string
	if startErr != "" {
		out = append(out, "source: no role starts: "+startErr)
	}

	for _, l := range drift {
		out = append(out, "source: "+l)
	}

	return out
}

// dispatchLine is the line zmina ls shows of who dispatches the crew now, "" for a dispatcher of its own.
func dispatchLine(c *crew.Crew, key string, now time.Time) string {
	if line := localnode.DispatchStandOf(c, key, now).Line(c.Location()); line != "" {
		return "dispatch: " + line
	}

	return ""
}

// viewSince is how long a role has been up, "-" when it is not.
func viewSince(v shift.View) string {
	if v.Since.IsZero() {
		return "-"
	}

	return time.Since(v.Since).Round(time.Minute).String()
}

// keepColumn is the KEEP column: KeepColumn, and the next scheduled run or the expiry when there is one.
func keepColumn(v shift.View) string {
	out := string(v.Keep)
	if !v.NextRun.IsZero() {
		out += " · next " + v.NextRun.Format("01-02 15:04")
	}

	if v.Temp {
		out += " · " + tempMark(v)
	} else if !v.Expires.IsZero() {
		out += " · expires " + v.Expires.Format("01-02")
	}

	return out
}

// tempMark is how a temporary role is marked: temp, and until when.
func tempMark(v shift.View) string {
	return "temp, until " + v.Expires.Local().Format("01-02 15:04")
}

// crewMoment is a moment in the crew's own time, with how long before it was: "12:03:10 (4m ago)".
func crewMoment(s *shift.Shift, at time.Time, ageSeconds int) string {
	if at.IsZero() {
		return ""
	}

	text := at.In(s.Crew.Location()).Format("15:04:05")
	if ageSeconds > 0 {
		text += " (" + txt.Age(time.Duration(ageSeconds)*time.Second) + " ago)"
	}

	return text
}

// flowLine carries today's measures in ls. It stays empty when nothing landed today or the log is unavailable.
func flowLine(c *crew.Crew, now time.Time) string {
	days, err := budget.FlowDays(c, now, now)
	if err != nil {
		return ""
	}

	for _, d := range days {
		if d.Date == now.In(c.Location()).Format(time.DateOnly) && d.Landed > 0 {
			return "flow today: " + d.Words()
		}
	}

	return ""
}

// holdFooter is the line zmina ls ends with for each plan hold that is on: nothing is delivered to the plan's roles until the
// window resets, and the owner's own line goes through.
func holdFooter(s *shift.Shift) []string {
	now := s.Now()

	var out []string

	for _, h := range s.PlanHolds(now) {
		out = append(out, "hold: "+budget.HoldWords(h, now)+"; the owner's own line passes (zmina limits)")
	}

	for _, line := range budget.WaitLines(s.PlanWaits(now), now) {
		out = append(out, "release: "+line)
	}

	return out
}

// scoutLine is what watch ls says of a scout under its table.
func scoutLine(name string, v *shift.ScoutView) string {
	seat := "the routes pick"
	if v.Seat != "" {
		seat = v.Seat
	}

	var parts []string

	switch {
	case v.Paused:
		parts = append(parts, shift.PauseWhy(name, v.Empty[:v.PauseAfter]))
	case v.Open != "":
		parts = append(parts, v.Open+" open: no new task until it closes")
	}

	if !v.Paused && len(v.Empty) > 0 && v.PauseAfter > 0 {
		parts = append(parts, fmt.Sprintf("%d of %d empty closes", len(v.Empty), v.PauseAfter))
	}

	out := fmt.Sprintf("%s is a scout: %s; memory %s", name, seat, v.Memory)
	if len(parts) > 0 {
		out += "; " + strings.Join(parts, "; ")
	}

	return out
}
