package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/reached"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/worktree"
)

const (
	// afterMergeLook is how often the beat reads the ledger for checks after merge when none is due sooner.
	afterMergeLook = 5 * time.Minute
	// afterMergeRuns is how many checks one beat runs; the rest go on the next.
	afterMergeRuns = 3
	// afterMergeTimeout is how long a check after merge may run when it says nothing, and afterMergeMaxTimeout the most: the beat
	// runs it, and the next beats wait for it.
	afterMergeTimeout    = 2 * time.Minute
	afterMergeMaxTimeout = 5 * time.Minute
	// afterMergeGit bounds the git calls of one beat's look for merges.
	afterMergeGit = 30 * time.Second
	// deploysKept is how many marks of one deploy are kept.
	deploysKept = 20
)

// taskAfterMergeCommand is zmina task after-merge: the check the ticker runs a while after the task's branch is merged.
func (a *app) taskAfterMergeCommand() *cobra.Command {
	var (
		window, deploy, timeout, handoff string
		envRC                            int
		clear, asJSON                    bool
	)

	c := &cobra.Command{
		Use: "after-merge <id> [<command>]",
		Short: "A check the ticker runs once, with no model, a while after the task's branch is merged (--window, 24h by default; " +
			"--deploy: after a named deploy that follows it); a failure makes a new task for the same role. Without a command: show it",
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 && !clear {
				return a.ReadState(func(s *shift.Shift) error {
					t, err := s.Tasks.Get(args[0])
					if err != nil {
						return err
					}

					if asJSON {
						return a.PrintJSON(t.AfterMerge)
					}

					if t.AfterMerge == nil {
						fmt.Fprintf(a.Out, "%s: no check after merge\n", t.ID)

						return nil
					}

					fmt.Fprintln(a.Out, afterMergeWords(t, *t.AfterMerge, s.Crew))

					return nil
				})
			}

			if clear && len(args) == 2 {
				return errors.New("--clear takes no command")
			}

			if os.Getenv(donecheck.InCheckEnv) != "" {
				return ledger.ErrInCheck
			}

			am := task.AfterMerge{Window: window, Deploy: deploy}
			if len(args) == 2 {
				am.Check = donecheck.Spec{Run: args[1], Timeout: timeout, EnvFaultRC: envRC}
				if err := am.Validate(); err != nil {
					return err
				}

				if d := am.Check.Limit(); timeout != "" && d > afterMergeMaxTimeout {
					return fmt.Errorf("timeout %s: a check after merge runs at most %s", timeout, donecheck.Span(afterMergeMaxTimeout))
				}
			}

			return a.WithState(func(s *shift.Shift) error {
				t, err := s.Tasks.Get(args[0])
				if err != nil {
					return err
				}

				if who := s.By; who != ledger.Hand && who != s.Crew.Dispatcher && who != t.Role {
					return fmt.Errorf("only the task's role (%s), the dispatcher or the owner sets its check after merge", t.Role)
				}

				// The role's session that holds the task's hand-out sets it, as it closes it: an earlier one is late.
				t, st, err := a.hold(s, t, handoff, true)
				if err != nil {
					return err
				}

				if st.Late {
					return a.lateReport(s, t, "set", "", st)
				}

				if clear {
					if t.AfterMerge == nil {
						return fmt.Errorf("%s has no check after merge", t.ID)
					}

					t.AfterMerge = nil
					if err := s.Tasks.Put(t); err != nil {
						return err
					}

					s.Log(t.Role, "after-merge-cleared", t.ID, "")
					fmt.Fprintf(a.Out, "%s: check after merge cleared\n", t.ID)

					return nil
				}

				if t.Repo == "" || t.Branch == "" || t.Base == "" {
					return fmt.Errorf("%s has no branch of its own: a check after merge waits for a task's branch to be merged "+
						"(task new … --worktree)", t.ID)
				}

				if t.State == task.Dropped {
					return fmt.Errorf("%s is dropped: its branch will not be merged", t.ID)
				}

				am.By, am.Set = s.By, s.Now()

				// A merge or a deploy already found stands: a check set again keeps its window where it began.
				if old := t.AfterMerge; old != nil {
					am.Head, am.Merged = old.Head, old.Merged
					if old.Deploy == am.Deploy {
						am.Deployed = old.Deployed
					}
				}

				// The branch's head now, so that its merge is known even if the branch is gone before the ticker first looks.
				if am.Merged.IsZero() {
					ctx, cancel := context.WithTimeout(cmd.Context(), afterMergeGit)
					if head, err := worktree.BranchHead(ctx, t.Repo, t.Branch); err == nil && head != "" && head != t.Fork {
						am.Head = head
					}

					cancel()
				}

				t.AfterMerge = &am
				if err := s.Tasks.Put(t); err != nil {
					return err
				}

				s.Log(t.Role, "after-merge-set", t.ID, donecheck.Line(am.Check.Run)+" · "+afterMergeWhen(am))
				_ = os.Remove(s.Crew.Layout().AfterMerge()) // the next beat looks

				fmt.Fprintln(a.Out, afterMergeWords(t, am, s.Crew))

				return nil
			})
		},
	}

	c.Flags().StringVar(&window, "window", "", "how long after the merge (or the deploy) it runs: 24h (the default), 90m, 2d; at most 30d")
	c.Flags().StringVar(&deploy, "deploy", "", "the window starts at the first zmina task deployed <name> marked after the merge, not at the merge")
	c.Flags().StringVar(&timeout, "timeout", "", "how long it may run (default 2m, at most 5m)")
	c.Flags().IntVar(&envRC, "env-rc", 0, "an exit status (3-255) that says the check could not run (a tool missing, a service "+
		"down): no new task is made for it")
	c.Flags().BoolVar(&clear, "clear", false, "take the check away")
	c.Flags().BoolVar(&asJSON, "json", false, "JSON output (without a command)")
	handoffFlag(c, &handoff)

	return c
}

