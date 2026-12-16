package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/turn"
	"github.com/iamnikolie/zmina/internal/workops"
)

// How long the loop's commands may run: make verify on the merge (the Makefile keeps it within 25m), and the git calls.
const (
	loopVerifyTimeout = "30m"
	loopGitTimeout    = 5 * time.Minute
)

// loopBeat is the ticker's step of the merge loop: with no model and no wait, it spawns a pass (zmina _loop) when the crew has a
// loop and the pass would find something (loop.Due), unless one runs. The pass runs on its own, so a make verify of many minutes
// holds no beat up.
func (a *app) loopBeat(now time.Time) {
	var (
		c   *crew.Crew
		due bool
	)

	if a.ReadState(func(s *shift.Shift) error {
		c = s.Crew
		if !loopRunsHere(c) || !s.State.Stopped.IsZero() || c.IsRetired() {
			return nil
		}

		tasks, _, err := cli.TaskStore(c).ScanFiles()
		if err != nil {
			return err
		}

		rec, err := loop.LoadRecord(c.Layout().Loop())
		if err != nil {
			a.PrintTick([]string{err.Error()})
			return nil
		}
		due = loop.Due(rec, tasks, c.LoopRepo(), now, sameRepo(c))

		return nil
	}) != nil || !due {
		return
	}

	// A pass that runs holds the lock: it looks at what this one would.
	unlock, err := tryLockFile(c.Layout().LoopLock())
	if err != nil {
		return
	}

	unlock()

	if err := a.spawnLoop(c); err != nil {
		a.PrintTick([]string{"loop: no pass started: " + err.Error()})
	}
}

// spawnLoop starts zmina _loop for the crew in a session of its own, its output going to the ticker's log.
func (a *app) spawnLoop(c *crew.Crew) error {
	if a.loopSpawn != nil {
		return a.loopSpawn(c)
	}

	bin := cli.Self()
	if bin == "" {
		return errors.New("this zmina's path is not known")
	}

	logf, err := os.OpenFile(cli.TickLog(c), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}

	defer func() { _ = logf.Close() }()

	cmd := exec.Command(bin, "--crew", c.Path, "_loop")
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	if err := cmd.Start(); err != nil {
		return err
	}

	return cmd.Process.Release()
}

func init() { register(groupSetup, (*app).loopCommand) }

// loopCommand is one pass of the merge loop (see internal/loop), as the ticker spawns it; the one that holds the loop's lock is
// the only one that runs.
func (a *app) loopCommand() *cobra.Command {
	return &cobra.Command{
		Use:    "_loop",
		Short:  "One pass of the crew's merge loop (the ticker starts it)",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE:   func(*cobra.Command, []string) error { return a.loopPass() },
	}
}

// loopPass runs one pass under the loop's lock: a pass that runs already looks at what this one would.
func (a *app) loopPass() error {
	c, err := crew.Load(a.CrewPath())
	if err != nil {
		return err
	}

	if !loopRunsHere(c) {
		return nil
	}

	unlock, err := tryLockFile(c.Layout().LoopLock())
	if err != nil {
		return nil //nolint:nilerr // busy: the pass that runs looks
	}

	defer unlock()

	l := a.newLoop(c)

	ctx, stop := signalContext(cli.CheckSignals...)
	lines, err := l.Pass(ctx)
	sig := stop()

	// A ledger that does not read whole: nothing taken, said once in the pass's lines.
	var partial errLedgerPartial
	if errors.As(err, &partial) {
		lines, err = append(lines, "loop: nothing taken: "+partial.Error()), nil
	}

	a.PrintTick(lines)

	if sig != nil {
		unlock()
		raise(sig)
	}

	return err
}

// loopRunsHere reports whether this machine runs the crew's loop: wherever the crew runs, when it has one.
func loopRunsHere(c *crew.Crew) bool { return c.Loop.On() }

// newLoop is the crew's loop as this machine runs it.
func (a *app) newLoop(c *crew.Crew) *loop.Loop {
	if a.loopNew != nil {
		return a.loopNew(c)
	}

	return &loop.Loop{
		Config: loop.Config{Repo: c.LoopRepo(), Record: c.Layout().Loop(), Same: sameRepo(c)},
		Env:    newLoopEnv(c, tmux.CleanEnv(os.Environ(), c.DropEnv)),
		Crew:   &loopCrew{a: a, c: c},
	}
}

