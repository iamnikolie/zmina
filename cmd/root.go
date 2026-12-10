// Package cmd implements the zmina command line.
package cmd

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/antigravity"
	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/codex"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/criteria"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/inbox"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/peer"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/screenrules"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/workops"
)

// version is stamped at link time (-X github.com/iamnikolie/zmina/cmd.version=…).
var version = "dev"

// app is one run of the command line: where it writes and which crew file it reads. Every command is built on one,
// so tests run commands side by side without shared flags.
type app struct {
	out, err io.Writer
	config   string
	crew     string
	// verb is the command that runs, without its arguments (tick, task set): the state lock's holder record and
	// events name it.
	verb string
	// hook is that the command running is one a role's hooks or its bridge run (isHookRun): it says nothing of a crew's files on the
	// error stream.
	hook bool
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
	// spawn starts a detached zmina with these arguments (nil: spawnDetached; tests set a fake).
	spawn func(args []string) error
	// loopSpawn starts a pass of the merge loop, loopNew builds one (nil: zmina _loop in a session of its own, the loop of this
	// machine; tests set fakes).
	loopSpawn func(c *crew.Crew) error
	loopNew   func(c *crew.Crew) *loop.Loop
	// ruleEnvFor is git and make as the rules' facts are gathered with (nil: this machine's, as the merge loop's; tests set a fake).
	ruleEnvFor func(c *crew.Crew) loop.Env
	// ruleHost is the host the seat rule reads memory of (nil: this machine; tests set a fake).
	ruleHost *rulework.RuleHost
	// parent reads a process's parent pid (nil: procParent; tests set a fake).
	parent func(pid int) (int, error)
	// crewOnce is a crew the beat loaded to read the limits by: the next shift is built over it instead of parsing the crew file again (takeCrew).
	crewOnce *crew.Crew
	// shiftSeams replaces what a new shift talks to (its tmux, session registry, inbox socket) once it is built
	// (nil: the real ones; tests set fakes).
	shiftSeams func(s *shift.Shift)
	// pushTransport reaches the node a crew file is pushed to, or a move is made to (nil: mesh.Exec, the address book's ssh or command;
	// tests set pipes).
	pushTransport mesh.Transport
	// moveFault is where a test makes a node's process die in the middle of a move: it names a phase and returns the error that ends the
	// step there (nil: never).
	moveFault func(phase string) error
	// ruleFault is where a test makes a rule's take stop between its intent and its end: it names the step (before: the intent
	// kept, the effect not begun; effect: the effect done, its record not) and returns the error that ends the take there.
	ruleFault func(step string) error
	// checker runs the checker of zmina criteria check (nil: criteria.Exec, the model's CLI; tests set a fake that spends nothing).
	checker criteria.Runner
}

// NewRoot builds the whole command tree writing to out and errw.
func NewRoot(out, errw io.Writer) *cobra.Command { return newRoot(&app{out: out, err: errw}) }

