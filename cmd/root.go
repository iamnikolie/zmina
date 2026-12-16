// Package cmd composes the zmina command line: the root, the areas of commands under internal/cli, the order of the
// beat, aliases and help groups (docs/cli-layers.md). It holds no logic of its own.
package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/meshing"
	"github.com/iamnikolie/zmina/internal/cli/messaging"
	"github.com/iamnikolie/zmina/internal/cli/running"
	"github.com/iamnikolie/zmina/internal/cli/shifting"
)

// version is stamped at link time (-X github.com/iamnikolie/zmina/cmd.version=…).
var version = "dev"

// app is one run of the command line as cmd composes it: the run (cli.App) the root and every area's commands share
// (docs/cli-layers.md).
type app struct{ *cli.App }

// wired is a's run with what cmd composes into it: the version, the areas' beats, checks, services and shift parts
// (composition), the order of the beat, and the seams one area reaches another through.
func (a *app) wired() *cli.App {
	a.Version, a.BeatOrder = version, beatOrder
	composition.Wire(a.App)

	if a.AnswerTurn == nil {
		a.AnswerTurn = running.AnswerTurn
	}

	if a.Rang == nil {
		a.Rang = messaging.Rang
	}

	meshing.Wire(a.App)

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
		a.AliasCommand("stop", "down", "--shift"),
		a.AliasCommand("start", "up", "--shift"),
		a.terminalAliases(),
		shifting.ExplainAlias(a.App, "explain"),
		shifting.ExplainAlias(a.App, "why"),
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