// sameRepo compares two repositories as the crew file names them: the same path once resolved.
func sameRepo(c *crew.Crew) func(a, b string) bool {
	return func(x, y string) bool { return crew.ResolvePath(c.Dir, x) == crew.ResolvePath(c.Dir, y) }
}

// loopEnv is the loop's world on this machine: git and make; tmp is the machine's temp dir, where its checks write ("": os.TempDir)
// and a gate that cannot have its own directory builds; cache is the user's cache dir, where the gates' worktrees are kept between
// runs ("": none, they are kept under tmp); turnWait is how long a gate waits for the machine's test turn (0:
// donecheck.DefaultWait).
type loopEnv struct {
	c        *crew.Crew
	env      []string
	tmp      string
	cache    string
	turnWait time.Duration
}

// newLoopEnv is the loop's world with env, its checks' TMPDIR in the machine's temp dir and the gate's worktrees in the user's
// cache dir (none: in the temp dir), both with their links resolved. macOS's temp dir is under /var, a link to /private/var, and
// git and the code under test give paths with links resolved: a test that compares one with a path under the unresolved TMPDIR
// fails in the gate and passes in a check run elsewhere. The worktrees are not in the temp dir because macOS clears what it holds
// that was not touched for about 3 days, and a gate whose worktree went in an idle weekend builds cold.
func newLoopEnv(c *crew.Crew, env []string) *loopEnv {
	tmp := resolvedDir(os.TempDir())

	var cache string

	if dir, err := os.UserCacheDir(); err == nil && dir != "" {
		cache = resolvedDir(dir)
	}

	return &loopEnv{c: c, env: append(tmux.WithoutEnv(env, []string{"TMPDIR"}), "TMPDIR="+tmp), tmp: tmp, cache: cache}
}

// resolvedDir is dir with its links resolved, or as it is when they cannot be.
func resolvedDir(dir string) string {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		return real
	}

	return dir
}

func (e *loopEnv) Git(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, loopGitTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = e.env
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()

	return string(out), err
}

// Make runs make target in dir (the gate's worktree) in the machine's test turn, for the whole of it: lint and vet run in the
// queue as the tests do, not beside other checks. A turn not got is the machine's fault (loop.ErrEnv), not a failed gate.
func (e *loopEnv) Make(ctx context.Context, dir, target string) (string, error) {
	spec := donecheck.Spec{Run: "make " + target, Timeout: loopVerifyTimeout}

	wait := e.turnWait
	if wait <= 0 {
		wait = donecheck.DefaultWait
	}

	env, release, err := e.takeTurn(ctx, dir, spec.Run+" (merge gate)", wait)
	if err != nil {
		return "", err
	}

	defer release()

	r := donecheck.Run(ctx, spec, dir, env)

	switch {
	case r.Passed():
		return r.Tail(), nil
	case r.Environment():
		return r.Tail(), fmt.Errorf("%w: %s", loop.ErrEnv, r.Fault())
	}

	return r.Tail(), &loop.Failed{Err: errors.New(r.Failure(spec.Limit())), Lines: r.Failing()}
}

// DoneCheck runs the crew's done_check s in dir, as closing a task runs it: in the machine's test turn when s asks for one (and
// this run does not hold it already), passed down in ZMINA_TEST_TURN. A turn not got, or a check that could not run, is the
// machine's fault (loop.ErrEnv), not a failed check.
func (e *loopEnv) DoneCheck(ctx context.Context, dir string, s donecheck.Spec) (string, error) {
	env := e.env

	if s.Turn {
		var (
			release func()
			err     error
		)

		if env, release, err = e.takeTurn(ctx, dir, donecheck.Line(s.Run), s.WaitLimit()); err != nil {
			return "", err
		}

		defer release()
	}

	r := donecheck.Run(ctx, s, dir, env)

	switch {
	case r.Passed():
		return r.Tail(), nil
	case r.Environment():
		return r.Tail(), fmt.Errorf("%w: %s", loop.ErrEnv, r.Fault())
	}

	return r.Tail(), &loop.Failed{Err: errors.New(r.Failure(s.Limit())), Lines: r.Failing()}
}

