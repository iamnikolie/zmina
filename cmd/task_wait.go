package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/message"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
)

// Ask and wait: zmina task new <role>[@<node>] "<question>" --wait <duration> files the task as it always does, then holds the
// command until the task is closed (done, dropped or parked) or the wait runs out, and prints the task's answer, its result or
// the note it was closed with. The wait holds no lock: each look reads the task's file (a task of this node), or the record of
// the request this node keeps (a task on another node: the request's receipt and outcomes fill it, and the command brings them
// by a short round with that node of its own, as task new does to hand the request over), and then sleeps. A task on another node
// answers in its closure's outcome (mesh.TaskOutcome.Answer), which only the node that asked is sent: the filer reads nothing it
// did not file.

// taskWaitMax is the longest --wait: the wait is a command held open, not a queue.
const taskWaitMax = 30 * time.Minute

// The exit codes of a wait that did not end in a closed task: 124 is what timeout(1) and zmina rules wait say for a wait that ran
// out; 130 is a wait its caller stopped (Ctrl-C). The task is as it was filed in both.
const (
	taskWaitTimedOut = 124
	taskWaitStopped  = 130
)

// The pace of a wait: the first look after taskWaitFirst, each next one after twice as long, never past taskWaitLast; a task on
// another node is also asked of that node, by a round of at most taskWaitRound, taskWaitSync after the last one ended. Variables
// so a test makes them short.
var (
	taskWaitFirst = 2 * time.Second
	taskWaitLast  = 15 * time.Second
	taskWaitSync  = 15 * time.Second
	taskWaitRound = 10 * time.Second
)

// Wait waits d on the clock, or until ctx is done: the fake clock of a test spends no time, and answers ctx.Err() after.
func (c *pollClock) Wait(ctx context.Context, d time.Duration) error {
	if c != nil && c.sleep != nil {
		c.sleep(d)

		return ctx.Err()
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// parseTaskWait checks --wait before anything is made: a duration of at most taskWaitMax, and nothing that has no task to wait on.
func parseTaskWait(o *taskNewOpts) error {
	switch {
	case o.wait < 0:
		return fmt.Errorf("--wait %s: a duration of zero or more (0 does not wait)", o.wait)
	case o.wait > taskWaitMax:
		return fmt.Errorf("--wait %s: at most %s; for longer, ask without --wait and read the result when it comes", o.wait, taskWaitMax)
	case o.wait == 0:
		return nil
	case o.asJSON:
		return errors.New("--wait prints the answer, --json the task: use one")
	case o.loop:
		return errors.New("--wait waits for a task now, and loop work may not be made: use one")
	}

	return nil
}

// taskAnswer is what a closed task answers: the sections of its result that say something, each named and whole, else the note it
// was closed with; "" when it has neither. A result that does not read is err, and the note answers in its place.
func taskAnswer(stateDir string, t task.Task) (answer string, err error) {
	if t.Result != nil && t.Result.Revision != "" {
		d, lerr := record.Load(stateDir, "result", cli.RecordTask(t, "result", t.Result.Revision), t.Result.Revision)

		var parts []string

		if lerr == nil {
			for _, sec := range d.Shape.Sections {
				if v := strings.TrimSpace(d.Values[sec.Name]); v != "" {
					parts = append(parts, sec.Name+":\n"+v)
				}
			}
		} else {
			err = fmt.Errorf("the result of %s does not read: %w", t.ID, lerr)
		}

		if len(parts) > 0 {
			return strings.Join(parts, "\n\n"), nil
		}
	}

	if t.Closed != nil {
		return strings.TrimSpace(t.Closed.Note), err
	}

	return "", err
}

// waitSignals are what stops a wait: the task stays as it is.
var waitSignals = []os.Signal{os.Interrupt, syscall.SIGTERM}

// waitLoop runs look now and again after each pause of the pace until it says it is done, span has passed on the clock (the
// timeout) or ctx ends (stopped). No lock is held across a pause.
func (a *app) waitLoop(ctx context.Context, span time.Duration, look func() (done bool, err error)) (timedOut bool, err error) {
	deadline := a.clock.Now().Add(span)
	step := taskWaitFirst

	for {
		done, err := look()
		if done || err != nil {
			return false, err
		}

		left := deadline.Sub(a.clock.Now())
		if left <= 0 {
			return true, nil
		}

		if err := a.clock.Wait(ctx, min(step, left)); err != nil {
			return false, err
		}

		step = min(step*2, taskWaitLast)
	}
}

// waitStopped is the end of a wait its caller stopped, or whose context ended.
func waitStopped(err error, left string) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return &cli.ExitError{Code: taskWaitStopped, Msg: "stopped waiting: " + left}
	}

	return err
}

