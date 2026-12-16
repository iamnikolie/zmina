package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/antigravity"
	"github.com/iamnikolie/zmina/internal/codex"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/inbox"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/peer"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/screenrules"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/workops"
)

// NoCrewFile says which crews exist here when the one asked for does not: on a node whose only crews are named, the
// plain command finds no default crew.
func NoCrewFile(none *crew.NoFileError) error {
	crews := LocalCrews("")
	if len(crews) == 0 {
		return none
	}

	var names []string
	for _, c := range crews {
		if c.Key == "default" {
			names = append(names, "default (no flag)")
		} else {
			names = append(names, c.Key+" (--config "+c.Key+")")
		}
	}

	return fmt.Errorf("crew: %s does not exist; the crews here: %s", none.Path, strings.Join(names, ", "))
}

// NoticeCrewFile keeps the crew file in its history when it is not what was last recorded: an edit made outside
// zmina is told in a crew-changed event on the first command that loads the file. When nothing changed it reads two
// small files and writes nothing, so every command and the ticker's every beat may call it.
func NoticeCrewFile(path string, raw []byte) error {
	r, err := crew.HistoryOf(path).Notice(raw)
	if err != nil {
		return err
	}

	crew.LogVersions(&events.Log{Path: crew.Layout{Dir: filepath.Dir(path)}.Events()}, []crew.Recorded{r})

	return nil
}

// CrewKey names the crew this command runs for, as other nodes address it: default, or its ~/.zmina/<name>/.
func (a *App) CrewKey() string {
	path := a.CrewPath()
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}

	crews := LocalCrews("")
	for _, c := range crews {
		if c.Path == path {
			return c.Key
		}
	}

	// No crew named and no default crew here: the node's only crew.
	if a.CrewFile == "" && a.Config == "" && os.Getenv("ZMINA_CREW") == "" && len(crews) == 1 {
		return crews[0].Key
	}

	return strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
}

// FirstNoiseNotice claims a diagnostic by content, across commands, without changing state.json. Failures to keep
// the claim leave the diagnostic visible. Only hashes are stored; no crew file or diagnostic text is copied.
func FirstNoiseNotice(dir, kind, key string) bool {
	sum := sha256.Sum256([]byte(key))
	path := filepath.Join(dir, "noise", kind, hex.EncodeToString(sum[:]))
	if _, err := os.Stat(path); err == nil {
		return false
	}
	if fsx.MkdirAll(filepath.Dir(path), 0700) != nil {
		return true
	}
	err := fsx.CreateFile(path, []byte("noted\n"), 0600)
	return !errors.Is(err, os.ErrExist)
}

// LoadCrew reads the crew file and prints its warnings.
func (a *App) LoadCrew() (*crew.Crew, error) {
	c, err := crew.Load(a.CrewPath())
	if err != nil {
		var none *crew.NoFileError
		if errors.As(err, &none) {
			return nil, NoCrewFile(none)
		}

		return nil, err
	}

	raw, readErr := os.ReadFile(c.Path)
	for _, w := range c.Warnings {
		if readErr == nil && strings.Contains(w, "unknown key") && !FirstNoiseNotice(c.StateDir(), "crew-warnings", string(raw)+"\x00"+w) {
			continue
		}
		// What is wrong with the temporary roles is said once a store and warning: the ticker loads the crew every beat.
		if strings.HasPrefix(w, crew.TempWarning) && !FirstNoiseNotice(c.StateDir(), "temp-warnings", tempStoreText(c)+"\x00"+w) {
			continue
		}
		fmt.Fprintln(a.Err, "zmina: warning:", w)
	}

	// An edit made outside zmina is kept in the crew file's history on the first command that sees it.
	if readErr == nil {
		_ = NoticeCrewFile(c.Path, raw)
	}

	return c, nil
}

// tempStoreText is the crew's store of temporary roles as it reads now, "" when it does not.
func tempStoreText(c *crew.Crew) string {
	raw, _ := os.ReadFile(c.Layout().TempRoles())

	return string(raw)
}

// SourceOf reads how a crew's file and folders stand in git (crew.ReadCrewSource); the package's tests set it nil, so their crew files in temp
// dirs start as they always did, and the tests of the gate set it back.
var SourceOf = crew.ReadCrewSource

// TakeCrew is loadCrew, except that a crew the beat loaded to read the limits by (limitsSnapshot) is used once: the crew file is parsed once a
// beat for that, not twice.
func (a *App) TakeCrew() (*crew.Crew, error) {
	if c := a.CrewOnce; c != nil {
		a.CrewOnce = nil

		return c, nil
	}

	return a.LoadCrew()
}

