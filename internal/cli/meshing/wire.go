package meshing

import (
	"context"
	"io"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/peercli"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/spf13/cobra"
)

// The mesh's work for the beat, each run in the order the beat gives (zmina tick), and its doctor check and old names.
func init() {
	beat := func(name string, f func(a *area, now time.Time)) {
		commands.AddBeat(name, func(a *cli.App, now time.Time) { f(&area{App: a}, now) })
	}

	beat("mesh", func(a *area, _ time.Time) { a.meshTick() })
	beat("roam", func(a *area, _ time.Time) { a.roamBeat() })
	beat("space", func(a *area, _ time.Time) { a.spaceTick() })
	beat("task-request", (*area).taskRequestBeat)
	beat("move", func(a *area, _ time.Time) { a.moveBeat() })
	beat("hop", func(a *area, _ time.Time) { a.hopBeat() })
	beat("twin", func(a *area, _ time.Time) { a.twinBeat() })
	beat("push", (*area).pushTick)
	beat("far-close", func(a *area, _ time.Time) { a.farCloseBeat() })
	beat("dispatch", (*area).dispatchBeat)

	commands.AddCheck("placement", func(a *cli.App, c *crew.Crew, st *shift.State, add cli.Add) {
		(&area{App: a}).checkPlacement(c, st, add)
	})

	commands.Add(cli.GroupSetup, build((*area).messageAliases))
}

// Wire sets on run the seams the other areas reach the mesh through, those not set yet: a command run on the crew an
// address names, a far lead's line, a sync with a node, a line handed across, a crew told.
func Wire(run *cli.App) {
	if run.Remote == nil {
		run.Remote = func(a *cli.App, cmd *cobra.Command, args []string, interactive bool) (bool, []string, error) {
			return (&area{App: a}).remote(cmd, args, interactive)
		}
	}

	if run.FarSend == nil {
		run.FarSend = func(a *cli.App, ref peercli.FarRef, what, kind string, payload any, head string) error {
			return (&area{App: a}).farSend(ref, what, kind, payload, head)
		}
	}

	if run.SyncNode == nil {
		run.SyncNode = func(a *cli.App, ctx context.Context, me *mesh.Node, node string) error {
			return (&area{App: a}).waitRound(ctx, me, node)
		}
	}

	if run.HandAcross == nil {
		run.HandAcross = func(a *cli.App, ctx context.Context, x *peercli.AcrossLine) { (&area{App: a}).handAcross(ctx, x) }
	}

	if run.TellCrew == nil {
		run.TellCrew = func(a *cli.App, to, line string) (string, error) { return (&area{App: a}).tellAlarm(to, line) }
	}
}

// What the mesh gives a shift built over a run: the messages it reconciles and the lines of other crews it admits;
// and what this node answers for the mesh: a role's move, take and hop, the organization's file, the shared space, a
// twin, and the live calls kept for a peer.
func init() {
	commands.AddCompose(func(run *cli.App, s *shift.Shift) {
		s.ReconcileMessages = (&area{App: run}).reconcileMessages
		s.Admitted = orgLineAdmitted
	})

	commands.AddServices(func(run *cli.App, svc *mesh.TerminalServices) {
		a := &area{App: run}
		svc.RoleMove, svc.RoleTake, svc.OrgPut = a.localRoleMove, a.localRoleTake, a.localOrgPut
		svc.Space, svc.RoleHop, svc.Twin, svc.CallsFor = spaceHome{}, a.localRoleHop, a.localTwin, a.callsFor
	})
}

// answerServices are what this node answers on the live calls a peer keeps for it, while it calls in for its sync
// (mesh.Node.Answer): what zmina node serve answers, for a node that no peer can dial (no address).
func (a *area) answerServices() *mesh.TerminalServices { return a.quiet(io.Discard).services() }

// quiet is a run of its own over this one's composition, writing nothing out and its errors to errw.
func (a *area) quiet(errw io.Writer) *area {
	run := &cli.App{Out: io.Discard, Err: errw, Wire: a.Wire, Local: a.Local, MoveFault: a.MoveFault}
	if a.Wire != nil {
		a.Wire(run)
	}

	return &area{App: run}
}

// services are what this node answers for its terminals and the mesh over this run (App.Local, as cmd composes it:
// the cockpit's, the crew file's put and the mesh's own).
func (a *area) services() *mesh.TerminalServices {
	if a.Local == nil {
		return &mesh.TerminalServices{}
	}

	return a.Local(a.App)
}

// crewArea is the area aimed at one of this node's crews by its key (cli.App.CrewRun), with the same move fault.
func (a *area) crewArea(key string) (*area, error) {
	run, err := a.CrewRun(key)
	if err != nil {
		return nil, err
	}

	run.MoveFault = a.MoveFault

	return &area{App: run}, nil
}