// waitTask waits for task id of the crew at path, made on this node, to close, then prints its answer. No lock is held: each look
// reads the task's file.
func (a *app) waitTask(parent context.Context, path, id string, span time.Duration) error {
	c, err := crew.Load(path)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(parent, waitSignals...)
	defer stop()

	tasks := cli.TaskStore(c)

	var t task.Task

	fmt.Fprintf(a.Err, "zmina: waiting up to %s for %s to close (Ctrl-C stops the wait, the task stays as it is)\n", span, id)

	timedOut, err := a.waitLoop(ctx, span, func() (bool, error) {
		var gerr error
		if t, gerr = tasks.Get(id); gerr != nil {
			return false, gerr
		}

		return !t.State.Active(), nil
	})

	later := fmt.Sprintf("%s stays as it is; read it when it closes: zmina task result %s --full (zmina task show %s for where it is)",
		id, id, id)

	switch {
	case timedOut:
		return &cli.ExitError{Code: taskWaitTimedOut, Msg: fmt.Sprintf("no answer in %s: %s is still %s with %s; %s", span, id, t.State, t.Role, later)}
	case err != nil:
		return waitStopped(err, later)
	}

	answer, aerr := taskAnswer(c.StateDir(), t)

	return a.saidClosed(id+" on this node", t.Role, string(t.State), answer, aerr, t.Closed)
}

// saidClosed prints what a closed task answered: the answer on stdout, and on stderr what is not an answer (a task that did not end done,
// an answer that is empty, a result that did not read). A task closed as dropped or parked is a closed task, and exit 0.
func (a *app) saidClosed(what, role, state, answer string, aerr error, closed *task.Closure) error {
	if aerr != nil {
		fmt.Fprintln(a.Err, "zmina: "+aerr.Error())
	}

	if answer != "" {
		fmt.Fprintln(a.Out, answer)
	}

	by := ""
	if closed != nil && closed.By != "" {
		by = " by " + closed.By
		if closed.By == "hand" {
			by = " by the owner's hand"
		}
	}

	switch {
	case state != string(task.Done):
		fmt.Fprintf(a.Err, "zmina: %s was %s%s, not done\n", what, state, by)
	case answer == "":
		fmt.Fprintf(a.Err, "zmina: %s is done, with no result and no note: %s said nothing to print\n", what, role)
	}

	return nil
}