// afterMergeWhen is when a check after merge runs, in words: `24h after the merge`, `2d after the deploy web`.
func afterMergeWhen(am task.AfterMerge) string {
	after := "the merge"
	if am.Deploy != "" {
		after = "the deploy " + am.Deploy
	}

	return spanText(am.Span()) + " after " + after
}

// afterMergeWords is a check after merge in one line: `T-4: after merge, 1d after the merge: make probe · waits for the merge ·
// set by dispatcher (lead)`. A check the task's own role set is its author's exam of its own work: it is marked self-set, and
// its pass is shown as the author's own word, not as verified.
func afterMergeWords(t task.Task, am task.AfterMerge, c *crew.Crew) string {
	state := am.State(c.Location())
	self := ledger.SelfSet(am.By, t.Role, c.Dispatcher)

	if self && am.Ran != nil && am.Ran.Passed() {
		state += " (self-set: the author's own check, not verified)"
	}

	return fmt.Sprintf("%s: after merge, %s: %s · %s · set by %s", t.ID, afterMergeWhen(am), donecheck.Line(am.Check.Run), state,
		ledger.SetterWords(am.By, t.Role, c.Dispatcher))
}

// deployMarks are the named deploys zmina deployed marked: name to the times, newest last.
type deployMarks map[string][]time.Time

// readDeploys reads the marks; none when the file is not there or does not read.
func readDeploys(path string) deployMarks {
	m := deployMarks{}

	raw, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(raw, &m) != nil {
		return deployMarks{}
	}

	return m
}

// firstAfter is the first mark of a deploy at or after t; zero when there is none.
func (m deployMarks) firstAfter(name string, t time.Time) time.Time {
	for _, at := range m[name] {
		if !at.Before(t) {
			return at
		}
	}

	return time.Time{}
}