// takeTurn takes the machine's test turn (internal/turn) for cmd, run in dir, waiting up to wait for it in order of arrival: the
// env to run it in, with the turn passed down in ZMINA_TEST_TURN, and release, which gives the turn back. A run that holds a turn
// already (the process's env names it) takes none, and runs in e.env. A turn not got is the machine's fault (loop.ErrEnv), not
// a failed check. Who.Cmd is what a waiting run shows of the one that holds it.
func (e *loopEnv) takeTurn(ctx context.Context, dir, cmd string, wait time.Duration) (env []string, release func(), err error) {
	if held := os.Getenv(turn.EnvTurn); held != "" && turn.Held(held) {
		return e.env, func() {}, nil
	}

	m, err := turn.FromEnv(os.Getenv)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: the machine's test turn: %w", loop.ErrEnv, err)
	}

	var crewPath string
	if e.c != nil {
		crewPath = e.c.Path
	}

	t, err := m.Take(ctx, turn.Who{Crew: crewPath, Dir: dir, Cmd: cmd}, wait, func(turn.Status) {})
	if err != nil {
		return nil, nil, fmt.Errorf("%w: the machine's test turn: %w", loop.ErrEnv, err)
	}

	return turn.Env(e.env, t.Path), func() { _ = t.Release() }, nil
}

// GateDir is the gate's directory for repo: one for each repository, loop.GateDirName/<the repository's last name>-<the first 8 hex
// of the sha256 of its path with links resolved> under the user's cache dir (<cache>/zmina/gate; under the temp dir, as
// loop.TempGateDirName/<name>, when there is no cache dir or the folder cannot be made), kept between runs (Go's build and test
// cache is keyed by the package directory, so a gate in a new one builds and tests cold, and macOS clears an old temp dir). The
// run holds an exclusive lock on <dir>.lock until release. When the lock is held (another gate of the repository, in this process
// or another), or cannot be taken, the gate gets a new empty directory of its own under the temp dir, which release takes away
// with its worktree: two gates never share one.
func (e *loopEnv) GateDir(repo string) (string, func(), error) {
	root := e.tmp
	if root == "" {
		root = os.TempDir()
	}

	root = resolvedDir(root)

	folder := filepath.Join(root, loop.TempGateDirName)

	if e.cache != "" {
		if cached := filepath.Join(resolvedDir(e.cache), loop.GateDirName); os.MkdirAll(cached, 0o700) == nil {
			folder = cached
		}
	}

	dir := filepath.Join(folder, gateName(repo))

	if unlock, ok := lockGateDir(dir); ok {
		return dir, unlock, nil
	}

	fresh, err := os.MkdirTemp(root, "zmina-loop-")
	if err != nil {
		return "", nil, err
	}

	return fresh, func() {
		_, _ = e.Git(context.Background(), repo, "worktree", "remove", "--force", fresh)
		_ = os.RemoveAll(fresh)
	}, nil
}

// gateName is the name of repo's gate directory: the repository's last name and 8 hex of the hash of its path as it resolves, so
// that one path gives one directory, and two repositories of one name two.
func gateName(repo string) string {
	path := repo
	if real, err := filepath.EvalSymlinks(repo); err == nil {
		path = real
	}

	path = filepath.Clean(path)
	sum := sha256.Sum256([]byte(path))

	name := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
			return r
		}

		return '_'
	}, filepath.Base(path))

	if name = strings.Trim(name, "._"); name == "" {
		name = "repo"
	}

	return name + "-" + hex.EncodeToString(sum[:])[:8]
}

// lockGateDir takes dir's lock, <dir>.lock, exclusively and without waiting: unlock lets go of it; ok is false when it is held or
// cannot be taken. The lock file stays where it is: taking a lock off a file that is removed races with the one who opens it.
func lockGateDir(dir string) (unlock func(), ok bool) {
	if os.MkdirAll(filepath.Dir(dir), 0o700) != nil {
		return nil, false
	}

	f, err := os.OpenFile(dir+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false
	}

	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		_ = f.Close()

		return nil, false
	}

	return func() { _ = f.Close() }, true
}

func (e *loopEnv) Remove(dir string) error { return os.RemoveAll(dir) }

func (e *loopEnv) Now() time.Time { return time.Now() }

// loopCrew is the loop's side of zmina: each change under the state lock, as the ticker's.
type loopCrew struct {
	a *app
	c *crew.Crew
}

// Tasks is every task of the ledger, or an error naming the files that do not read: a review that did not load may be the
// one that rejects, so the loop takes nothing from a ledger it cannot read whole.
func (lc *loopCrew) Tasks() ([]task.Task, error) {
	return wholeLedger(cli.TaskStore(lc.c).ScanFiles())
}

// errLedgerPartial is a ledger with task files that do not read; the pass takes nothing and says so.
type errLedgerPartial []string

func (e errLedgerPartial) Error() string {
	return "the ledger does not all read: " + strings.Join(e, ", ")
}