// waitAcross waits for the task a request x asked of another node to close there, then prints its answer. The look reads the
// record this node keeps of the request, which the node's receipts and outcomes fill; between looks the command runs a round with
// that node itself (every taskWaitSync), as zmina node sync does, so the answer is not left to the ticker's next minute.
func (a *app) waitAcross(parent context.Context, path string, x *cli.AcrossLine, span time.Duration) error {
	c, err := crew.Load(path)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(parent, waitSignals...)
	defer stop()

	var (
		store  = cli.CrewLineStore(c)
		id     = x.Rec.RequestID
		rec    message.CrewLineOut
		synced = a.clock.Now()
		fails  int
		quiet  = a.copy()
	)

	quiet.Out, quiet.Err = io.Discard, io.Discard

	// handAcross has just run a round with a node it has an address for; a node reached only through others had none.
	if len(cli.PeerOf(x.Me, x.Node).Addrs) == 0 {
		synced = time.Time{}
	}

	read := func() (bool, error) {
		var err error
		if rec, err = store.LoadOut(id); err != nil {
			return false, fmt.Errorf("the request %s: %w", id, err)
		}

		return rec.Rejected != nil || rec.Closure != nil, nil
	}

	// A round that fails is the ticker's to make good, a minute on; one that keeps failing is said once, with why.
	failed := func(err error) {
		if ctx.Err() != nil {
			return
		}

		if fails++; fails == 2 {
			fmt.Fprintf(a.Err, "zmina: the rounds with %s keep failing (%v): the answer comes only with the ticker's sync, if that reaches it\n",
				x.Node, err)
		}
	}

	fmt.Fprintf(a.Err, "zmina: waiting up to %s for %s on %s to close the task (request %s; Ctrl-C stops the wait, the task stays as it is)\n",
		span, x.Rec.ToRole, x.Node, id)

	timedOut, err := a.waitLoop(ctx, span, func() (bool, error) {
		if done, err := read(); done || err != nil {
			return done, err
		}

		if a.clock.Now().Sub(synced) < taskWaitSync {
			return false, nil
		}

		if me, err := cli.OpenNode(); err != nil {
			failed(err)
		} else if err := quiet.waitRound(ctx, me, x.Node); err != nil {
			failed(err)
		} else {
			fails = 0
		}

		synced = a.clock.Now()

		return read()
	})

	far := ""
	if rec.Created != nil {
		far = rec.Created.TaskID
	}

	later := fmt.Sprintf("request %s stays as it is; the answer is kept here for a year after the task closes: zmina lines receipts show %s", id, id)
	if far != "" {
		later += fmt.Sprintf(" (zmina task show %s/%s --full reads it there)", x.Node, far)
	}

	switch {
	case timedOut:
		state := "not made there yet"
		if far != "" {
			state = far + " is still open"
		}

		return &cli.ExitError{Code: taskWaitTimedOut, Msg: fmt.Sprintf("no answer in %s: %s on %s: %s; %s", span, x.Rec.ToRole, x.Node, state, later)}
	case err != nil:
		return waitStopped(err, later)
	case rec.Rejected != nil:
		return fmt.Errorf("%s on %s refused the task, so none is made: %s", x.Rec.ToRole, x.Node, rejectedWhy(rec.Rejected.Reason))
	}

	o := rec.Closure

	return a.saidClosed(txt.IfEmpty(o.TaskID, far)+" on "+x.Node, x.Rec.ToRole, o.Event, mesh.PlainText(strings.TrimSpace(o.Answer)), nil, nil)
}

// waitRound is one round of a wait on a task of node: a session with node (or, when this node knows no address of its own for it,
// with each peer that has one, a relay among them carrying for it), at most taskWaitRound long, that takes what node reported and
// hands what is for it, as task new's hand-over does. It takes no sync lock and does not stamp the node's last sync: the ticker's
// own round, paced by that stamp, is neither skipped nor late for the wait. It fails when no session went through, with why.
func (a *app) waitRound(ctx context.Context, me *mesh.Node, node string) error {
	only := node
	if len(cli.PeerOf(me, node).Addrs) == 0 {
		only = ""
	}

	ctx, cancel := context.WithTimeout(ctx, taskWaitRound)
	defer cancel()

	me.CrewLines = a.crewLinesFrom()
	me.OrgLines = true

	var why []string

	for _, s := range me.Sync(ctx, a.Transport(), []mesh.Discovery{mesh.Book{Node: me}}, a.deliverFrom(), only, taskWaitRound, 0, time.Now) {
		if s.Err == nil {
			return nil
		}

		why = append(why, strings.TrimSpace(s.Peer+": "+s.Err.Error()))
	}

	if len(why) == 0 {
		return fmt.Errorf("no peer with an address to reach %s through", node)
	}

	return errors.New(strings.Join(why, "; "))
}
