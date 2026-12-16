package cockpit_test

import (
	"bytes"
	"testing"

	"github.com/iamnikolie/zmina/cmd"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/clitest"
	"github.com/iamnikolie/zmina/internal/cli/cockpit"
)

// The integration tests of the cockpit: the page's work over commands of other areas, run through the whole tree (cmd).

// The fixtures every area's tests share, by the names these tests use.
var testCrew = clitest.Crew

// workCrewRoles are the roles of a crew with a seat and its reviewer.
const workCrewRoles = "  dev:\n    boot: hi\n  reviewer:\n    boot: hi\n"

// zm runs one command line of the whole tree against a crew file, as a fresh process would.
func zm(t *testing.T, crewFile string, args ...string) (string, string, error) {
	t.Helper()

	var out, errb bytes.Buffer

	root := cmd.NewRoot(&out, &errb)
	root.SetArgs(append([]string{"--crew", crewFile}, args...))
	err := root.Execute()

	return out.String(), errb.String(), err
}

// over is the area over a run wired as cmd wires its own.
func over(run *cli.App) *cockpit.Cockpit { return cockpit.Over(cmd.Wire(run)) }