// wholeLedger is what ScanFiles read, or errLedgerPartial when a file did not.
func wholeLedger(tasks []task.Task, bad map[string]string, err error) ([]task.Task, error) {
	if err == nil && len(bad) > 0 {
		return nil, errLedgerPartial(rulework.UnreadableLedger(bad, nil))
	}

	return tasks, err
}

func (lc *loopCrew) Get(id string) (task.Task, error) { return cli.TaskStore(lc.c).Get(id) }

// Put records what the loop did on the task as it is now: its loop record, and where its merge put the work when the task has no
// record of that yet. The rest of the task is not the loop's, and stays as whoever changed it meanwhile left it.
func (lc *loopCrew) Put(t task.Task) error {
	return lc.a.WithState(func(s *shift.Shift) error {
		cur, err := s.Tasks.Get(t.ID)
		if err != nil {
			return err
		}

		loopTake(&cur, t)
		if err := s.Tasks.Put(cur); err != nil {
			return err
		}
		return workops.GateFailed(s, cli.NodeHere(), lc.a.CrewKey(), cur)
	})
}

// loopTake puts on cur what the loop recorded on t: its loop record, and its landing when cur has none.
func loopTake(cur *task.Task, t task.Task) {
	cur.Loop = t.Loop
	if cur.Reached == nil && t.Reached != nil && t.Reached.By == "loop" {
		cur.Reached = t.Reached
	}
}

// Merge runs fn holding the state's lock, which every change of the ledger takes: with the tasks as they are, and whether the
// crew as its file says now still runs this loop.
func (lc *loopCrew) Merge(fn func([]task.Task, bool) (*task.Task, error)) error {
	return lc.a.WithState(func(s *shift.Shift) error {
		tasks, err := wholeLedger(cli.TaskStore(s.Crew).ScanFiles())
		if err != nil {
			return err
		}

		on := loopRunsHere(s.Crew) && s.State.Stopped.IsZero() && !s.Crew.IsRetired() && s.Crew.LoopRepo() == lc.c.LoopRepo()

		t, err := fn(tasks, on)
		if err != nil || t == nil {
			return err
		}

		cur, err := s.Tasks.Get(t.ID)
		if err != nil {
			return err
		}

		loopTake(&cur, *t)

		return s.Tasks.Put(cur)
	})
}

// SendBack reopens the task for its role with why and hands it out, as a reject in review does. It is background work unless the
// task is urgent: while background work waits for its role's plan's pace, the task waits on the pace instead (task.Paced, as
// background), and the ticker hands it once background work goes again (paceBeat).
func (lc *loopCrew) SendBack(t task.Task, why string) error {
	return lc.a.WithState(func(s *shift.Shift) error {
		s.By = "ticker"

		// A journal written before a restart may already have recorded the
		// gate. Check the current task before either kind of send-back.
		cur, err := s.Tasks.Get(t.ID)
		if err != nil {
			return err
		}
		if cur.State != task.Done || t.Loop == nil || !cur.Loop.Took(t.Loop.Head) || cur.Loop.Merge != "" {
			return nil
		}
		if err := workops.GateFailed(s, cli.NodeHere(), lc.a.CrewKey(), cur); err != nil {
			return err
		}
		t = cur
		if t.ClassOf() != task.Urgent {
			if p := lc.a.PacedFor(s, t.Role, task.Background); p != nil {
				return lc.paceBack(s, t, why, *p)
			}
		}

		back, err := lc.a.Ledger(s).Set(t.ID, ledger.Change{State: task.Open, Note: why, By: "zmina"})
		if err != nil {
			return err
		}

		s.Log(back.Role, "loop-reopened", back.ID, loopLogLine(why))

		var notHanded string

		if pane, err := s.Tmux.Probe(back.Role); err != nil {
			notHanded = cli.RefusalReason(err)
		} else {
			notHanded, _ = lc.a.HandTo(s, back, pane, true)
		}

		if notHanded != "" {
			s.AddNotes([]string{fmt.Sprintf("%s reopened by the merge loop for %s, not handed: %s; %s", back.ID, back.Role, notHanded,
				lc.a.UpTaskLine(s, back))})
		}

		return nil
	})
}

// loopLogLine is a send-back's note as the event log keeps it: its first line, without the failing lines under it.
func loopLogLine(why string) string {
	line, _, _ := strings.Cut(why, "\n")

	return line
}