// deployedCommand is zmina deployed <name>: a deploy script's word that a named deploy is out. A check after merge that waits for
// it and whose branch is merged by then starts its window at this mark: it looks in git for those merges itself, so that a merge
// the ticker has not yet seen is in the deploy all the same. A check merged later starts at the first mark after its merge.
func (a *app) deployedCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "deployed <name>",
		Short: "Mark a named deploy as out: checks after merge that wait for it (task after-merge --deploy) start their window",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			if err := task.ValidDeploy(name); err != nil || name == "" {
				return fmt.Errorf("deploy %q: a name of letters, digits, dot, dash and underscore", name)
			}

			// What is merged now is in this deploy: looked up in git before the lock, which it does not hold that long.
			var (
				waiting []task.Task
				unread  []string
				view    reached.View
			)

			if err := a.ReadState(func(s *shift.Shift) error {
				tasks, bad, err := cli.TaskStore(s.Crew).ScanFiles()
				unread = rulework.UnreadableLedger(bad, nil)

				items, _, _ := cli.AskStore(s.Crew).Scan()
				view = reached.NewView(tasks, items)

				for _, t := range tasks {
					if am := t.AfterMerge; am.Pending() && am.Deploy == name && am.Deployed.IsZero() && t.State != task.Dropped {
						waiting = append(waiting, t)
					}
				}

				return err
			}); err != nil {
				return err
			}

			looked := time.Now()
			merged := afterMergeMergedNow(cmd.Context(), view, waiting)

			return a.WithState(func(s *shift.Shift) error {
				path := s.Crew.Layout().Deploys()
				m := readDeploys(path)
				now := s.Now()

				marks := append(m[name], now)
				m[name] = marks[max(0, len(marks)-deploysKept):]

				raw, err := json.MarshalIndent(m, "", "  ")
				if err != nil {
					return err
				}

				if err := fsx.WriteFile(path, append(raw, '\n'), 0o600); err != nil {
					return err
				}

				s.Log("", "deployed", "", name)
				_ = os.Remove(s.Crew.Layout().AfterMerge())

				fmt.Fprintf(a.Out, "deployed %s at %s\n", name, now.In(s.Crew.Location()).Format("15:04"))

				// The deploy is out all the same; a check in a file that did not read is not started by it, and is said.
				if len(unread) > 0 {
					fmt.Fprintf(a.Out, "not read, so their checks after merge are not in this deploy: %s\n", strings.Join(unread, ", "))
				}

				for _, w := range merged {
					a.afterMergeDeployed(s, w, looked, now)
				}

				return nil
			})
		},
	}
}

// afterMergeSeen is a check after merge whose task's work a look found in its line: the check as it was read, the head judged, and
// the landing it saw when the task had no record of one yet.
type afterMergeSeen struct {
	id             string
	set            time.Time
	head           string
	reached, stale *task.Reached
}

// afterMergeMergedNow is which of these tasks' work is in its line now: by its landing's record, else as seeReached sees it in
// git, each bounded; one git cannot read is left out.
func afterMergeMergedNow(parent context.Context, v reached.View, tasks []task.Task) []afterMergeSeen {
	if len(tasks) == 0 {
		return nil
	}

	ctx, cancel := context.WithTimeout(parent, afterMergeGit)
	defer cancel()

	var out []afterMergeSeen

	for _, t := range tasks {
		am := t.AfterMerge
		if !am.Merged.IsZero() {
			out = append(out, afterMergeSeen{id: t.ID, set: am.Set, head: am.Head})

			continue
		}

		r, _, stale, err := reached.Now(ctx, v, t, "ticker", time.Now())
		if err != nil || r == nil {
			continue
		}

		w := afterMergeSeen{id: t.ID, set: am.Set, head: r.Head}
		if r != t.Reached {
			w.reached, w.stale = r, stale
		}

		out = append(out, w)
	}

	return out
}

