package crewing

import (
	"os"
	"testing"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/clitest"
)

func TestMain(m *testing.M) { os.Exit(clitest.Main(m, nil)) }

// The fixtures every area's tests share, by the names these tests use.
var (
	testCrew = clitest.Crew
	mustCrew = clitest.MustCrew
	stateOf  = clitest.StateOf
	mustRead = clitest.MustRead
)

// zm runs one command line of this area against a crew file, as a fresh process would.
func zm(t *testing.T, crewFile string, args ...string) (string, string, error) {
	t.Helper()

	return clitest.Run(t, crewFile, commands.Commands(), args...)
}

// over is the area over a run.
func over(run *cli.App) *area { return &area{run} }

// A crew over nodes and the node this machine is (internal/cli/clitest), by the names these tests use.
const spreadDecl = clitest.SpreadDecl

var (
	asNode     = clitest.AsNode
	spreadCrew = clitest.SpreadCrew
	readString = clitest.ReadString
)

var inboxOf = clitest.InboxOf

// The crew file's history and clone (internal/cli/clitest), by the names these tests use.
var (
	crewChanged = clitest.CrewChanged
	withSource  = clitest.WithSource
	officeClone = clitest.OfficeClone
)
