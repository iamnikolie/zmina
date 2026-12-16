package cli

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/criteria"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/shift"
)

// App is one run of the command line: where it writes and which crew file it reads. Every command is built on one,
// so tests run commands side by side without shared flags. An area wraps it in a type of its own
// (struct{ *App }) to hang its commands on; the same pointer is the run's in every area.
type App struct {
	Out, Err io.Writer
	// Config and CrewFile are the --config and --crew flags: which crew file the run reads.
	Config   string
	CrewFile string
	// Verb is the command that runs, without its arguments (tick, task set): the state lock's holder record and
	// events name it.
	Verb string
	// Hook is that the command running is one a role's hooks or its bridge run: it says nothing of a crew's files on
	// the error stream.
	Hook bool
	// Spawn starts a detached zmina with these arguments (nil: a detached process; tests set a fake).
	Spawn func(args []string) error
	// Parent reads a process's parent pid (nil: the process table; tests set a fake).
	Parent func(pid int) (int, error)
	// CrewOnce is a crew the beat loaded to read the limits by: the next shift is built over it instead of parsing
	// the crew file again.
	CrewOnce *crew.Crew
	// ShiftSeams replaces what a new shift talks to (its tmux, session registry, inbox socket) once it is built
	// (nil: the real ones; tests set fakes).
	ShiftSeams func(s *shift.Shift)
	// Version is the zmina version a new shift records (cmd's, stamped at link time).
	Version string
	// PushTransport reaches the node a crew file is pushed to, or a move is made to (nil: mesh.Exec, the address book's ssh or command;
	// tests set pipes).
	PushTransport mesh.Transport
	// MoveFault is where a test makes a node's process die in the middle of a move: it names a phase and returns the
	// error that ends the step there (nil: none).
	MoveFault func(phase string) error
	// Compose gives a new shift what the layers above the run own: its node, the messages it reconciles, the other
	// crews of the organization, the scout's tasks, the machine's duties, the lines it admits (nil: none; cmd sets
	// it for every run it builds).
	Compose func(s *shift.Shift)
	// Root builds the whole command tree over a run, and Wire composes a run as cmd composes its own (its version,
	// Compose, Root, Wire): for a command that runs other command lines in this process, as zmina sim does (nil:
	// none; cmd sets them for every run it builds).
	Root func(run *App) *cobra.Command
	// Beats are the areas' work for the ticker's beat by name (Registry.AddBeat), set by cmd.
	Beats map[string]func(a *App, now time.Time)
	// BeatOrder is the order the ticker's beat runs the areas' work in, after the roles' own (zmina tick), set by cmd.
	BeatOrder []BeatStep
	// Rang does what one rung alarm of the beat left (its notify command, its tells): a line for the log and how it
	// ended (set by cmd).
	Rang func(a *App, r shift.Rung) (string, error)
	// The merge loop's seams.
	// LoopSpawn starts a pass of the merge loop, LoopNew builds one (nil: zmina _loop in a session of its own, the loop of this
	// machine; tests set fakes).
	LoopSpawn func(c *crew.Crew) error
	LoopNew   func(c *crew.Crew) *loop.Loop

	// The rules' seams: tests set fakes.
	// RuleEnvFor is git and make as the rules' facts are gathered with (nil: this machine's, as the merge loop's; tests set a fake).
	RuleEnvFor func(c *crew.Crew) loop.Env
	// RuleHost is the host the seat rule reads memory of (nil: this machine; tests set a fake).
	RuleHost *rulework.RuleHost
	// RuleFault is where a test makes a rule's take stop between its intent and its end: it names the step (before: the intent
	// kept, the effect not begun; effect: the effect done, its record not) and returns the error that ends the take there.
	RuleFault func(step string) error
	// Checker runs the checker of zmina criteria check (nil: criteria.Exec, the model's CLI; tests set a fake that spends nothing).
	Checker criteria.Runner

	// Remote runs a command on the crew an address at the head of args names (zmina work ls <node>/<crew>): on this node
	// it aims the run there and returns false, on another it runs the far zmina and returns true. Set by cmd (the mesh's
	// addresses); nil: no address is read.
	Remote func(a *App, cmd *cobra.Command, args []string, interactive bool) (bool, []string, error)

	// AnswerTurn answers the question on a role's screen in text (via: a plugin in the owner's voice, "": the owner). Set by
	// cmd from the runtime area.
	AnswerTurn func(a *App, s *shift.Shift, via, dialog, role, text string) error

	// FarSend sends a line about a far id to the node it is kept on, through the crew lines (set by cmd from the mesh).
	FarSend func(a *App, ref FarRef, what, kind string, payload any, head string) error

	// SyncNode is one round of the mesh's sync with a node, as task wait takes it to bring a far task's news (set by cmd
	// from the mesh).
	SyncNode func(a *App, ctx context.Context, me *mesh.Node, node string) error

	// HandAcross hands a line for another crew to the mesh once the crew lock is let go (set by cmd from the mesh).
	HandAcross func(a *App, ctx context.Context, x *AcrossLine)

	// TellCrew queues a line for the dispatcher of the crew at the address to, as zmina tell does, and says what became of
	// it (set by cmd from the mesh; an alarm's tell: rings it).
	TellCrew func(a *App, to, line string) (string, error)

	// Clock is the time a command that waits tells and spends (nil: the real one; tests set a fake that waits for nothing).
	Clock *PollClock

	// Local are this machine's own terminals, chat and page services, as the mesh serves them (set by cmd from the
	// cockpit).
	Local func(a *App) *mesh.TerminalServices

	// Checks are the areas' doctor checks by name (Registry.AddCheck), set by cmd.
	Checks map[string]func(a *App, c *crew.Crew, st *shift.State, add Add)
	Wire   func(run *App)
}

// Beat runs the areas' work for the ticker's beat registered under name. A name no area of this run registered is
// skipped: a root of one area's commands (its tests) has no other area's work. cmd's tests check that every name
// called is registered in the whole composition.
func (a *App) Beat(name string, now time.Time) {
	if run, ok := a.Beats[name]; ok {
		run(a, now)
	}
}

// Check runs the doctor check an area registered under name; one no area of this run registered is skipped, as in
// Beat.
func (a *App) Check(name string, c *crew.Crew, st *shift.State, add Add) {
	if run, ok := a.Checks[name]; ok {
		run(a, c, st, add)
	}
}

// Copy is a with a run of its own, composed over itself: a command that runs another one quietly changes the copy's
// writers, never a's.
func (a *App) Copy() *App {
	run := *a
	run.Compose, run.Root, run.Wire = nil, nil, nil

	if a.Wire != nil {
		a.Wire(&run)
	}

	return &run
}

// Tell is App.TellCrew over this run; with none set (a run cmd did not compose) the line is refused.
func (a *App) Tell(to, line string) (string, error) {
	if a.TellCrew == nil {
		return "", errors.New("no mesh here to tell " + to + " through")
	}

	return a.TellCrew(a, to, line)
}

// RunRemote is App.Remote over this run; with none set, args go on here as they are.
func (a *App) RunRemote(cmd *cobra.Command, args []string, interactive bool) (bool, []string, error) {
	if a.Remote == nil {
		return false, args, nil
	}

	return a.Remote(a, cmd, args, interactive)
}