// afterMergeDeployed starts the window of one check at the deploy marked at mark, under the lock, unless the check was set again
// or started meanwhile. A merge not yet recorded is recorded as found at looked, and a landing seen with it as the task's.
func (a *app) afterMergeDeployed(s *shift.Shift, w afterMergeSeen, looked, mark time.Time) {
	reached.Keep(s, w.id, w.reached, w.stale)

	t, err := s.Tasks.Get(w.id)
	if err != nil || !t.AfterMerge.Pending() || !t.AfterMerge.Set.Equal(w.set) || !t.AfterMerge.Deployed.IsZero() {
		return
	}

	am := *t.AfterMerge
	if am.Merged.IsZero() {
		am.Merged, am.Head = looked, w.head
	}

	am.Deployed = mark

	t.AfterMerge = &am
	if s.Tasks.Put(t) == nil {
		s.Log(t.Role, "after-merge-deployed", t.ID, am.Deploy+", due "+am.Due().In(s.Crew.Location()).Format("2 Jan 15:04"))
	}
}

// afterMergeFound is what the beat's look found of one task's check: the check as it now stands, and whether it changed.
type afterMergeFound struct {
	id             string
	set            time.Time
	am             task.AfterMerge
	line           string
	reached, stale *task.Reached
}

// afterMergeBeat runs the checks after merge that are due: with no state lock it reads the ledger (when the marker says it is time),
// looks in git for the merges it waits for, and runs the checks whose window has passed; then, under the lock, it records what it
// found and makes a new task for the same role for each check that failed. A check that could not run (exit 126 or 127, its
// --env-rc) is told to the dispatcher and makes no task. The pass holds a lock of its own from its read to its record, so a beat
// that overlaps it runs none of its checks again; a signal to the ticker ends the check that runs (its process group), records
// the rest, and is then let end the ticker. It fails nothing: what goes wrong is a line of the beat's output.
func (a *app) afterMergeBeat(now time.Time) {
	var (
		c       *crew.Crew
		pending []task.Task
		look    []task.Task
		view    reached.View
		unread  []string
		unlock  func()
	)

	if a.ReadState(func(s *shift.Shift) error {
		if !s.State.Stopped.IsZero() || s.Crew.IsRetired() {
			return nil
		}

		if readSweepMarker(s.Crew.Layout().AfterMerge()).NotBefore.After(now) {
			return nil
		}

		// Another pass runs: it has read the ledger, and this one would run what it runs.
		var err error
		if unlock, err = tryLockFile(s.Crew.Layout().AfterMergeLock()); err != nil {
			return nil //nolint:nilerr // busy: the pass that runs looks
		}

		c = s.Crew

		tasks, bad, err := cli.TaskStore(c).ScanFiles()
		if err != nil {
			return err
		}

		unread = rulework.UnreadableLedger(bad, nil)

		for _, t := range tasks {
			if t.AfterMerge.Pending() {
				pending = append(pending, t)
			}
		}

		// The accept items say which batch was taken in; a list that does not read finds no landing by a batch this pass.
		items, _, _ := cli.AskStore(c).Scan()
		view = reached.NewView(tasks, items)
		look = reached.Candidates(tasks, now)

		return nil
	}) != nil || c == nil {
		if unlock != nil {
			unlock()
		}

		return
	}

	defer unlock()

	ctx, stop := signalContext(cli.CheckSignals...)
	found, next := afterMergeLookAt(ctx, c, view, pending, now)

	lctx, lcancel := context.WithTimeout(ctx, afterMergeGit)
	landings := reached.Look(lctx, view, look, now)

	lcancel()

	sig := stop()

	m := readSweepMarker(c.Layout().AfterMerge())
	m.NotBefore = next
	m.write(c.Layout().AfterMerge())

	// A task file that did not read may hold a check: it is not looked at this pass, said once in the pass's lines.
	var lines []string
	if len(unread) > 0 {
		lines = append(lines, "after merge: not read, their checks not looked at: "+strings.Join(unread, ", "))
	}

	if len(found) > 0 || len(landings) > 0 {
		_ = a.WithState(func(s *shift.Shift) error {
			s.By = "ticker"

			for _, l := range landings {
				reached.Keep(s, l.ID, l.R, nil)
			}

			for _, f := range found {
				if line := a.afterMergeRecord(s, f); line != "" {
					lines = append(lines, line)
				}
			}

			return nil
		})
	}

	a.PrintTick(lines)

	if sig != nil {
		unlock()
		raise(sig)
	}
}