// NewShift builds the shift over the crew file, with a fresh state that is not saved. tmux is found on first use,
// so commands that never touch it (tasks, log, seat) work without it.
func (a *App) NewShift() (*shift.Shift, error) {
	c, err := a.TakeCrew()
	if err != nil {
		return nil, err
	}

	// The crew's own screen rules, when it has any, are this shift's and no other's: a file that does not read is ignored (zmina
	// doctor says why) and the embedded rules stay in force.
	rules, overrides := screenrules.LoadOverrides(screenrules.Default(), c.Layout().ScreenRules())
	a.TellRefusedScreenRules(c, overrides)

	s := &shift.Shift{
		Rules:            rules,
		Crew:             c,
		Tmux:             &LazyTmux{Socket: c.Socket(), Drop: c.DropEnv, Owner: tmux.OwnerTag(c.Path)},
		Reg:              &registry.Registry{Namespace: c.Namespace},
		Peer:             peer.Inbox{},
		CodexInbox:       codex.Inbox{},
		AntigravityInbox: antigravity.Inbox{},
		Self:             Self(),
		Version:          a.Version,
		ProcArgs:         ProcArgs,
		Parent:           a.ParentOf(),
		Procs:            ProcList,
		Cwds:             ProcCwds,
		State:            shift.NewState(),
		Tasks:            TaskStore(c),
		Later:            LaterStore(c),
		Alarms:           AlarmStore(c),
		Asks:             AskStore(c),
		Inbox:            &inbox.Store{Dir: c.Layout().Inbox()},
		Events:           EventLog(c),
		Now:              time.Now,
		Path:             os.Getenv("PATH"),
		By:               c.Canonical(By()),
		Entered:          a.Entered(),
		Warn:             func(err error) { fmt.Fprintln(a.Err, "zmina: warning:", err) },
		HasTranscript:    HasTranscript,
	}
	// A crew starts only from a crew file committed in git as it is; the shift reads the source once, when it first needs it.
	if SourceOf != nil {
		s.SourceOf = func() crew.Source { return SourceOf(c) }
	}

	// What the areas and the mesh give a shift (its node, the messages it reconciles, the other crews, the scout's
	// tasks, the machine's duties, the lines it admits), composed by cmd.
	if a.Compose != nil {
		a.Compose(s)
	}

	if a.ShiftSeams != nil {
		a.ShiftSeams(s)
	}

	return s, nil
}

// ReadState runs fn on the shift with the saved state, read without the lock (so a look never waits for a down)
// and not written back.
func (a *App) ReadState(fn func(s *shift.Shift) error) error {
	s, err := a.NewShift()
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
		fmt.Fprintln(a.Err, "zmina: warning:", err)
	}

	s.State = st
	s.State.FoldWas(s.Crew.Was())
	a.ActAs(s)

	return CodexThreadHint(s, fn(s))
}

// WithState runs fn on the shift under the state lock and saves the state after. A save that fails fails the
// command, whatever fn returned: what fn did is not recorded.
func (a *App) WithState(fn func(s *shift.Shift) error) error {
	s, err := a.NewShift()
	if err != nil {
		return err
	}

	l, err := shift.LockAs(s.Crew.StateDir(), shift.LockOpts{Verb: a.Verb, Log: s.LogEvent})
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
	a.ActAs(s)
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
	ferr := CodexThreadHint(s, fn(s))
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

// HoldYield is how long holdState leaves the lock free after it lets it go: longer than a waiting command's poll of the
// lock (100ms), so a caller that takes it again and again (a collection, once for each task) lets every one waiting in.
var HoldYield = 150 * time.Millisecond

// HoldState runs fn under the state lock and lets it go, saving nothing: for a command that runs without the lock (see
// readState) and takes it only for a moment at a time, for what must not cross another command (ledger.Ledger.Hold).
func (a *App) HoldState(s *shift.Shift) func(fn func() error) error {
	return func(fn func() error) error {
		l, err := shift.LockAs(s.Crew.StateDir(), shift.LockOpts{Verb: a.Verb, Log: s.LogEvent})
		if err != nil {
			return err
		}

		err = fn()

		l.Release()
		time.Sleep(HoldYield)

		return err
	}
}

// Ledger is the crew's task Ledger over git.
func (a *App) Ledger(s *shift.Shift) *ledger.Ledger {
	return &ledger.Ledger{
		Store:          a.FilingStore(s),
		CheckExecution: func(t task.Task) error { _, err := s.ExecutionReview(t); return err },
		Trees:          ledger.Git{},
		Dir:            s.Crew.Dir,
		Worktrees:      s.Crew.Layout().Worktrees(),
		Crew:           s.Crew.Name,
		Node:           s.Crew.Here,
		Now:            s.Now,
		Log:            s.Log,
		// A check does not run as a child of the session or terminal this runs in, and a zmina it starts acts for no one.
		DoneCheck:  s.Crew.DoneCheck,
		Dispatcher: s.Crew.Dispatcher,
		Env:        tmux.CleanEnv(os.Environ(), s.Crew.DropEnv),
		InCheck:    os.Getenv(donecheck.InCheckEnv) != "",
		Later:      LaterStore(s.Crew),
		AutoReview: s.Crew.AutoReviewRounds(),

		AutoReviewVerify: s.Crew.AutoReviewVerify(),
		ReviewRounds:     func(t task.Task, crew int) int { return workops.Rounds(s.Crew, t, crew) },
		Lead:             s.Crew.LeadOf,
	}
}
