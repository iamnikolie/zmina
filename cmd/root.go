// Package cmd implements the zmina command line.
package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/running"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/shift"
)

// version is stamped at link time (-X github.com/iamnikolie/zmina/cmd.version=…).
var version = "dev"

// app is one run of the command line as cmd's commands see it: the run (cli.App) and the seams of the areas that
// have not moved out of cmd yet (docs/cli-layers.md).
type app struct {
	*cli.App
	// cockpitPeers reads the mesh's other nodes for zmina ui (nil: the mesh's own; tests set a fake).
	cockpitPeers *board.PeerCache
	// uiLogins hands out one-time login codes for zmina ui (nil: none).
	uiLogins *uiLogins
	// uiSignin sends one-time sign-in codes through the owner's notifier for zmina ui (nil: none).
	uiSignin *uiSignin
	// uiSessions keeps the browsers signed in to zmina ui (nil: the file under ~/.zmina; tests set their own).
	uiSessions *uiSessions
	// uiDev is the folder zmina ui --dev serves the page's files from ("": the ones built in).
	uiDev string
	// uiVite is the Vite dev server zmina ui --vite takes the board page from ("": the page built in).
	uiVite string
	// moveFault is where a test makes a node's process die in the middle of a move: it names a phase and returns the error that ends the
	// step there (nil: never).
	moveFault func(phase string) error
}

// copy is a with a run of its own: a command that runs another one quietly changes the copy's writers, never a's.
func (a *app) copy() app {
	c := *a
	run := *a.App
	run.Compose, run.Root, run.Wire = nil, nil, nil // the copy is composed over itself (wired)
	c.App = &run

	return c
}

// wired is a's run with what cmd composes into each shift it builds: the version and Compose (composeShift).
func (a *app) wired() *cli.App {
	a.Version, a.Beats, a.Checks = version, areaBeats, areaChecks
	if a.AnswerTurn == nil {
		a.AnswerTurn = running.AnswerTurn
	}

	if a.Remote == nil {
		a.Remote = func(run *cli.App, cmd *cobra.Command, args []string, interactive bool) (bool, []string, error) {
			return (&app{App: run}).remote(cmd, args, interactive)
		}
	}
	if a.FarSend == nil {
		a.FarSend = func(run *cli.App, ref cli.FarRef, what, kind string, payload any, head string) error {
			return (&app{App: run}).farSend(ref, what, kind, payload, head)
		}
	}

	if a.SyncNode == nil {
		a.SyncNode = func(run *cli.App, ctx context.Context, me *mesh.Node, node string) error {
			return (&app{App: run}).waitRound(ctx, me, node)
		}
	}

	if a.HandAcross == nil {
		a.HandAcross = func(run *cli.App, ctx context.Context, x *cli.AcrossLine) { (&app{App: run}).handAcross(ctx, x) }
	}

	if a.Compose == nil {
		a.Compose = a.composeShift
	}

	if a.Root == nil {
		a.Root = func(run *cli.App) *cobra.Command { return newRoot(&app{App: run}) }
	}

	if a.Wire == nil {
		a.Wire = func(run *cli.App) { (&app{App: run}).wired() }
	}

	return a.App
}

// Wire composes run as cmd composes its own: the version, the areas' work for the beat and what each shift it builds
// gets. The areas' integration tests build their runs with it.
func Wire(run *cli.App) *cli.App { return (&app{App: run}).wired() }

// ForCrew is this run aimed at one crew file (cli.App.Aimed), as cmd's app.
func (a *app) ForCrew(path string) *app { return &app{App: a.Aimed(path)} }

// CrewApp resolves a page call's crew key to one of the crews found (cli.App.CrewRun), as cmd's app.
func (a *app) CrewApp(key string) (*app, error) {
	run, err := a.CrewRun(key)
	if err != nil {
		return nil, err
	}

	return &app{App: run}, nil
}

// NewShift, ReadState and WithState are the run's, over the wired run: every shift cmd builds is composed.
func (a *app) NewShift() (*shift.Shift, error) { return a.wired().NewShift() }

func (a *app) ReadState(fn func(s *shift.Shift) error) error { return a.wired().ReadState(fn) }

func (a *app) WithState(fn func(s *shift.Shift) error) error { return a.wired().WithState(fn) }

// composeShift gives a new shift what the areas still in cmd and the mesh own: its node, the messages it reconciles,
// the other crews, the scout's tasks, the machine's duties, the lines it admits.
func (a *app) composeShift(s *shift.Shift) {
	c := s.Crew

	if n, err := cli.OpenNode(); err == nil {
		s.Node = n.Name
	}

	s.ReconcileMessages = a.reconcileMessages
	s.OtherCrews = func() []string { return otherCrews(a.CrewKey(), mesh.Address{}) }
	s.ScoutTask = a.scoutTask

	// What the crews of this machine share (a clone, a login, the node's certificates) is put on the owner's todo by one of them.
	s.Duties = cli.MachineDuties{Crew: c, Now: s.Now, Log: s.LogEvent}

	// A crew over nodes asks the address book which other nodes lately told its roles up (the backstop against one role on two).
	if c.Spread() {
		s.PeerHeld = func() map[string][]string { return peersHeld(a.CrewKey(), time.Now()) }
	}

	// A line another crew's role wrote goes only while the two crews still stand in one organization.
	s.Admitted = orgLineAdmitted
}

