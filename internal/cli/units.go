package cli

import (
	"os"
	"path/filepath"
	"runtime"

	"github.com/iamnikolie/zmina/internal/crew"
)

// The ticker's and the courier's service units: launchd on macOS, systemd on Linux.

// LaunchdUnits says whether the plists of the crew's ticker and courier are on disk.
func LaunchdUnits(c *crew.Crew) (ticker, courier bool) {
	return FileExists(PlistPath(c.LaunchdLabel())), FileExists(PlistPath(c.CourierLabel()))
}

func PlistPath(label string) string {
	return crew.ExpandHome("~/Library/LaunchAgents/" + label + ".plist")
}

func SystemdDir() string {
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "systemd", "user")
	}

	return crew.ExpandHome("~/.config/systemd/user")
}

func UnitExists(unit string) bool {
	_, err := os.Stat(filepath.Join(SystemdDir(), unit+".timer"))

	return err == nil
}

// SystemdUnits says whether the crew's ticker timer and courier service are on disk.
func SystemdUnits(c *crew.Crew) (ticker, courier bool) {
	return UnitExists(c.SystemdUnit()), FileExists(filepath.Join(SystemdDir(), c.CourierUnit()+".service"))
}

// CourierLog is where the courier's output goes when its service runs it: courier.log next to the crew file. The
// retention pass cuts it as it cuts tick.log.
func CourierLog(c *crew.Crew) string { return c.Layout().CourierLog() }

// CourierRestartSeconds is the least time between two starts of the courier by its supervisor (launchd's
// ThrottleInterval, systemd's RestartSec): launchd's own default, said out loud. A courier that ends at once
// (a second one finds the first's lock; a crew file not there yet) is started again this often, each time one line in
// courier.log; and one that ended for a new binary is back within it, the beat delivering meanwhile.
const CourierRestartSeconds = 10

// FileExists reports whether something is at path.
func FileExists(path string) bool {
	_, err := os.Stat(path)

	return err == nil
}

// InstalledUnits says whether the ticker's unit and the courier's are on disk for the crew: the files of this
// machine's service manager, not a question put to it. A machine with neither launchd nor systemd has neither.
func InstalledUnits(c *crew.Crew) (ticker, courier bool) {
	switch runtime.GOOS {
	case "darwin":
		return LaunchdUnits(c)
	case "linux":
		return SystemdUnits(c)
	}

	return false, false
}