// afterMergeLookAt is the look with no state lock: for each pending check, its merge (the task's landing as recorded, else as
// seeReached sees it now) and deploy, and its run when due. It says when to look again: at the next check due, at most
// afterMergeLook on, and at once while checks wait for a beat with a run to spare or a run was cut short. Once ctx is done it starts
// nothing more.
func afterMergeLookAt(ctx context.Context, c *crew.Crew, v reached.View, pending []task.Task, now time.Time) ([]afterMergeFound, time.Time) {
	next := now.Add(afterMergeLook)
	deploys := readDeploys(c.Layout().Deploys())
	env := tmux.CleanEnv(os.Environ(), c.DropEnv)

	gctx, cancel := context.WithTimeout(ctx, afterMergeGit)
	defer cancel()

	var (
		found []afterMergeFound
		runs  int
	)

	for _, t := range pending {
		if ctx.Err() != nil {
			return found, now
		}

		am := *t.AfterMerge
		f := afterMergeFound{id: t.ID, set: am.Set}
		changed := false

		switch {
		case t.State == task.Dropped:
			am.Ended, changed = "the task was dropped", true
		case am.Merged.IsZero():
			// The record counts while it covers the branch: a task reopened and given more work is looked for again.
			r, head, stale, err := reached.Now(gctx, v, t, "ticker", now)
			if err != nil && ctx.Err() == nil {
				f.line = fmt.Sprintf("after merge %s: %s", t.ID, cli.RefusalReason(err))
			}

			if r != nil && r != t.Reached {
				f.reached, f.stale = r, stale
			}

			if r != nil && r.Head != "" {
				head = r.Head
			}

			if head != "" && head != am.Head {
				am.Head, changed = head, true
			}

			if r != nil {
				am.Merged, changed = now, true
			}
		}

		if !am.Merged.IsZero() && am.Deploy != "" && am.Deployed.IsZero() {
			if d := deploys.firstAfter(am.Deploy, am.Merged); !d.IsZero() {
				am.Deployed, changed = d, true
			}
		}

		if due := am.Due(); !due.IsZero() && am.Ended == "" {
			switch {
			case due.After(now):
				if due.Before(next) {
					next = due
				}
			case runs < afterMergeRuns && ctx.Err() == nil:
				runs++

				res := donecheck.Run(ctx, afterMergeSpec(am.Check), t.Repo, env)
				if res.Interrupted {
					// Cut short by a signal: not a result; the next beat runs it again.
					next = now
				} else {
					am.Ran, changed = &res, true
				}
			default:
				next = now
			}
		}

		if changed || f.line != "" || f.reached != nil {
			f.am = am
			found = append(found, f)
		}
	}

	return found, next
}

// tryLockFile takes the lock at path without waiting; errBusy when another process holds it. The func lets it go; once is enough,
// and a second call does nothing.
func tryLockFile(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()

		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errBusy
		}

		return nil, err
	}

	var once sync.Once

	return func() {
		once.Do(func() {
			_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
			_ = f.Close()
		})
	}, nil
}

// errBusy is a lock another process holds.
var errBusy = errors.New("another pass is running")