// NewRoot builds the whole command tree writing to out and errw.
func NewRoot(out, errw io.Writer) *cobra.Command {
	return newRoot(&app{App: &cli.App{Out: out, Err: errw}})
}

// newRoot builds the command tree over an app (tests set its fakes).
func newRoot(a *app) *cobra.Command {
	a.wired()

	out, errw := a.Out, a.Err

	root := &cobra.Command{
		Use:   "zmina",
		Short: "The shift: long-lived Claude Code and Codex role sessions, kept up, with one dispatcher that never sleeps",
		Long: `zmina — the shift.

Each role in the crew file (designer, reviewer, a developer seat, ...) is a long-lived
Claude Code session, started in its own tmux session under a fixed name so other
sessions message it (SendMessage to zm-<role>) and it is open to Remote Control. One
role is the dispatcher: the ticker (every minute) keeps it up, starts the other
keep: always roles again, and types its health notes into the dispatcher.

  zmina init                 write ~/.zmina/crew.yaml
  zmina up designer          start a role        zmina down designer
  zmina ls                   who is up, idle, busy
  zmina attach designer      look at it in this terminal
  zmina ticker install       the ticker (launchd on macOS, systemd on Linux)
  zmina doctor               check the setup

Run 'zmina skill' for the agent reference: its topics; 'zmina skill <topic>' for one, 'zmina skill for-the-dispatcher' for the dispatcher's.`,
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: false,
	}

	root.SetOut(out)
	root.SetErr(errw)
	cli.Bind(root, a.App)
	root.CompletionOptions.HiddenDefaultCmd = true

	a.addTopCommands(root)
	// The old names kept for commands that moved or were renamed: each runs the new command.
	root.AddCommand(
		a.AliasCommand("note", "send", cli.DispatcherWord, "--when-idle", "--signal"),
		a.InboxAliases(),
		a.AliasCommand("stop", "down", "--shift"),
		a.AliasCommand("start", "up", "--shift"),
		a.queueAliases(),
		a.messageAliases(),
		a.terminalAliases(),
		a.AliasCommand("pending", "lines", "unacked"),
		a.explainAlias("explain"),
		a.explainAlias("why"),
	)
	root.AddCommand(a.sysCommands()...)
	// Before the moved names, which find the command they run on root as it is then.
	a.addAreaChildren(root)
	root.AddCommand(movedCommands(a)...)
	groupRest(root)
	cli.RefuseStrayWords(root)
	// A line cobra refuses (a flag the command has not, words it does not take) says how the command is used (usage_errors.go).
	root.SetFlagErrorFunc(cli.FlagRefusal)
	cli.WrapArgErrors(root)
	a.ownerHelp(root)

	return root
}

// ownerCommands are the owner's commands, picked by what he does, in the order zmina --help lists them; the rest are in zmina
// help all. Specialized reports and acceptance workflows stay in the owner group of help all.
var ownerCommands = []string{"ls", "attach", "peek", "send", "todo", "decisions", "later", "remind", "show", "log", "doc", "ui", "usage", "limits",
	"up", "down"}

func init() { register(groupSetup, (*app).versionCommand) }

func (a *app) versionCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the zmina version",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Fprintf(a.Out, "zmina version %s\n", version)

			return nil
		},
	}
}

// Execute runs the command line.
func Execute() {
	a := &app{App: &cli.App{Out: os.Stdout, Err: os.Stderr}}

	// A panic is recorded in the crew's log (panicked), then goes on as it would: its stack on stderr, exit 2.
	defer func() {
		if v := recover(); v != nil {
			a.Panicked(v)
			panic(v)
		}
	}()

	if err := runLine(newRoot(a), os.Args[1:]); err != nil {
		var ee *cli.ExitError
		if errors.As(err, &ee) {
			os.Exit(ee.Code)
		}

		os.Exit(1)
	}
}

// runLine runs args on root, a line that starts with a name as the command it names in that crew (byName).
func runLine(root *cobra.Command, args []string) error {
	line, err := byName(root, args)
	if err != nil {
		root.PrintErrln("Error:", err.Error())

		if unknown := (*unknownCommand)(nil); errors.As(err, &unknown) {
			root.PrintErrf("Run '%v --help' for usage.\n", root.CommandPath())
		}

		return err
	}

	root.SetArgs(line)

	return root.Execute()
}