// paceBack is SendBack while background work waits for the pace: the task is reopened waiting on the pace, as background work, with
// why as its note, and not handed.
func (lc *loopCrew) paceBack(s *shift.Shift, t task.Task, why string, p task.Paced) error {
	back, err := lc.a.Ledger(s).Set(t.ID, ledger.Change{State: task.Waiting, On: task.PacedOn, Note: why, By: "zmina"})
	if err != nil {
		return err
	}

	if t.ClassOf() != task.Background {
		p.As = task.Background
	}

	back.Paced = &p
	if err := s.Tasks.Put(back); err != nil {
		return err
	}

	s.Log(back.Role, "loop-reopened", back.ID, loopLogLine(why))
	s.Log(back.Role, "task-paced", back.ID, p.Why)

	return nil
}

func (lc *loopCrew) Ask(t task.Task, title, text string) (string, error) {
	var id string

	err := lc.a.WithState(func(s *shift.Shift) error {
		ask, err := s.Asks.Add(asks.Ask{Kind: asks.Check, Role: "zmina", By: "zmina loop", Task: t.ID, Project: t.Project,
			Title: title, Text: text}, time.Now())
		id = ask.ID

		return err
	})

	return id, err
}

func (lc *loopCrew) AskOpen(id string) bool {
	open := true

	_ = lc.a.ReadState(func(s *shift.Shift) error {
		open = slices.ContainsFunc(s.Asks.Pending(), func(a asks.Ask) bool { return a.ID == id })

		return nil
	})

	return open
}

// File makes the task of mending what the gate found that is not t's own work, as a failed check after merge does: for the role
// that does t's work (its base; through its lead when it has one), in t's repository, with a worktree from main, handed out at
// once when the role is up.
func (lc *loopCrew) File(t task.Task, title, asked string) (string, error) {
	var id string

	err := lc.a.WithState(func(s *shift.Shift) error {
		s.By = "zmina"
		role, text := cli.ThroughLead(s, route.Base(t.Role), asked)

		pick, err := lc.a.PickRole(s, cli.RouteAsk{}, false, "the merge loop: "+title, []string{role, text})
		if err != nil {
			return err
		}

		made, pane, err := lc.a.OpenTask(s, pick, ledger.NewTask{
			Asked: text, Title: title, Project: t.Project, Repo: t.Repo, Worktree: t.Worktree != "", Base: loop.Main,
			Note: "filed by the merge loop", Works: t.Works, Class: task.Urgent,
		})
		id = made.ID

		if err != nil {
			return err
		}

		if pane.State == tmux.Up {
			_, err = lc.a.HandOut(s, made)

			return err
		}

		lc.a.AssignTo(s, made, pane)

		return nil
	})

	return id, err
}

// Active says the id of a task with this title that is not closed, if there is one.
func (lc *loopCrew) Active(title string) (string, bool) {
	tasks, err := lc.Tasks()
	if err != nil {
		return "", false
	}

	for _, t := range tasks {
		if t.Title == title && (t.State == task.Open || t.State == task.Waiting) {
			return t.ID, true
		}
	}

	return "", false
}

// Tell queues a line for role about the task id; the ticker types it when the role is idle.
func (lc *loopCrew) Tell(role, id, text string) error {
	return lc.a.WithState(func(s *shift.Shift) error {
		s.By = "zmina"

		return s.QueueFrom(role, text, shift.Facts{From: "zmina", Task: id})
	})
}

func (lc *loopCrew) Log(role, kind, id, detail string) {
	_ = lc.a.WithState(func(s *shift.Shift) error {
		s.Log(role, kind, id, detail)

		return nil
	})
}

// loopWords is what the merge loop did with a task, for task show: `gate red at 1a2b3c4d5e (27 Nov 14:00): why`, `merged
// 9f8e7d6c5b into main (…); install by hand`.
func loopWords(l task.Loop, loc *time.Location) string {
	at := func(t time.Time) string { return t.In(loc).Format("2 Jan 15:04") }
	short := func(sha string) string { return sha[:min(len(sha), 10)] }

	if l.Merge == "" {
		w := fmt.Sprintf("gate %s at %s (%s)", l.Gate, short(l.Head), at(l.GateAt))
		if l.Why != "" {
			w += ": " + l.Why
		}

		if l.Ask != "" {
			w += "; the second in a row, " + l.Ask + " for the owner"
		}

		return w
	}

	return fmt.Sprintf("merged %s into main (%s, make verify green); install by hand", short(l.Merge), at(l.Merged))
}
