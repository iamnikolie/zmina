package shifting

import (
	"os"
	"testing"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/clitest"
	"github.com/iamnikolie/zmina/internal/screenview"
	"github.com/spf13/cobra"
)

func TestMain(m *testing.M) { os.Exit(clitest.Main(m, nil)) }

// version is the zmina version the tests' runs carry.
var version = "test"

// The fixtures every area's tests share, by the names these tests use.
var (
	testCrew     = clitest.Crew
	mustCrew     = clitest.MustCrew
	stateOf      = clitest.StateOf
	unitCrew     = clitest.UnitCrew
	snapshotDir  = clitest.SnapshotDir
	contextLines = clitest.ContextLines
)

func compactScreen(text string, n int) string { return screenview.Reader{}.CompactScreen(text, n) }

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

// newRoot is a root of this area's commands over a run the test made.
func newRoot(a *area) *cobra.Command { return clitest.RootOver(a.App, commands.Commands()) }

// A role's rotation records (internal/cli/clitest), by the names these tests use.
var (
	rotationRecord  = clitest.RotationRecord
	rotationLinesAt = clitest.RotationLinesAt
)

const (
	rotRebuilt = clitest.RotRebuilt
	rotLost    = clitest.RotLost
	rotOpen    = clitest.RotOpen
)

func screenHas(t *testing.T, file, role, text string) {
	t.Helper()
	clitest.ScreenHas(t, zm, file, role, text)
}
