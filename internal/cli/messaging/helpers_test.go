package messaging

import (
	"os"
	"testing"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/clitest"
)

func TestMain(m *testing.M) { os.Exit(clitest.Main(m, nil)) }

// The fixtures every area's tests share, by the names these tests use.
var (
	testCrew = clitest.Crew
	mustCrew = clitest.MustCrew
)

// zm runs one command line of this area against a crew file, as a fresh process would.
func zm(t *testing.T, crewFile string, args ...string) (string, string, error) {
	t.Helper()

	return clitest.Run(t, crewFile, commands.Commands(), args...)
}

// over is the area over a run.
func over(run *cli.App) *area { return &area{run} }

// newRoot is a root of this area's commands over a run the test made.
func newRoot(a *area) *cobra.Command { return clitest.RootOver(a.App, commands.Commands()) }

// A role's doorbells and delivery cards (internal/cli/clitest), by the names these tests use.
var (
	writeCards   = clitest.WriteCards
	cardAt       = clitest.CardAt
	failedLines  = clitest.FailedLines
	linesFixture = clitest.LinesFixture
)