// signalContext is a context one of sigs ends. Its stop stops listening and says which signal came, nil when none did: the caller,
// having ended what it ran in good order, raises it again (raise), so that the process ends by it as it would have.
func signalContext(sigs ...os.Signal) (context.Context, func() os.Signal) {
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan os.Signal, 1)
	done := make(chan struct{})
	exited := make(chan struct{})
	got := make(chan os.Signal, 1)

	signal.Notify(ch, sigs...)

	go func() {
		defer close(exited)

		select {
		case sig := <-ch:
			got <- sig

			cancel()
		case <-done:
		}
	}()

	return ctx, func() os.Signal {
		signal.Stop(ch)
		close(done)
		<-exited
		cancel()

		select {
		case sig := <-got:
			return sig
		case sig := <-ch:
			return sig
		default:
			return nil
		}
	}
}

// raiseWait is how long raise waits for the signal it sent to end the process before it ends the process itself.
const raiseWait = time.Second

// raise sends sig to this process again, its handling given back to the default, and does not return: the signal reaches a
// Go process on another thread a while after the kill, and the caller going on meanwhile would run what the signal stops
// (the rest of the tick) and could end with 0. Should the signal not have ended the process within raiseWait, it ends with
// 128+sig, as a shell reports a process a signal ended.
func raise(sig os.Signal) {
	n, ok := sig.(syscall.Signal)
	if !ok {
		return
	}

	signal.Reset(n)

	_ = syscall.Kill(os.Getpid(), n)

	time.Sleep(raiseWait)
	os.Exit(128 + int(n))
}

// afterMergeSpec is the check as the beat runs it: its own timeout within afterMergeMaxTimeout, afterMergeTimeout when it names none.
func afterMergeSpec(s donecheck.Spec) donecheck.Spec {
	limit := afterMergeTimeout
	if s.Timeout != "" {
		limit = min(s.Limit(), afterMergeMaxTimeout)
	}

	s.Timeout = limit.String()

	return s
}

// afterMergeRecord records under the lock what the look found of one task's check, unless the check was set again or taken away
// meanwhile; a failed run makes the new task first. It says the line for the beat's output.
func (a *app) afterMergeRecord(s *shift.Shift, f afterMergeFound) string {
	// What the look saw of the landing is the task's whatever became of its check: written where there is none, or over the
	// stale one the look set aside.
	reached.Keep(s, f.id, f.reached, f.stale)

	t, err := s.Tasks.Get(f.id)
	if err != nil || t.AfterMerge == nil || !t.AfterMerge.Pending() || !t.AfterMerge.Set.Equal(f.set) {
		return f.line
	}

	// What was found meanwhile under the lock (zmina deployed starts a window) stands where the look found nothing.
	am, cur := f.am, t.AfterMerge
	if am.Merged.IsZero() {
		am.Merged = cur.Merged
	}

	if am.Deployed.IsZero() {
		am.Deployed = cur.Deployed
	}

	loc := s.Crew.Location()
	line := f.line

	switch {
	case am.Ended != "":
		s.Log(t.Role, "after-merge-ended", t.ID, am.Ended)
	case am.Ran != nil && am.Ran.Passed():
		// The author's own check passing is its word, not a verification: the log says so.
		self := ""
		if ledger.SelfSet(am.By, t.Role, s.Crew.Dispatcher) {
			self = " (self-set by " + am.By + ")"
		}

		s.Log(t.Role, "after-merge-passed", t.ID, donecheck.Line(am.Check.Run)+self)
		line = fmt.Sprintf("after merge %s: passed (%s)%s", t.ID, donecheck.Line(am.Check.Run), self)
	case am.Ran != nil && am.Ran.Environment():
		s.Log(t.Role, "after-merge-env", t.ID, am.Ran.Fault())
		s.AddNotes([]string{fmt.Sprintf("%s: the check after merge could not run, so nothing was judged: %s (%s): zmina task after-merge %s",
			t.ID, donecheck.Line(am.Ran.Fault()), donecheck.Line(am.Check.Run), t.ID)})
		line = fmt.Sprintf("after merge %s: could not run: %s", t.ID, am.Ran.Fault())
	case am.Ran != nil:
		why := am.Ran.Failure(afterMergeSpec(am.Check).Limit())
		follow, ferr := a.afterMergeFollowUp(s, t, am, why)
		am.FollowUp = follow.ID

		detail := donecheck.Line(am.Check.Run) + ": " + why
		if follow.ID != "" {
			detail += "; " + follow.ID + " for " + follow.Role
		}

		s.Log(t.Role, "after-merge-failed", t.ID, detail)
		line = fmt.Sprintf("after merge %s: failed, %s", t.ID, detail)

		if ferr != nil {
			s.AddNotes([]string{fmt.Sprintf("%s: the check after merge failed (%s), and no task was made for it: %s", t.ID, why, cli.RefusalReason(ferr))})
			line += ": no task: " + cli.RefusalReason(ferr)
		}
	case !am.Merged.IsZero() && t.AfterMerge.Merged.IsZero():
		s.Log(t.Role, "after-merge-merged", t.ID, "due "+am.Due().In(loc).Format("2 Jan 15:04"))
	}

	t.AfterMerge = &am
	if err := s.Tasks.Put(t); err != nil {
		return fmt.Sprintf("after merge %s: %s", t.ID, cli.RefusalReason(err))
	}

	return line
}

