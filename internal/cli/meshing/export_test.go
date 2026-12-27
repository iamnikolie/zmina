package meshing

import (
	"context"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/move"
	"github.com/iamnikolie/zmina/internal/remotereq"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

// What the integration tests (package meshing_test) reach of the area's internals. The tests run the whole tree
// (cmd) over a node's crews, so they live outside the package; these names are theirs alone.

// Mesh is the area over a run.
type Mesh = area

// Over is the area over run.
func Over(run *cli.App) *Mesh { return &area{App: run} }

// OverFault is the area over run whose moves die at the phase fault names (cli.App.MoveFault).
func OverFault(run *cli.App, fault func(phase string) error) *Mesh {
	run.MoveFault = fault

	return &area{App: run}
}

// SetMoveFault makes the area's moves die at the phase fault names.
func (a *area) SetMoveFault(fault func(phase string) error) { a.MoveFault = fault }

// The area's types.
type FileSig = fileSig
type CourierPass = courierPass
type CourierLoop = courierLoop
type NodeView = nodeView
type OrgShown = orgShown
type OrgShownCrew = orgShownCrew
type SpaceHome = spaceHome
type SpaceStatus = spaceStatus
type PlacementNote = placementNote
type PassOrg = passOrg

// Its constants.
const (
	SyncEvery     = syncEvery
	RemoteMax     = remoteMax
	RemoteTail    = remoteTail
	PushRetry     = pushRetry
	HopCallInWait = hopCallInWait
	StepTake      = stepTake
	PassSettle    = passSettle
)

// Its functions, and (pointers) the knobs the tests turn.
var (
	QueueGated         = queueGated
	PassRun            = passRun
	PassRenewer        = passRenewer
	PassExec           = &passExec
	ClipAnswer         = clipAnswer
	TaskCard           = taskCard
	HeardRoam          = heardRoam
	ReportInbox        = reportInbox
	ValidateReportPeer = validateReportPeer
	OrgLineAdmitted    = orgLineAdmitted
	RemoteRequests     = remoteRequests
	RequestTask        = requestTask
	OutcomeNow         = outcomeNow
	HeldRequest        = heldRequest
	StatSig            = statSig
	PushDue            = pushDue
	StuckItems         = stuckItems
	PushText           = pushText
	HopRepos           = hopRepos
	MoveBeatBudget     = &moveBeatBudget
	FreshBudget        = freshBudget
	NodeEvent          = nodeEvent
	PlacementNotes     = placementNotes
	RoamNotes          = roamNotes
	TellStore          = tellStore
	TwinRefusal        = twinRefusal
	KeyWord            = keyWord
	SeatFolderLines    = seatFolderLines
	SeatFolderNotes    = seatFolderNotes
	MoveGrace          = &moveGrace
	MovePollEvery      = &movePollEvery
	MoveLockWait       = &moveLockWait
)

// Its methods.
func (a *area) LocalRoleHop(call mesh.HopCall) ([]byte, error) { return a.localRoleHop(call) }

func (a *area) DispatchBeat(now time.Time) { a.dispatchBeat(now) }

func (a *area) CrewLinesFrom() mesh.CrewDeliver { return a.crewLinesFrom() }

func (a *area) RoamBeat() { a.roamBeat() }

func (a *area) Courier(ctx context.Context, poll time.Duration, maxLife time.Duration) error {
	return a.courier(ctx, poll, maxLife)
}

func (a *area) NewCourierLoop(path string, poll time.Duration, maxLife time.Duration) *courierLoop {
	return a.newCourierLoop(path, poll, maxLife)
}

func (a *area) LocalRoleMove(call mesh.MoveCall) ([]byte, error) { return a.localRoleMove(call) }

func (a *area) PlaceRole(cr *crew.Crew, role string, from string, node string, base string, after string, by string) (string, error) {
	return a.placeRole(cr, role, from, node, base, after, by)
}

func (a *area) LocalOrgPut(name string, payload []byte, by string) (mesh.OrgPutResult, error) {
	return a.localOrgPut(name, payload, by)
}

func (a *area) TwinBeat() { a.twinBeat() }

func (a *area) TwinPushRole(ctx context.Context, role string) error { return a.twinPushRole(ctx, role) }

func (a *area) LocalTwin(call mesh.TwinCall) (mesh.TwinResult, error) { return a.localTwin(call) }

func (a *area) CallsFor(peer string) func(context.Context, mesh.Transport) { return a.callsFor(peer) }

func (a *area) ReconcileMessages(s *shift.Shift) error { return a.reconcileMessages(s) }

func (a *area) PumpLocalReports() error { return a.pumpLocalReports() }

func (a *area) DeliverFrom() mesh.Deliver { return a.deliverFrom() }

func (a *area) FarCloseBeat() { a.farCloseBeat() }

func (a *area) FarCloseRecord(s *shift.Shift, id string, f task.FarClose, checked *ledger.Checked, ran error) {
	a.farCloseRecord(s, id, f, checked, ran)
}

func (a *area) TakeTaskClose(key string, from mesh.Address, id string, b mesh.CrewBody, sent time.Time) error {
	return a.takeTaskClose(key, from, id, b, sent)
}

func (a *area) MoveBeat() { a.moveBeat() }

func (a *area) CountMoveBeat(layout crew.Layout, role string, j move.Journal, cut bool) {
	a.countMoveBeat(layout, role, j, cut)
}

func (a *area) CountDriveBeat(layout crew.Layout, d move.Drive, step string, cut bool) []string {
	return a.countDriveBeat(layout, d, step, cut)
}

func (a *area) DriveOnce(ctx context.Context, me *mesh.Node, cr *crew.Crew, key string, d move.Drive) {
	a.driveOnce(ctx, me, cr, key, d)
}

func (a *area) LocalRoleTake(call mesh.MoveCall) ([]byte, error) { return a.localRoleTake(call) }

func (a *area) CertBeat(me *mesh.Node, now time.Time) { a.certBeat(me, now) }

func (a *area) TaskRequestBeat(now time.Time) { a.taskRequestBeat(now) }

func (a *area) TakeUpRequests(s *shift.Shift, store *remotereq.Store, pending []remotereq.Record) ([]string, error) {
	return a.takeUpRequests(s, store, pending)
}

func (a *area) RequestedTask(s *shift.Shift, r remotereq.Record, p mesh.TaskRequest) (task.Task, string) {
	return a.requestedTask(s, r, p)
}

func (a *area) CourierDeliver(base *shift.Shift, try func(role string) bool) (courierPass, error) {
	return a.courierDeliver(base, try)
}

func (a *area) CleanupTake(s *shift.Shift, m move.Taking) error { return a.cleanupTake(s, m) }