// newRoot builds the command tree over an app (tests set its fakes).
func newRoot(a *app) *cobra.Command {
	out, errw := a.out, a.err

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

Run 'zmina skill' for the agent reference: its topics and the dispatcher's part; 'zmina skill <topic>' for one.`,
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: false,
	}

	root.SetOut(out)
	root.SetErr(errw)
	root.PersistentPreRun = func(cmd *cobra.Command, args []string) {
		a.verb = strings.TrimPrefix(cmd.CommandPath(), cmd.Root().Name()+" ")
		a.hook = isHookRun(cmd)
	}
	root.PersistentFlags().StringVar(&a.config, "config", "", "crew config to use (subdirectory of ~/.zmina/)")
	root.PersistentFlags().StringVar(&a.crew, "crew", "", "crew file (default $ZMINA_CREW or ~/.zmina/crew.yaml)")
	root.MarkFlagsMutuallyExclusive("config", "crew")
	// --config still picks a crew; the way in by an organization's or a crew's name takes its place in the help.
	_ = root.PersistentFlags().MarkHidden("config")
	root.CompletionOptions.HiddenDefaultCmd = true

	root.AddCommand(a.roleCommands()...)
	root.AddCommand(a.showCommand(), a.lessonCommand(), a.taskCommand(), a.workCommand(), a.todoCommand(), a.laterCommand(), a.remindCommand(), a.sleepCommand(), a.seatCommand(), a.logCommand(), a.aliasCommand("note", "send", dispatcherWord, "--when-idle", "--signal"), a.inboxAliases(), a.watchCommand(),
		a.aliasCommand("stop", "down", "--shift"), a.aliasCommand("start", "up", "--shift"), a.linesCommand(), a.queueAliases(), a.tickerCommand(),
		a.launchdCommand(), a.doctorCommand(), a.usageCommand(), a.limitsCommand(), a.routeCommand(), a.skillCommand(), a.versionCommand(), a.uiCommand(),
		a.messageAliases(), a.reportCommand(), a.nodeCommand(), a.tellCommand(), a.codexCommand(), a.antigravityCommand(), a.antigravityHookCommand(), a.passCommand(), a.terminalAliases(),
		a.ackCommand(), a.aliasCommand("pending", "lines", "unacked"), a.turnEndCommand(), a.permissionRequestCommand(), a.seatScreenCommand(), a.stopFailureCommand(), a.limitsTapCommand(), a.readCommand(), a.grepCommand(), a.readGuardCommand(), a.contextCheckCommand(),
		a.courierCommand(), a.loopCommand(), a.rulesCommand(), a.worktreeSweepCommand(), a.rulesGroup(), a.explainAlias("explain"), a.explainAlias("why"), a.pluginCommand(), a.chooseCommand(), a.docCommand(), a.orgCommand(), a.learnCommand(), a.memoryCommand(), a.plainCommand(), a.flowCommand())
	root.AddCommand(a.crewCommand(), a.kitCommand(), a.criteriaCommand())
	root.AddCommand(a.sysCommands()...)
	root.AddCommand(movedCommands(a)...)
	groupCommands(root)
	refuseStrayWords(root)
	a.ownerHelp(root)

	return root
}

// ownerCommands are the owner's commands, picked by what he does, in the order zmina --help lists them; the rest are in zmina
// help all.
var ownerCommands = []string{"ls", "attach", "peek", "send", "todo", "later", "remind", "show", "log", "doc", "ui", "usage", "limits",
	"up", "down"}

// commandGroups sorts zmina help all by who types a command: the owner, the dispatcher, the roles' plumbing, setup.
var commandGroups = []struct {
	id, title string
	names     []string
}{
	// learn and flow are the owner's too, read now and then: in his group of help all, not on his short page.
	{"owner", "For the owner: what waits, who works, what it costs:", append(slices.Clone(ownerCommands), "learn", "flow")},
	{"dispatcher", "For the dispatcher: tasks, seats, lines:", []string{"task", "route", "restart",
		"seat", "lines"}},
	{"plumbing", "Plumbing (roles, hooks and the ticker run these):", []string{"ack",
		"keys", "read", "grep", "watch", "lesson"}},
	{"setup", "Setup:", []string{"init", "doctor", "kit", "ticker", "plugin", "node", "skill", "version"}},
}

// groupCommands puts every top-level command in its help group; one in none is listed under Setup.
func groupCommands(root *cobra.Command) {
	group := map[string]string{}

	for _, g := range commandGroups {
		root.AddGroup(&cobra.Group{ID: g.id, Title: g.title})

		for _, n := range g.names {
			group[n] = g.id
		}
	}

	for _, c := range root.Commands() {
		if id, ok := group[c.Name()]; ok {
			c.GroupID = id
		} else {
			c.GroupID = "setup"
		}
	}

	root.SetHelpCommandGroupID("setup")
	root.SetCompletionCommandGroupID("setup")
}

func (a *app) versionCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the zmina version",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Fprintf(a.out, "zmina version %s\n", version)

			return nil
		},
	}
}

// exitError ends the command with its own exit code (cobra prints the message).
type exitError struct {
	code int
	msg  string
}

func (e *exitError) Error() string { return e.msg }

