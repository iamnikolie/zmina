package checkup

import (
	"io"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/clitest"
)

// version is the zmina version the tests' runs carry.
var version = "test"

// The fixtures every area's tests share, by the names these tests use.
var (
	testCrew    = clitest.Crew
	mustCrew    = clitest.MustCrew
	fakeAuth    = clitest.FakeAuth
	machineTurn = clitest.MachineTurn
	holdSlot    = clitest.HoldSlot
	unitCrew    = clitest.UnitCrew
	mustRead    = clitest.MustRead
)

// zm runs one command line of this area against a crew file, as a fresh process would.
func zm(t *testing.T, crewFile string, args ...string) (string, string, error) {
	t.Helper()

	return clitest.Run(t, crewFile, commands.Commands(), args...)
}

// over is the area over a run of this zmina's version.
func over(run *cli.App) *area {
	run.Version = version

	return &area{run}
}

// beatOf runs one of the area's beats over the crew file now, as the ticker's beat does.
func beatOf(t *testing.T, crewFile string, run func(*area, time.Time)) {
	t.Helper()

	run(over(&cli.App{CrewFile: crewFile, Out: io.Discard, Err: io.Discard}), time.Now())
}