// afterMergeFollowUp makes the task a failed check after merge asks for: for the same role (its base, a copy being gone by then; a
// worker's lead, throughLead), in
// the same repository, with its own worktree when the first had one, linked to it. It is made the way task new makes one, and handed
// out at once when the role is up.
func (a *app) afterMergeFollowUp(s *shift.Shift, t task.Task, am task.AfterMerge, why string) (task.Task, error) {
	role := route.Base(t.Role)

	asked := fmt.Sprintf("The check after merge of %s failed: `%s` %s, run %s (%s). Find why the change did not hold, and fix it; "+
		"the earlier task: zmina task show %s.", t.ID, donecheck.Line(am.Check.Run), why,
		am.Ran.At.In(s.Crew.Location()).Format("2 Jan 15:04"), afterMergeWhen(am), t.ID)
	if tail := strings.TrimSpace(am.Ran.Output); tail != "" {
		asked += "\n\nWhat it printed (the end):\n" + tail
	}

	role, asked = throughLead(s, role, asked)

	pick, err := a.pickRole(s, cli.RouteAsk{}, false, "check after merge of "+t.ID, []string{role, asked})
	if err != nil {
		return task.Task{}, err
	}

	title := "Check after merge of " + t.ID + " failed"
	if t.Title != "" {
		title += ": " + t.Title
	}

	made, pane, err := a.openTask(s, pick, ledger.NewTask{
		Asked: asked, Title: title, Project: t.Project, URL: t.URL, Refs: t.Refs, Repo: t.Repo, Worktree: t.Worktree != "", Base: t.Base,
		Note: "check after merge of " + t.ID + " failed", AfterMergeOf: t.ID, Works: t.Works,
	})
	if err != nil {
		return made, err
	}

	if pane.State == tmux.Up {
		if made, err = a.handOut(s, made); err != nil {
			return made, err
		}

		return made, nil
	}

	a.assignTo(s, made, pane)

	return made, nil
}

// throughLead is the role zmina's own machinery (a failed check after merge, a scout's news) files work of role for, with what it
// asks: a worker (a role with lead:) takes work only through its lead, so the task is the lead's, told whose work it is and to
// hand it on; any other role, and asked, as they are.
func throughLead(s *shift.Shift, role, asked string) (string, string) {
	lead := s.Crew.LeadOf(role)
	if lead == "" {
		return role, asked
	}

	return lead, asked + "\n\n(This is work for " + route.Base(role) + ", which works under you: hand it on with zmina task new " +
		route.Base(role) + ", or do it yourself.)"
}
