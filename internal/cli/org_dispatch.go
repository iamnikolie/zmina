package cli

import (
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
)

// DispatchLine is the line zmina ls shows of who dispatches the crew now, "" for a dispatcher of its own.
func DispatchLine(c *crew.Crew, key string, now time.Time) string {
	if line := DispatchStandOf(c, key, now).Line(c.Location()); line != "" {
		return "dispatch: " + line
	}

	return ""
}
