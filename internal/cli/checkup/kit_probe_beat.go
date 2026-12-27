package checkup

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/kit"
	"github.com/iamnikolie/zmina/internal/shift"
)

// kitProbeLook is how often the beat asks claude which release is installed: the answer is a call to the binary, so not every beat.
// kitProbeAgain is how long it waits before it starts a probe of one release once more, when the last one recorded nothing (no
// login, a plan at its limit, a session that did not answer).
const (
	kitProbeLook  = 30 * time.Minute
	kitProbeAgain = 6 * time.Hour
)

// kitProbeStamp is kit-probe.json next to the crew file: when claude was last asked its release, and for which release the beat
// last started a probe, and when.
type kitProbeStamp struct {
	Looked  time.Time `json:"looked"`
	Release string    `json:"release,omitempty"`
	Started time.Time `json:"started,omitempty"`
}

func kitProbeStampPath(dir string) string { return filepath.Join(dir, "kit-probe.json") }

// kitProbeBeat starts zmina kit probe itself when the installed Claude Code is a release no probe of a kit role here was recorded
// on: a release comes by itself (Claude Code updates on its own), and until someone ran the probe by hand doctor failed the crew.
// A role whose probe is recorded, passed or failed, is not probed again: a failed one stays doctor's fail until it is mended and
// probed by hand. The stamp is written before claude is asked and before the probe starts, so a beat that cannot record it does
// neither. The probe runs in a process of its own (one haiku turn a kit role): it never holds a beat.
func (a *area) kitProbeBeat(now time.Time) {
	c, err := crew.Load(a.CrewPath())
	if err != nil {
		return
	}

	var roles []string

	for _, n := range c.Names() {
		if r := c.Roles[n]; r.IsClaude() && unprobable(c, r) == "" {
			roles = append(roles, n)
		}
	}

	if len(roles) == 0 {
		return
	}

	dir := c.StateDir()

	var seen kitProbeStamp
	if raw, err := os.ReadFile(kitProbeStampPath(dir)); err == nil {
		_ = json.Unmarshal(raw, &seen)
	}

	if !seen.Looked.IsZero() && !now.Before(seen.Looked) && now.Sub(seen.Looked) < kitProbeLook {
		return
	}

	seen.Looked = now
	if !writeKitProbeStamp(dir, seen) {
		return
	}

	bin, err := cli.LookIn(shift.RolePath(os.Getenv("PATH")), c.Claude)
	if err != nil {
		return
	}

	text, _ := runVersion(bin)

	v, ok := releaseOf(text)
	if !ok {
		return
	}

	release := fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2])

	rec, err := kit.ReadRecord(c.Layout().KitProbe("claude", release))
	if err != nil {
		// A record that does not read is doctor's to say; a probe would write over what may be mended.
		return
	}

	var missing []string

	for _, n := range roles {
		if rec == nil {
			missing = append(missing, n)

			continue
		}

		if _, probed := rec.Roles[n]; !probed {
			missing = append(missing, n)
		}
	}

	if len(missing) == 0 {
		return
	}

	if seen.Release == release && !seen.Started.IsZero() && !now.Before(seen.Started) && now.Sub(seen.Started) < kitProbeAgain {
		return
	}

	seen.Release, seen.Started = release, now
	if !writeKitProbeStamp(dir, seen) {
		return
	}

	spawn := a.Spawn
	if spawn == nil {
		spawn = cli.SpawnDetached
	}

	if err := spawn([]string{"--crew", c.Path, "kit", "probe"}); err != nil {
		a.PrintTick([]string{"kit: the probe on Claude Code " + release + " could not be started: " + err.Error()})

		return
	}

	a.PrintTick([]string{"kit: Claude Code " + release + " has no probe of " + strings.Join(missing, ", ") +
		": probing (zmina doctor says how it went)"})
}

// writeKitProbeStamp records the stamp; it says whether it was written.
func writeKitProbeStamp(dir string, st kitProbeStamp) bool {
	raw, err := json.Marshal(st)

	return err == nil && fsx.WriteFile(kitProbeStampPath(dir), append(raw, '\n'), 0o600) == nil
}
