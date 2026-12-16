package cockpit

import (
	"io"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/stretchr/testify/assert"
)

// The page's "today" is on the clock the cells' days are: the crew's. With the machine 14 hours ahead of UTC and the crew
// 12 behind, the two are never on one date, and a reply made now is today's.
func TestUICostTodayIsTheCrewsDay(t *testing.T) {
	crewFile := usageZoneCrew(t, time.FixedZone("far east", 14*3600), "timezone: Etc/GMT+12\n", time.Now())

	got := over(&cli.App{Out: io.Discard, Err: io.Discard, CrewFile: crewFile}).readUICost()

	assert.InDelta(t, 0.080016, got.Today, 1e-9)
	assert.InDelta(t, 0.080016, got.Week, 1e-9)
}
