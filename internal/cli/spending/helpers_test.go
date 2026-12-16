package spending

import (
	"testing"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/clitest"
)

// version is the zmina version the tests' runs carry.
var version = "test"

// The fixtures every area's tests share, by the names these tests use.
var (
	testCrew      = clitest.Crew
	mustCrew      = clitest.MustCrew
	limitsRollout = clitest.LimitsRollout
	usageCrew     = clitest.UsageCrew
	usageTurn     = clitest.UsageTurn
	usageWrite    = clitest.UsageWrite
	usageZoneCrew = clitest.UsageZoneCrew
	mustRead      = clitest.MustRead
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
