package meshing_test

import (
	"os"
	"testing"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/cmd"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/clitest"
	"github.com/iamnikolie/zmina/internal/cli/meshing"
)

// TestMain runs the mesh's tests in the sandbox the command areas share, over the whole tree as cmd runs its own.
func TestMain(m *testing.M) {
	clitest.UseTree(cmd.NewRoot, cmd.Wire)
	os.Exit(clitest.Main(m, cmd.Sandbox))
}

// TestTellReceiptsHelperProcess is the whole tree run as a child zmina, for the tests that start one (a peer's command).
func TestTellReceiptsHelperProcess(t *testing.T) { clitest.HelperProcess(t, cmd.NewRoot) }

// zm runs one command line of the whole tree against a crew file, as a fresh process would.
var zm = clitest.Zm

// nodeHome is the node fixture (clitest.NodeHome) over the whole tree.
func nodeHome(t *testing.T) (def, ops string) { return clitest.NodeHome(t, zm) }

// farBox is the far node's box fixture (clitest.FarBox) over the whole tree.
func farBox(t *testing.T, homeA, from string) string { return clitest.FarBox(t, homeA, from, zm) }

// over is the area over a run wired as cmd wires its own.
func over(run *cli.App) *meshing.Mesh { return meshing.Over(cmd.Wire(run)) }

// newRoot is the whole tree over the area's run.
func newRoot(a *meshing.Mesh) *cobra.Command { return a.Root(a.App) }

// The shared fixtures (internal/cli/clitest), by the names cmd's tests know them.
var (
	asNode       = clitest.AsNode
	crewPathOf   = clitest.CrewPathOf
	fakeClaude   = clitest.FakeClaude
	inboxOf      = clitest.InboxOf
	mustCrew     = clitest.MustCrew
	mustRead     = clitest.MustRead
	outboxBodies = clitest.OutboxBodies
	readString   = clitest.ReadString
	spreadCrew   = clitest.SpreadCrew
	spreadDecl   = clitest.SpreadDecl
	stateOf      = clitest.StateOf
	testCrew     = clitest.Crew
	uiHome       = clitest.CrewsHome
	zminaItems   = clitest.HousekeepingAsks
)

// More of the shared fixtures (internal/cli/clitest), by the names cmd's tests know them.
type countedReg = clitest.CountedReg
type countedTmux = clitest.CountedTmux
type nowPeer = clitest.NowPeer
type nowReg = clitest.NowReg
type nowRoles = clitest.NowRoles
type passCalls = clitest.PassCalls
type waitClock = clitest.WaitClock

var (
	eventsNamed      = clitest.EventsNamed
	as               = clitest.As
	asRole           = clitest.AsRole
	askerSignals     = clitest.AskerSignals
	beat             = clitest.Beat
	bodies           = clitest.Bodies
	closeAs          = clitest.CloseAs
	codexSeats       = clitest.CodexSeats
	countIn          = clitest.CountIn
	dispatcherLines  = clitest.DispatcherLines
	doctorReport     = clitest.DoctorReport
	draft            = clitest.Draft
	eventsOf         = clitest.EventsOf
	exitCode         = clitest.ExitCode
	ids              = clitest.Ids
	isUp             = clitest.IsUp
	kept             = clitest.Kept
	newCodexSeatCrew = clitest.NewCodexSeatCrew
	newWaitClock     = clitest.NewWaitClock
	pushCrew         = clitest.PushCrew
	readTask         = clitest.ReadTask
	resolveLine      = clitest.ResolveLine
	resultFile       = clitest.ResultFile
	reviewBeatOutput = clitest.ReviewBeatOutput
	reviewCrew       = clitest.ReviewCrew
	shellSplit       = clitest.ShellSplit
	taskCount        = clitest.TaskCount
	waitResultFile   = clitest.WaitResultFile
	withRole         = clitest.WithRole
	workTask         = clitest.WorkTask
	zmIn             = clitest.ZmIn
)

const stopFailure = clitest.StopFailure
