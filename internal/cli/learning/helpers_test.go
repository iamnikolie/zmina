package learning_test

import (
	"bytes"
	"io"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/cmd"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/clitest"
	"github.com/iamnikolie/zmina/internal/cli/learning"
)

func TestMain(m *testing.M) { os.Exit(clitest.Main(m, nil)) }

// The fixtures every area's tests share, by the names these tests use.
var (
	testCrew    = clitest.Crew
	mustCrew    = clitest.MustCrew
	signalsOf   = clitest.SignalsOf
	lessonsRepo = clitest.LessonsRepo
	withTop     = clitest.WithTop
	recorder    = clitest.Recorder
	told        = clitest.Told
)

// zm runs one command line of the whole tree against a crew file, as a fresh process would.
func zm(t *testing.T, crewFile string, args ...string) (string, string, error) {
	t.Helper()

	var out, errb bytes.Buffer

	root := cmd.NewRoot(&out, &errb)
	root.SetArgs(append([]string{"--crew", crewFile}, args...))
	err := root.Execute()

	return out.String(), errb.String(), err
}

// coordRun runs one command line that must succeed and returns what it printed.
func coordRun(t *testing.T, file string, args ...string) string {
	t.Helper()

	out, stderr, err := zm(t, file, args...)
	require.NoError(t, err, stderr)

	return out
}

// over is the area over a run wired as cmd wires its own.
func over(run *cli.App) *learning.Learning { return learning.Over(cmd.Wire(run)) }

// deliver runs the plugins' delivery once, as the beat's detached run does, at a moment.
func deliver(file string, at time.Time) {
	cmd.Wire(&cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard}).Beat("deliver", at)
}

// The whole-tree fixtures (internal/cli/clitest) over cmd's root.
func nodeHome(t *testing.T) (def, ops string)        { return clitest.NodeHome(t, zm) }
func farBox(t *testing.T, homeA, from string) string { return clitest.FarBox(t, homeA, from, zm) }

var outboxBodies = clitest.OutboxBodies

func TestTellReceiptsHelperProcess(t *testing.T) { clitest.HelperProcess(t, cmd.NewRoot) }
