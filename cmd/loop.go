package cmd

import (
	"context"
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

	if a.readState(func(s *shift.Shift) error {
		c = s.Crew
		if !loopRunsHere(c) || !s.State.Stopped.IsZero() || c.IsRetired() {
			return nil
		}

		tasks, _, err := taskStore(c).ScanFiles()
		if err != nil {
			return err
		}

		due = loop.Due(loop.ReadRecord(c.Layout().Loop()), tasks, c.LoopRepo(), now, sameRepo(c))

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
		a.printTick([]string{"loop: no pass started: " + err.Error()})
	}
}

// spawnLoop starts zmina _loop for the crew in a session of its own, its output going to the ticker's log.
func (a *app) spawnLoop(c *crew.Crew) error {
	if a.loopSpawn != nil {
		return a.loopSpawn(c)
	}

	bin := self()
	if bin == "" {
		return errors.New("this zmina's path is not known")
	}

	logf, err := os.OpenFile(tickLog(c), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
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
	c, err := crew.Load(a.crewPath())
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

	ctx, stop := signalContext(checkSignals...)
	lines, err := l.Pass(ctx)
	sig := stop()

	// A ledger that does not read whole: nothing taken, said once in the pass's lines.
	var partial errLedgerPartial
	if errors.As(err, &partial) {
		lines, err = append(lines, "loop: nothing taken: "+partial.Error()), nil
	}

	a.printTick(lines)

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

// loopEnv is the loop's world on this machine: git and make; tmp is where its gates build ("": the machine's temp dir).
type loopEnv struct {
	c   *crew.Crew
	env []string
	tmp string
}

// newLoopEnv is the loop's world with env, the gate's worktree and its checks' TMPDIR in the machine's temp dir with its links
// resolved. macOS's is under /var, a link to /private/var, and git and the code under test give paths with links resolved: a test
// that compares one with a path under the unresolved TMPDIR fails in the gate and passes in a check run elsewhere.
func newLoopEnv(c *crew.Crew, env []string) *loopEnv {
	tmp := os.TempDir()
	if real, err := filepath.EvalSymlinks(tmp); err == nil {
		tmp = real
	}

	return &loopEnv{c: c, env: append(tmux.WithoutEnv(env, []string{"TMPDIR"}), "TMPDIR="+tmp), tmp: tmp}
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

func (e *loopEnv) Make(ctx context.Context, dir, target string) (string, error) {
	spec := donecheck.Spec{Run: "make " + target, Timeout: loopVerifyTimeout}

	r := donecheck.Run(ctx, spec, dir, e.env)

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

	if held := os.Getenv(turn.EnvTurn); s.Turn && (held == "" || !turn.Held(held)) {
		m, err := turn.FromEnv(os.Getenv)
		if err != nil {
			return "", fmt.Errorf("%w: the machine's test turn: %w", loop.ErrEnv, err)
		}

		var crewPath string
		if e.c != nil {
			crewPath = e.c.Path
		}

		t, err := m.Take(ctx, turn.Who{Crew: crewPath, Dir: dir, Cmd: donecheck.Line(s.Run)}, s.WaitLimit(), func(turn.Status) {})
		if err != nil {
			return "", fmt.Errorf("%w: the machine's test turn: %w", loop.ErrEnv, err)
		}

		defer func() { _ = t.Release() }()

		env = turn.Env(env, t.Path)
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

func (e *loopEnv) TempDir() (string, error) { return os.MkdirTemp(e.tmp, "zmina-loop-") }
func (e *loopEnv) Remove(dir string) error  { return os.RemoveAll(dir) }

func (e *loopEnv) Now() time.Time { return time.Now() }

// loopCrew is the loop's side of zmina: each change under the state lock, as the ticker's.
type loopCrew struct {
	a *app
	c *crew.Crew
}

// Tasks is every task of the ledger, or an error naming the files that do not read: a review that did not load may be the
// one that rejects, so the loop takes nothing from a ledger it cannot read whole.
func (lc *loopCrew) Tasks() ([]task.Task, error) {
	return wholeLedger(taskStore(lc.c).ScanFiles())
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

func (lc *loopCrew) Get(id string) (task.Task, error) { return taskStore(lc.c).Get(id) }

// Put records what the loop did on the task as it is now: its loop record, and where its merge put the work when the task has no
// record of that yet. The rest of the task is not the loop's, and stays as whoever changed it meanwhile left it.
func (lc *loopCrew) Put(t task.Task) error {
	return lc.a.withState(func(s *shift.Shift) error {
		cur, err := s.Tasks.Get(t.ID)
		if err != nil {
			return err
		}

		loopTake(&cur, t)

		return s.Tasks.Put(cur)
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
	return lc.a.withState(func(s *shift.Shift) error {
		tasks, err := wholeLedger(taskStore(s.Crew).ScanFiles())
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
	return lc.a.withState(func(s *shift.Shift) error {
		s.By = "ticker"

		if t.ClassOf() != task.Urgent {
			if p := lc.a.pacedFor(s, t.Role, task.Background); p != nil {
				return lc.paceBack(s, t, why, *p)
			}
		}

		back, err := lc.a.ledger(s).Set(t.ID, ledger.Change{State: task.Open, Note: why, By: "zmina"})
		if err != nil {
			return err
		}

		s.Log(back.Role, "loop-reopened", back.ID, loopLogLine(why))

		var notHanded string

		if pane, err := s.Tmux.Probe(back.Role); err != nil {
			notHanded = refusalReason(err)
		} else {
			notHanded, _ = lc.a.handTo(s, back, pane, true)
		}

		if notHanded != "" {
			s.AddNotes([]string{fmt.Sprintf("%s reopened by the merge loop for %s, not handed: %s; %s", back.ID, back.Role, notHanded,
				lc.a.upTaskLine(s, back))})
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
	back, err := lc.a.ledger(s).Set(t.ID, ledger.Change{State: task.Waiting, On: task.PacedOn, Note: why, By: "zmina"})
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

	err := lc.a.withState(func(s *shift.Shift) error {
		ask, err := s.Asks.Add(asks.Ask{Kind: asks.Check, Role: "zmina", By: "zmina loop", Task: t.ID, Project: t.Project,
			Title: title, Text: text}, time.Now())
		id = ask.ID

		return err
	})

	return id, err
}

func (lc *loopCrew) AskOpen(id string) bool {
	open := true

	_ = lc.a.readState(func(s *shift.Shift) error {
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

	err := lc.a.withState(func(s *shift.Shift) error {
		s.By = "zmina"
		role, text := throughLead(s, route.Base(t.Role), asked)

		pick, err := lc.a.pickRole(s, routeAsk{}, false, "the merge loop: "+title, []string{role, text})
		if err != nil {
			return err
		}

		made, pane, err := lc.a.openTask(s, pick, ledger.NewTask{
			Asked: text, Title: title, Project: t.Project, Repo: t.Repo, Worktree: t.Worktree != "", Base: loop.Main,
			Note: "filed by the merge loop", Works: t.Works, Class: task.Urgent,
		})
		id = made.ID

		if err != nil {
			return err
		}

		if pane.State == tmux.Up {
			_, err = lc.a.handOut(s, made)

			return err
		}

		lc.a.assignTo(s, made, pane)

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
	return lc.a.withState(func(s *shift.Shift) error {
		s.By = "zmina"

		return s.QueueFrom(role, text, shift.Facts{From: "zmina", Task: id})
	})
}

func (lc *loopCrew) Log(role, kind, id, detail string) {
	_ = lc.a.withState(func(s *shift.Shift) error {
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