// Execute runs the command line.
func Execute() {
	a := &app{out: os.Stdout, err: os.Stderr}

	// A panic is recorded in the crew's log (panicked), then goes on as it would: its stack on stderr, exit 2.
	defer func() {
		if v := recover(); v != nil {
			a.panicked(v)
			panic(v)
		}
	}()

	if err := runLine(newRoot(a), os.Args[1:]); err != nil {
		var ee *exitError
		if errors.As(err, &ee) {
			os.Exit(ee.code)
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

func (a *app) crewPath() string {
	if a.crew != "" {
		return crew.ExpandHome(a.crew)
	}

	if a.config != "" {
		return crew.ConfigPath(a.config)
	}

	return crew.DefaultPath()
}

// loadCrew reads the crew file and prints its warnings.
func (a *app) loadCrew() (*crew.Crew, error) {
	c, err := crew.Load(a.crewPath())
	if err != nil {
		var none *crew.NoFileError
		if errors.As(err, &none) {
			return nil, noCrewFile(none)
		}

		return nil, err
	}

	raw, readErr := os.ReadFile(c.Path)
	for _, w := range c.Warnings {
		if readErr == nil && strings.Contains(w, "unknown key") && !firstNoiseNotice(c.StateDir(), "crew-warnings", string(raw)+"\x00"+w) {
			continue
		}
		fmt.Fprintln(a.err, "zmina: warning:", w)
	}

	// An edit made outside zmina is kept in the crew file's history on the first command that sees it.
	if readErr == nil {
		_ = noticeCrewFile(c.Path, raw)
	}

	return c, nil
}

// sourceOf reads how a crew's file and folders stand in git (crew.ReadCrewSource); the package's tests set it nil, so their crew files in temp
// dirs start as they always did, and the tests of the gate set it back.
var sourceOf = crew.ReadCrewSource

// takeCrew is loadCrew, except that a crew the beat loaded to read the limits by (limitsSnapshot) is used once: the crew file is parsed once a
// beat for that, not twice.
func (a *app) takeCrew() (*crew.Crew, error) {
	if c := a.crewOnce; c != nil {
		a.crewOnce = nil

		return c, nil
	}

	return a.loadCrew()
}

// newShift builds the shift over the crew file, with a fresh state that is not saved. tmux is found on first use,
// so commands that never touch it (tasks, log, seat) work without it.
func (a *app) newShift() (*shift.Shift, error) {
	c, err := a.takeCrew()
	if err != nil {
		return nil, err
	}

	node := ""
	if n, err := openNode(); err == nil {
		node = n.Name
	}

	// The crew's own screen rules, when it has any, are this shift's and no other's: a file that does not read is ignored (zmina
	// doctor says why) and the embedded rules stay in force.
	rules, overrides := screenrules.LoadOverrides(screenrules.Default(), c.Layout().ScreenRules())
	a.tellRefusedScreenRules(c, overrides)

	s := &shift.Shift{
		Rules:             rules,
		Node:              node,
		ReconcileMessages: a.reconcileMessages,
		Crew:              c,
		Tmux:              &lazyTmux{socket: c.Socket(), drop: c.DropEnv, owner: tmux.OwnerTag(c.Path)},
		Reg:               &registry.Registry{Namespace: c.Namespace},
		Peer:              peer.Inbox{},
		CodexInbox:        codex.Inbox{},
		AntigravityInbox:  antigravity.Inbox{},
		Self:              self(),
		Version:           version,
		ProcArgs:          procArgs,
		Parent:            a.parentOf(),
		Procs:             procList,
		Cwds:              procCwds,
		State:             shift.NewState(),
		Tasks:             taskStore(c),
		Later:             laterStore(c),
		Alarms:            alarmStore(c),
		Asks:              askStore(c),
		Inbox:             &inbox.Store{Dir: c.Layout().Inbox()},
		Events:            eventLog(c),
		Now:               time.Now,
		Path:              os.Getenv("PATH"),
		By:                c.Canonical(by()),
		Entered:           a.entered(),
		Warn:              func(err error) { fmt.Fprintln(a.err, "zmina: warning:", err) },
		OtherCrews:        func() []string { return otherCrews(a.crewKey(), mesh.Address{}) },
		HasTranscript:     hasTranscript,
	}
	s.ScoutTask = a.scoutTask

	// A crew starts only from a crew file committed in git as it is; the shift reads the source once, when it first needs it.
	if sourceOf != nil {
		s.SourceOf = func() crew.Source { return sourceOf(c) }
	}

	// A crew over nodes asks the address book which other nodes lately told its roles up (the backstop against one role on two).
	if c.Spread() {
		s.PeerHeld = func() map[string][]string { return peersHeld(a.crewKey(), time.Now()) }
	}

	// A line another crew's role wrote goes only while the two crews still stand in one organization.
	s.Admitted = orgLineAdmitted

	if a.shiftSeams != nil {
		a.shiftSeams(s)
	}

	return s, nil
}

// readState runs fn on the shift with the saved state, read without the lock (so a look never waits for a down)
// and not written back.
func (a *app) readState(fn func(s *shift.Shift) error) error {
	s, err := a.newShift()
	if err != nil {
		return err
	}

	st, err := shift.Read(s.Crew.StateDir())
	if errors.Is(err, shift.ErrStateFuture) {
		// A newer zmina wrote it and reads it fine: an empty state shown in its place would pass for the real one.
		return err
	}

	if err != nil {
		// A look still works on an empty state; the writing commands refuse until it is recovered.
		fmt.Fprintln(a.err, "zmina: warning:", err)
	}

	s.State = st
	s.State.FoldWas(s.Crew.Was())
	a.actAs(s)

	return codexThreadHint(s, fn(s))
}

// withState runs fn on the shift under the state lock and saves the state after. A save that fails fails the
// command, whatever fn returned: what fn did is not recorded.
func (a *app) withState(fn func(s *shift.Shift) error) error {
	s, err := a.newShift()
	if err != nil {
		return err
	}

	l, err := shift.LockAs(s.Crew.StateDir(), shift.LockOpts{Verb: a.verb, Log: s.LogEvent})
	if err != nil {
		return err
	}

	// A command that panics lets the lock go as a process that dies does, and saves nothing: the process ends anyway,
	// and zmina sim, which runs commands in one process and kills its ticker so, takes the lock again after it.
	defer func() {
		if r := recover(); r != nil {
			l.Release()
			panic(r)
		}
	}()

	s.State = l.State
	// What the state, the queues and the rotations keep under a role's old name (was:) is the role's, saved so with this command.
	s.FoldWas()
	a.actAs(s)
	s.Flush = l.Flush
	s.Mark = l.Mark
	s.CommittedMessageStages = map[string]map[string]time.Time{}
	for key, stages := range s.State.MessageStages {
		copy := map[string]time.Time{}
		for stage, at := range stages {
			copy[stage] = at
		}
		s.CommittedMessageStages[key] = copy
	}
	// A role missing from the crew file keeps its state here: the ticker drops it only after it stays missing
	// (Shift.pruneAbsent), so a crew file broken for a moment loses no queue or resume id.
	s.PruneWatches()

	// A command that failed leaves the state as it was (what it typed or started is already saved by the flush after
	// it); one that failed after doing part of its work says so with shift.Partial, and that part is saved.
	ferr := codexThreadHint(s, fn(s))
	if ferr != nil && !errors.Is(ferr, shift.ErrPartial) {
		l.Release()

		return ferr
	}

	// The delivery cards follow the state. They are written with each flush the command made inside (Shift.flush), and
	// here, with the final save, under the lock it still holds; a command that failed leaves what it did after its last
	// flush unwritten in both. The delivery passes (deliver, deliverInbox, Tick, TurnEnd) also write what they did when
	// they end, a line typed or posted having happened whether the state could be saved or not.
	s.FlushCards()

	if err := l.Save(); err != nil {
		return errors.Join(ferr, fmt.Errorf("not saved: %w", err))
	}

	return ferr
}

// holdYield is how long holdState leaves the lock free after it lets it go: longer than a waiting command's poll of the
// lock (100ms), so a caller that takes it again and again (a collection, once for each task) lets every one waiting in.
var holdYield = 150 * time.Millisecond

// holdState runs fn under the state lock and lets it go, saving nothing: for a command that runs without the lock (see
// readState) and takes it only for a moment at a time, for what must not cross another command (ledger.Ledger.Hold).
func (a *app) holdState(s *shift.Shift) func(fn func() error) error {
	return func(fn func() error) error {
		l, err := shift.LockAs(s.Crew.StateDir(), shift.LockOpts{Verb: a.verb, Log: s.LogEvent})
		if err != nil {
			return err
		}

		err = fn()

		l.Release()
		time.Sleep(holdYield)

		return err
	}
}

// ledger is the crew's task ledger over git.
func (a *app) ledger(s *shift.Shift) *ledger.Ledger {
	return &ledger.Ledger{
		Store:     taskStore(s.Crew),
		Trees:     ledger.Git{},
		Dir:       s.Crew.Dir,
		Worktrees: s.Crew.Layout().Worktrees(),
		Crew:      s.Crew.Name,
		Node:      s.Crew.Here,
		Now:       s.Now,
		Log:       s.Log,
		// A check does not run as a child of the session or terminal this runs in, and a zmina it starts acts for no one.
		DoneCheck:  s.Crew.DoneCheck,
		Dispatcher: s.Crew.Dispatcher,
		Env:        tmux.CleanEnv(os.Environ(), s.Crew.DropEnv),
		InCheck:    os.Getenv(donecheck.InCheckEnv) != "",
		Later:      laterStore(s.Crew),
		AutoReview: s.Crew.AutoReviewRounds(),

		AutoReviewVerify: s.Crew.AutoReviewVerify(),
		ReviewRounds:     func(t task.Task, crew int) int { return workops.Rounds(s.Crew, t, crew) },
		Lead:             s.Crew.LeadOf,
	}
}

func taskStore(c *crew.Crew) *task.Store {
	return &task.Store{Dir: c.Layout().Tasks(), Rename: c.Canonical}
}

func eventLog(c *crew.Crew) *events.Log {
	return &events.Log{Path: c.Layout().Events()}
}

// actorOver is actor for a command still being set up over the crew c it has loaded (a shift is being built, so the state is not
// read yet): the shift actor's state read builds is built over c, so the crew file is not parsed again and its warnings are not said twice.
func (a *app) actorOver(c *crew.Crew) string {
	a.crewOnce = c
	defer func() { a.crewOnce = nil }()

	return a.actor()
}

// entered names the session this command runs in when it is one of another crew, working this crew's files by hand (--crew,
// --config): its role and crew, "dispatcher of crew default", or "a session of crew default" with no role. A session of a
// crew is one zmina started, which has the crew's file in $ZMINA_CREW; a tool of a seat on the shared Codex daemon has neither
// variable, and is told by its thread (codexSeatElsewhere). A terminal with none of them (the owner's own) names nothing, nor
// does a session working its own crew.
func (a *app) entered() string {
	home := os.Getenv("ZMINA_CREW")
	if home == "" {
		if os.Getenv("ZMINA_ROLE") != "" {
			return ""
		}

		return a.codexSeatElsewhere(os.Getenv("CODEX_THREAD_ID"))
	}

	if samePath(crew.ExpandHome(home), a.crewPath()) {
		return ""
	}

	key := crewKeyAt(crew.ExpandHome(home))
	if role := os.Getenv("ZMINA_ROLE"); role != "" {
		return role + " of crew " + key
	}

	return "a session of crew " + key
}

// codexSeatElsewhere names the seat of another crew a tool runs for when thread is the live conversation of a seat on the shared Codex
// daemon, "" when it is no other crew's. Such a tool runs in the daemon's process, with no $ZMINA_CREW and no $ZMINA_ROLE, so only its
// thread says whose it is. Every seat that runs it is counted, each on its own (shift.SharedSeatsOfSession), in one crew and across
// crews. The crew being worked is asked first: a thread that one of its own seats runs, or several, is that crew's own, and enters
// nothing, whatever another crew's record says of it. Then every other crew of this node is asked, all of them before any is named:
// exactly one seat in all gives "dev of crew default"; two or more, in one crew or in several, are said as such, "a seat of another
// crew, not told apart (dev of crew default or review of crew default)", never one of them as if it were sure, and still marked, so an
// agent's entry never passes for the owner's. A thread no crew's seat runs (the owner's own Codex) is nobody's, and enters as the
// owner's hand did before. Each crew is read by sharedSeatsAt, which writes nothing; a crew that cannot be read is taken to claim
// nothing.
func (a *app) codexSeatElsewhere(thread string) string {
	if thread == "" {
		return ""
	}

	own := a.crewPath()
	if len(a.sharedSeatsAt(own, thread)) > 0 {
		return ""
	}

	var claims []string

	for _, c := range uiCrews("") {
		if samePath(c.Path, own) {
			continue
		}

		for _, seat := range a.sharedSeatsAt(c.Path, thread) {
			claims = append(claims, seat+" of crew "+c.Key)
		}
	}

	switch len(claims) {
	case 0:
		return ""
	case 1:
		return claims[0]
	default:
		return "a seat of another crew, not told apart (" + strings.Join(claims, " or ") + ")"
	}
}

// sharedSeatsAt is every seat on the shared Codex daemon of the crew whose file is at path that runs thread as its live conversation
// (shift.SharedSeatsOfSession): none for a crew whose file or state cannot be read. It is a look and nothing else: the crew file and
// the state are read as they are, never through loadCrew, readState or newShift (no crew-file history, no event, no notice of a
// warning, no lock, no save), and what tells a live seat (its pane and the Codex registry) is only read.
func (a *app) sharedSeatsAt(path, thread string) []string {
	c, err := crew.Load(path)
	if err != nil {
		return nil
	}

	st, err := shift.Read(c.StateDir())
	if err != nil {
		return nil
	}

	st.FoldWas(c.Was())

	s := &shift.Shift{
		Crew:  c,
		State: st,
		Tmux:  &lazyTmux{socket: c.Socket(), drop: c.DropEnv, owner: tmux.OwnerTag(c.Path)},
		Reg:   &registry.Registry{Namespace: c.Namespace},
		Now:   time.Now,
	}

	if a.shiftSeams != nil {
		a.shiftSeams(s)
	}

	return s.SharedSeatsOfSession(thread)
}

// samePath reports whether two paths name one file, as absolute paths.
func samePath(x, y string) bool {
	ax, err1 := filepath.Abs(x)
	ay, err2 := filepath.Abs(y)

	return err1 == nil && err2 == nil && filepath.Clean(ax) == filepath.Clean(ay)
}

// crewKeyAt is the key of the crew whose file is at path, as this node's crews are named (default, or its ~/.zmina/<name>/);
// for a file no crew of this node has, its directory's name.
func crewKeyAt(path string) string {
	for _, c := range uiCrews("") {
		if samePath(c.Path, path) {
			return c.Key
		}
	}

	return filepath.Base(filepath.Dir(path))
}

// lazyTmux finds tmux the first time a command needs it.
type lazyTmux struct {
	socket string
	drop   []string
	// owner is the crew's tag on the panes it starts (tmux.OwnerTag).
	owner string

	mu sync.Mutex
	c  *tmux.Client
}

// client is the tmux client, made the first time it is found. A tmux that is not found is looked for again at the
// next call: a process that lives long (the courier) must not keep the failure of its first look.
func (l *lazyTmux) client() (*tmux.Client, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.c != nil {
		return l.c, nil
	}

	c, err := tmux.New(l.socket)
	if err != nil {
		return nil, err
	}

	c.Drop, c.Owner = l.drop, l.owner
	l.c = c

	return l.c, nil
}

func (l *lazyTmux) Probe(name string) (tmux.Pane, error) {
	c, err := l.client()
	if err != nil {
		return tmux.Pane{}, err
	}

	return c.Probe(name)
}

// Sessions lists the sessions of the crew's tmux server (shift's optional sessionLister): the ticker's look for sessions no role names.
func (l *lazyTmux) Sessions() ([]tmux.SessionInfo, error) {
	c, err := l.client()
	if err != nil {
		return nil, err
	}

	return c.Sessions()
}

func (l *lazyTmux) Start(name, dir string, env, argv []string) error {
	c, err := l.client()
	if err != nil {
		return err
	}

	return c.Start(name, dir, env, argv)
}

func (l *lazyTmux) Kill(name string) error {
	c, err := l.client()
	if err != nil {
		return err
	}

	return c.Kill(name)
}

func (l *lazyTmux) Type(name, text string) error {
	c, err := l.client()
	if err != nil {
		return err
	}

	return c.Type(name, text)
}

func (l *lazyTmux) TypeLines(name, text string) error {
	c, err := l.client()
	if err != nil {
		return err
	}

	return c.TypeLines(name, text)
}

func (l *lazyTmux) Keys(name string, keys ...string) error {
	c, err := l.client()
	if err != nil {
		return err
	}

	return c.Keys(name, keys...)
}

func (l *lazyTmux) Capture(name string, lines int) (string, error) {
	c, err := l.client()
	if err != nil {
		return "", err
	}

	return c.Capture(name, lines)
}

func (l *lazyTmux) Attached(name string) (bool, error) {
	c, err := l.client()
	if err != nil {
		return false, err
	}

	return c.Attached(name)
}

func (l *lazyTmux) Prompt(name string) (string, bool, error) {
	c, err := l.client()
	if err != nil {
		return "", false, err
	}

	return c.Prompt(name)
}

func (l *lazyTmux) Input(name string) (string, string, bool, error) {
	c, err := l.client()
	if err != nil {
		return "", "", false, err
	}

	return c.Input(name)
}

func (l *lazyTmux) KeepScreens(name string) error {
	c, err := l.client()
	if err != nil {
		return err
	}

	return c.KeepScreens(name)
}

// InputPane reads a pane's input line by its id (shift's paneInput: the beat's look gave the id).
func (l *lazyTmux) InputPane(id string) (string, string, bool, error) {
	c, err := l.client()
	if err != nil {
		return "", "", false, err
	}

	return c.InputPane(id)
}

// takeLook is the beat's look over crew c (shift.TakeLook), taken before the state lock: the state as it reads without
// the lock, then the crew's tmux server and the registry's sessions of what it runs. nil when there is no crew or tmux
// cannot be asked, and the beat takes one under the lock. A state that does not read gives no marks: every role is
// then read live.
func takeLook(c *crew.Crew) *shift.BeatLook {
	if c == nil {
		return nil
	}

	s := &shift.Shift{Crew: c, Reg: &registry.Registry{Namespace: c.Namespace}}

	if st, err := shift.Read(c.StateDir()); err == nil {
		// As the beat holds it: its roles under their names now (withState).
		st.FoldWas(c.Was())
		s.State = st
	}

	look, err := s.TakeLook(&lazyTmux{socket: c.Socket(), drop: c.DropEnv, owner: tmux.OwnerTag(c.Path)})
	if err != nil {
		return nil
	}

	return look
}

// Look is one look at every session of the crew's server (tmux.Client.Look).
func (l *lazyTmux) Look() (*tmux.Look, error) {
	c, err := l.client()
	if err != nil {
		return nil, err
	}

	return c.Look()
}

// self is this zmina's executable, for the hooks the roles it starts run; empty when it cannot be found.
// procArgs is a process's command line, as ps shows it.
func procArgs(pid int) (string, error) {
	out, err := runTool(psTimeout, false, "ps", "-o", "args=", "-p", strconv.Itoa(pid))

	return strings.TrimSpace(string(out)), err
}

// procParent reads a process's parent pid.
func procParent(pid int) (int, error) {
	out, err := runTool(psTimeout, false, "ps", "-o", "ppid=", "-p", strconv.Itoa(pid))
	if err != nil {
		return 0, err
	}

	return strconv.Atoi(strings.TrimSpace(string(out)))
}

// parentOf is how this run reads a process's parent: the app's fake in tests, else ps.
func (a *app) parentOf() func(pid int) (int, error) {
	if a.parent != nil {
		return a.parent
	}

	return procParent
}

func self() string {
	path, err := os.Executable()
	if err != nil {
		return ""
	}

	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}

	return path
}

// hasTranscript reports whether a Claude conversation is under a namespace (<namespace>/projects/*/<id>.jsonl). A
// namespace with no projects yet has none of them: a conversation recorded elsewhere is not there either.
var hasTranscript = func(ns, id string) bool {
	if filepath.Base(id) != id {
		return false
	}

	// Each project dir by name, never a glob: a namespace path may hold [ ] * ? as plain characters. A listing or a
	// lookup that fails for any reason but absence is no proof either way: claude is left to say.
	dirs, err := os.ReadDir(filepath.Join(ns, "projects"))
	if err != nil {
		return !errors.Is(err, os.ErrNotExist)
	}

	unsure := false

	for _, d := range dirs {
		dir := filepath.Join(ns, "projects", d.Name())

		// Only a project directory can hold a conversation: a file there (.DS_Store), or a link to one, is skipped. A
		// link that cannot be followed is unknown.
		if !d.IsDir() {
			if d.Type()&fs.ModeSymlink == 0 {
				continue
			}

			fi, err := os.Stat(dir)
			if err == nil && !fi.IsDir() || errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
				continue
			}

			if err != nil {
				unsure = true

				continue
			}
		}

		_, err := os.Stat(filepath.Join(dir, id+".jsonl"))
		if err == nil {
			return true
		}

		if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
			unsure = true
		}
	}

	return unsure
}
