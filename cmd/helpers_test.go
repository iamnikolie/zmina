package cmd

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/clitest"
	"github.com/iamnikolie/zmina/internal/cli/cockpit"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/doctor"
	"github.com/iamnikolie/zmina/internal/shift"
)

// zm runs one command line against a crew file, as a fresh process would.
func zm(t *testing.T, crewFile string, args ...string) (string, string, error) {
	t.Helper()

	var out, errb bytes.Buffer

	root := NewRoot(&out, &errb)
	root.SetArgs(append([]string{"--crew", crewFile}, args...))
	err := root.Execute()

	return out.String(), errb.String(), err
}

// The fixtures every area's tests share (internal/cli/clitest), by their old names here.

var (
	mustRead      = clitest.MustRead
	mustCrew      = clitest.MustCrew
	fakeAuth      = clitest.FakeAuth
	listing       = clitest.Listing
	machineTurn   = clitest.MachineTurn
	holdSlot      = clitest.HoldSlot
	snapshotDir   = clitest.SnapshotDir
	limitsRollout = clitest.LimitsRollout
	usageCrew     = clitest.UsageCrew
	usageTurn     = clitest.UsageTurn
	usageWrite    = clitest.UsageWrite
	flowCrew      = clitest.FlowCrew
	mustScan      = clitest.MustScan
	stateOf       = clitest.StateOf
	signalsOf     = clitest.SignalsOf
	withTop       = clitest.WithTop
)

// testCrew is clitest.Crew with what cmd's own beat would read of the machine kept out of the test: whether claude's
// login holds.
func testCrew(t *testing.T, roles string) string {
	t.Helper()

	path := clitest.Crew(t, roles)

	// Nor does the claude of the machine say whether its login holds: the ticker asks nothing of it unless a test says so.
	keepLogin := cockpit.LoginRead
	cockpit.LoginRead = func(string, string) (doctor.Login, error) { return doctor.Login{}, errors.New("not asked in tests") }
	t.Cleanup(func() { cockpit.LoginRead = keepLogin })

	return path
}

// The whole-tree fixtures (internal/cli/clitest) over cmd's root.
func nodeHome(t *testing.T) (def, ops string)        { return clitest.NodeHome(t, zm) }
func farBox(t *testing.T, homeA, from string) string { return clitest.FarBox(t, homeA, from, zm) }

var outboxBodies = clitest.OutboxBodies

func TestTellReceiptsHelperProcess(t *testing.T) { clitest.HelperProcess(t, NewRoot) }

// doctorCheck runs one of the areas' doctor checks by name over a crew, as doctor runs it.
func doctorCheck(name string, c *crew.Crew, add func(name, level, format string, args ...any)) {
	Wire(&cli.App{Out: io.Discard, Err: io.Discard}).Check(name, c, nil, add)
}

// The crews under a home the tests make (internal/cli/clitest), by the names these tests use.
var (
	uiHome     = clitest.CrewsHome
	crewPathOf = clitest.CrewPathOf
)

var getItems = clitest.GetItems

// A role's rotation records (internal/cli/clitest), by the names these tests use.
var (
	rotationRecord  = clitest.RotationRecord
	evidenceLines   = clitest.EvidenceLines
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

// A role's doorbells and delivery cards (internal/cli/clitest), by the names these tests use.
var (
	putBellAt    = clitest.PutBellAt
	writeCards   = clitest.WriteCards
	cardAt       = clitest.CardAt
	failedLines  = clitest.FailedLines
	linesFixture = clitest.LinesFixture
)

// zmCode runs one command line and gives its stdout, its stderr and its exit code.
func zmCode(t *testing.T, file, stdin string, args ...string) (string, string, int) {
	t.Helper()

	var out, errb bytes.Buffer

	root := NewRoot(&out, &errb)
	root.SetIn(strings.NewReader(stdin))

	code := 0
	if err := runLine(root, append([]string{"--crew", file}, args...)); err != nil {
		code = 1

		var ee *cli.ExitError
		if errors.As(err, &ee) {
			code = ee.Code
		}
	}

	return out.String(), errb.String(), code
}

// Moved to the shared fixtures (internal/cli/clitest), by their old names here.
type codexSeatCrew = clitest.CodexSeatCrew
type nowPeer = clitest.NowPeer
type nowReg = clitest.NowReg
type nowRoles = clitest.NowRoles
type nowTmux = clitest.NowTmux
type seatTmux = clitest.SeatTmux
type waitClock = clitest.WaitClock

const (
	stopFailure  = clitest.StopFailure
	reviewRoutes = clitest.ReviewRoutes
	reviewSeats  = clitest.ReviewSeats
	testHandoff  = clitest.TestHandoff
)

var (
	eventsNamed      = clitest.EventsNamed
	as               = clitest.As
	askerSignals     = clitest.AskerSignals
	beat             = clitest.Beat
	bodies           = clitest.Bodies
	closeAs          = clitest.CloseAs
	codexSeats       = clitest.CodexSeats
	commit           = clitest.Commit
	countIn          = clitest.CountIn
	dispatcherLines  = clitest.DispatcherLines
	due              = clitest.Due
	eventsOf         = clitest.EventsOf
	exitCode         = clitest.ExitCode
	flat             = clitest.Flat
	handoffFile      = clitest.HandoffFile
	ids              = clitest.Ids
	isUp             = clitest.IsUp
	kept             = clitest.Kept
	marker           = clitest.Marker
	newCodexSeatCrew = clitest.NewCodexSeatCrew
	newWaitClock     = clitest.NewWaitClock
	readTask         = clitest.ReadTask
	resolveLine      = clitest.ResolveLine
	resultFile       = clitest.ResultFile
	reviewBeatOutput = clitest.ReviewBeatOutput
	reviewCrew       = clitest.ReviewCrew
	reviewCrewRoutes = clitest.ReviewCrewRoutes
	saveHandoff      = clitest.SaveHandoff
	shellSplit       = clitest.ShellSplit
	taskCount        = clitest.TaskCount
	waitResultFile   = clitest.WaitResultFile
	withRole         = clitest.WithRole
	workTask         = clitest.WorkTask
	zmIn             = clitest.ZmIn
)

// NewShift, ReadState and WithState are the run's over the wired run, for the tests that build an app by hand: every
// shift is composed as cmd composes its own.
func (a *app) NewShift() (*shift.Shift, error) { return a.wired().NewShift() }

func (a *app) ReadState(fn func(s *shift.Shift) error) error { return a.wired().ReadState(fn) }

func (a *app) WithState(fn func(s *shift.Shift) error) error { return a.wired().WithState(fn) }
