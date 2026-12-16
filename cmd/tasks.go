package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/reached"
	"github.com/iamnikolie/zmina/internal/review"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/workops"
)

func init() { register(groupDispatcher, (*app).taskCommand) }

func (a *app) taskCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "task",
		Short: "The work ledger: who holds what, kept outside any session's memory",
	}

	c.AddCommand(a.taskNewCommand(), a.taskLsCommand(), a.taskShowCommand(), a.taskSetCommand(),
		a.taskCloseCommand("done", task.Done), a.taskCloseCommand("drop", task.Dropped), a.taskParkCommand(),
		a.taskGCCommand(), a.taskForCommand(), a.taskRelocateCommand(), a.taskHandoffCommand(), a.taskRecordCommand("result"), a.taskRecordCommand("checkpoint"), a.taskAcceptCommand(), a.taskAfterMergeCommand(), a.deployedCommand(), a.taskLandCommand(), a.taskReachedCommand())

	return c
}

// taskNewOpts is what task new's flags and arguments came to: the flags fill it, parseTaskNew checks it and finishes the
// task's check and class, and createTaskNew makes the task from it.
type taskNewOpts struct {
	n       ledger.NewTask
	ask     routeAsk
	asJSON  bool
	routed  bool
	loop    bool
	because string
	class   string
	check   checkFlags
	works   []string
	// wait is how long the command holds for the task to close (--wait, 0: it does not); made is the task made on this node and
	// crewPath the crew it was made in, for the wait to read.
	wait     time.Duration
	made     string
	crewPath string
	// unwaited says why a task made for a --wait is not waited for: nobody holds it yet.
	unwaited string
}

func (a *app) taskNewCommand() *cobra.Command {
	var o taskNewOpts

	c := &cobra.Command{
		Use:   "new [<role>] <asked...>",
		Short: "Record a task handed to a role (--repo, --worktree: its own git worktree and branch; --route: the routes pick the role)",
		Example: `  zmina task new alex "Add a --json flag to ls"
  zmina task new alex --repo acme --worktree --title "Add --json to ls" "Add a --json flag to ls"
  zmina task new --route --kind code --project acme "Fix the login redirect"
  zmina task new alex@beta "How many rows has the sales table?" --wait 10m   # blocks, prints alex's result; exit 124: no answer in time`,
		Args: func(cmd *cobra.Command, args []string) error {
			switch {
			case o.routed && len(args) < 1:
				return errors.New("--route picks the role: zmina task new --route [flags] <asked...>")
			case !o.routed && len(args) < 2:
				return fmt.Errorf("requires at least 2 arg(s), only received %d", len(args))
			}

			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.parseTaskNew(cmd, args, &o); err != nil {
				return err
			}

			return a.createTaskNew(cmd, args, &o)
		},
	}

	c.Flags().StringVar(&o.n.Repo, "repo", "", "repository: a directory under the crew's dir, or a path")
	c.Flags().BoolVar(&o.n.Worktree, "worktree", false, "give the task its own git worktree and branch zmina/<id>")
	c.Flags().StringVar(&o.n.Base, "base", "", "branch or commit the worktree starts from (default: the repo's "+
		"current branch)")
	c.Flags().StringVar(&o.n.Note, "note", "", "a note")
	c.Flags().StringVar(&o.n.Title, "title", "", "the work in one short plain sentence, in the owner's language")
	c.Flags().StringVar(&o.n.Project, "project", "", "the project or product it is for (default: the repo's dir name)")
	c.Flags().StringVar(&o.n.URL, "url", "", "the live thing to look at")
	c.Flags().StringArrayVar(&o.n.Refs, "ref", nil, "the key of a thing the work is about (an MR, an issue, a question, a "+
		"thread), one word; repeat the flag for each: zmina task for <ref> finds the task by it")
	c.Flags().Float64Var(&o.n.Budget, "budget", 0, "what the task may cost, API-equivalent dollars: past it the "+
		"ticker tells the dispatcher")
	c.Flags().StringVar(&o.class, "class", "", "what the work is worth against its plan's pace: urgent (never waits on pace), "+
		"normal (the default) or background (the default of --loop): see Limits")
	c.Flags().BoolVar(&o.routed, "route", false, "the crew file's routes pick the role (leave <role> out): see zmina route")
	c.Flags().BoolVar(&o.loop, "loop", false, "loop work, as a cron or script makes it: not made (exit 0, \"not made: …\") while the role's "+
		"plan is spent ahead of the weekly pace (zmina limits); a role with pace: off, or limits pace: off, is not paced")
	c.Flags().StringVar(&o.because, "because", "", "why this role, when it is not the one the routes name (a role picked by hand)")
	c.Flags().StringArrayVar(&o.n.Criteria, "criteria", nil, "what must be true for the task to count as finished, one line; "+
		"repeat the flag for each criterion (the handoff packet carries them)")
	o.check.flags(c)
	o.ask.flags(c)
	c.Flags().BoolVar(&o.asJSON, "json", false, "JSON output")
	c.Flags().DurationVar(&o.wait, "wait", 0, "ask and wait: hold until the task is closed, then print its result (or the note it was "+
		"closed with); the wait runs out after this long (at most 30m), exit 124, the task as it is; 0 does not wait")
	c.Flags().StringArrayVar(&o.works, "work", nil, "the work the task is a step of: W-<n>, <crew>/W-<n> or <node>/<crew>/W-<n> "+
		"(repeatable; default: the works of the task its filer holds; - for none)")

	return c
}

// parseTaskNew checks task new's flags and arguments before the state is touched and finishes the options: the task's
// check and its class.
func (a *app) parseTaskNew(cmd *cobra.Command, args []string, o *taskNewOpts) error {
	if err := o.ask.checkBranch(); err != nil {
		return err
	}

	if err := parseTaskWait(o); err != nil {
		return err
	}

	if !o.routed {
		if err := a.taskForAnotherCrew(args[0], strings.Join(args[1:], " ")); err != nil {
			cmd.SilenceUsage = true

			return err
		}
	}

	spec, cleared, err := o.check.spec(cmd)
	if err != nil {
		return err
	}

	if cleared {
		return errors.New("a new task has no check to clear")
	}

	o.n.Check = spec

	// Loop work is background work unless --class says otherwise.
	if o.class == "" && o.loop {
		o.class = string(task.Background)
	}

	if o.class != "" {
		cl, err := task.ParseClass(o.class)
		if err != nil {
			return err
		}

		o.n.Class = cl
	}

	return nil
}

// createTaskNew records the task parseTaskNew checked: on this node, or asked of the node the role is placed on, which is
// handed over once the crew lock is let go. With --wait it then holds until the task is closed and prints its answer.
func (a *app) createTaskNew(cmd *cobra.Command, args []string, o *taskNewOpts) error {
	maker := a

	// The answer is all that stdout holds of a command that waits for it: what it says of the task it files goes to stderr.
	if o.wait > 0 {
		quiet := a.copy()
		quiet.Out = a.Err
		maker = &quiet
	}

	across, err := maker.makeTaskNew(cmd, args, o)

	// Handed over once the crew lock is let go: the same session may bring a receipt for this crew.
	if err == nil && across != nil {
		maker.handAcross(cmd.Context(), across)
	}

	switch {
	case err != nil || o.wait == 0:
		return err
	case o.unwaited != "":
		return errors.New(o.unwaited)
	case across != nil:
		return a.waitAcross(cmd.Context(), o.crewPath, across, o.wait)
	case o.made != "":
		return a.waitTask(cmd.Context(), o.crewPath, o.made, o.wait)
	}

	return nil
}

// makeTaskNew makes the task, under the crew lock: on this node, or the request for the node the role is placed on, which it
// returns to be handed over once the lock is let go.
func (a *app) makeTaskNew(cmd *cobra.Command, args []string, o *taskNewOpts) (*acrossLine, error) {
	var across *acrossLine

	err := a.WithState(func(s *shift.Shift) error {
		o.crewPath = s.Crew.Path

		if !o.routed {
			// A role of this crew named with its crew, or with its node and crew: the role, or its copy on that node.
			if own, ok := a.ownRoleTarget(s, args[0]); ok {
				args[0] = own
			}

			// A role's old name (was:) is the role.
			args[0] = s.Crew.Canonical(args[0])

			x, err := a.taskNewAway(s, cmd, args, o)
			if err != nil {
				return err
			}

			if x != nil {
				across = x

				return nil
			}
		}

		err := a.taskNewHere(s, args, o)

		// The routes picked a seat the crew file places on another node: the task is asked of that node, as task new <role> asks
		// it, never told to a dispatcher to pass on.
		var tell *routeTellError
		if o.routed && o.ask.branch == "" && errors.As(err, &tell) && tell.d.AwaySeat != "" {
			seat := tell.d.AwaySeat

			x, xerr := a.taskAcross(s, cmd, seat, "", strings.Join(args, " "), s.PlacedAway(seat), o.n)
			if xerr != nil {
				return fmt.Errorf("the routes pick %s (%s): %w", seat, tell.d.Headline(), xerr)
			}

			if x != nil {
				across = x

				return nil
			}
		}

		return err
	})

	return across, err
}

// taskNewAway asks the task of another node's ledger when the crew file places the role there (a copy of it, or the whole
// role): it returns what to hand over once the lock is let go. It returns nil for a role on this node, and sets args[0] to the
// role without its node.
func (a *app) taskNewAway(s *shift.Shift, cmd *cobra.Command, args []string, o *taskNewOpts) (*acrossLine, error) {
	// A role the crew file places on another node of the crew: the task is asked of that node's ledger, signed,
	// from the calling role, and made there by its ticker; its id comes back as a receipt.
	// role@node: one node's copy of a role. Another node's is asked as below; this node's is the bare name.
	role, at, err := s.CopyAt(args[0])
	if err != nil {
		return nil, err
	}

	if at != "" && o.ask.branch != "" {
		return nil, fmt.Errorf("a review of a branch is filed on the node that has the branch, not asked of %s", args[0])
	}

	if at != "" {
		x, err := a.taskAcross(s, cmd, role, at, strings.Join(args[1:], " "), s.AwayCopy(role, at), o.n)
		if err != nil {
			return nil, err
		}

		if x == nil {
			return nil, errors.New(s.AwayCopy(role, at))
		}

		return x, nil
	}

	args[0] = role

	if line := s.PlacedAway(args[0]); line != "" {
		if o.ask.branch != "" {
			return nil, fmt.Errorf("a review of a branch is filed on the node that has the branch: %s", line)
		}

		x, err := a.taskAcross(s, cmd, args[0], "", strings.Join(args[1:], " "), line, o.n)
		if err != nil {
			return nil, err
		}

		if x == nil {
			return nil, errors.New(line)
		}

		return x, nil
	}

	return nil, nil
}

// taskNewHere makes the task on this node: the role is picked, the task recorded, handed out and said.
func (a *app) taskNewHere(s *shift.Shift, args []string, o *taskNewOpts) error {
	pick, err := a.taskNewPick(s, args, o)
	if err != nil {
		return err
	}

	if o.wait > 0 && pick.role == s.By {
		return fmt.Errorf("--wait: %s would wait for its own task, and nothing else is there to close it: give it to another role, "+
			"or leave --wait out", pick.role)
	}

	if stop, err := a.taskNewPaced(s, pick, o); stop || err != nil {
		return err
	}

	t, pane, stop, err := a.taskNewOpen(s, pick, o)
	if stop || err != nil {
		return err
	}

	return a.taskNewHandOut(s, pick, o, t, pane)
}

// taskNewPick picks the role for the task: the review of a branch is read first, and the routes or the name given pick.
func (a *app) taskNewPick(s *shift.Shift, args []string, o *taskNewOpts) (rolePick, error) {
	o.ask.repo, o.ask.project = o.n.Repo, o.n.Project

	if err := a.refuseHandReview(s, o.ask); err != nil {
		return rolePick{}, err
	}

	// A review of a whole branch is of its head now, read by zmina, never named by the filer.
	if o.ask.branch != "" {
		if err := branchReview(s, &o.n, o.ask.branch); err != nil {
			return rolePick{}, err
		}

		o.ask.repo = o.n.Repo
	}

	return a.pickRole(s, o.ask, o.routed, o.because, args)
}

// taskNewPaced settles the task's pace for the role picked. It says stop when the loop work is not made, the reason said.
func (a *app) taskNewPaced(s *shift.Shift, pick rolePick, o *taskNewOpts) (stop bool, err error) {
	// Loop work (a cron's, a script's) is made only while its class goes at its role's plan's pace; other work whose class
	// waits is made waiting for the pace (task.Paced), and not handed.
	cl := task.Task{Class: o.n.Class, By: s.By}.ClassOf()
	if o.loop {
		if why, waits := a.loopWaits(s, pick.role, cl); waits {
			if o.asJSON {
				return true, a.printJSON(map[string]any{"made": false, "why": why})
			}

			fmt.Fprintln(a.Out, "not made: "+why)

			return true, nil
		}
	} else {
		o.n.Paced = a.pacedFor(s, pick.role, cl)
	}

	return false, nil
}

// taskNewOpen records the task for the role picked, in the work it is a step of. It says stop when the task waits for the pace,
// said as the answer.
func (a *app) taskNewOpen(s *shift.Shift, pick rolePick, o *taskNewOpts) (t task.Task, pane tmux.Pane, stop bool, err error) {
	inheritedFrom := ""

	if o.n.Works, inheritedFrom, err = a.taskWorks(s, o.works); err != nil {
		return task.Task{}, tmux.Pane{}, false, err
	}

	t, pane, err = a.openTask(s, pick, o.n)
	if err != nil {
		return task.Task{}, tmux.Pane{}, false, err
	}

	o.made = t.ID

	// A task of no work (none given, none inherited, not - , not loop work, not a review) is a work of its own: what
	// the owner sees and receives is works.
	if len(t.Works) == 0 && len(o.works) == 0 && !o.loop && t.Review == nil {
		w, err := workops.WrapWork(s, t)
		if err != nil {
			return task.Task{}, tmux.Pane{}, false, err
		}

		t.Works = []string{w.ID}
		if err := cli.TaskStore(s.Crew).Put(t); err != nil {
			return task.Task{}, tmux.Pane{}, false, err
		}
	}

	if inheritedFrom != "" && !o.asJSON {
		fmt.Fprintf(a.Err, "%s is a step of %s, as %s is (--work - for none)\n", t.ID, strings.Join(t.Works, ", "), inheritedFrom)
	}

	if t.WaitsForPace() {
		if o.asJSON {
			return t, pane, true, a.printJSON(t)
		}

		// Held for the pace, it is in no role's hands: a wait on it would run out whatever the role does.
		if o.wait > 0 {
			o.made, o.unwaited = "", fmt.Sprintf("%s waits for the pace (%s) and no role has it yet, so nothing is waited for: it stays "+
				"filed; --class urgent is never held for the pace", t.ID, t.Paced.Why)
		}

		fmt.Fprintf(a.Out, "%s · %s · waits for pace: %s (zmina limits)\n", t.ID, t.Role, t.Paced.Why)

		return t, pane, true, nil
	}

	return t, pane, false, nil
}

// taskNewHandOut hands the recorded task to its role when it is up, starts a role that is down when the crew file says so,
// and prints the answer.
func (a *app) taskNewHandOut(s *shift.Shift, pick rolePick, o *taskNewOpts, t task.Task, pane tmux.Pane) error {
	var err error

	if pane.State == tmux.Up {
		if t, err = a.handOut(s, t); err != nil {
			return err
		}
	}

	// A role that is down is started on the task when the crew file says reconcile: assign; else it is only recorded.
	started, notStarted := a.assignTo(s, t, pane)
	if started {
		if again, gerr := s.Tasks.Get(t.ID); gerr == nil {
			t = again
		}
	}

	if o.asJSON {
		a.saidAssigned(s, t, pane, started, notStarted, true)

		return a.printJSON(t)
	}

	fmt.Fprintf(a.Out, "%s · %s", t.ID, t.Role)

	if said := pick.said(); said != "" {
		fmt.Fprintf(a.Out, " (%s)", said)
	}

	if t.Worktree != "" {
		fmt.Fprintf(a.Out, " · worktree %s (branch %s from %s)", t.Worktree, t.Branch, t.Base)
	} else if t.Repo != "" {
		fmt.Fprintf(a.Out, " · repo %s", t.Repo)
	}

	fmt.Fprintln(a.Out)

	// Recorded for a role that is not up and not started: say how it is.
	a.saidAssigned(s, t, pane, started, notStarted, false)

	return nil
}

// openTask records a task for the role picked, as task new does: the role must exist and tmux must answer about it, the
// task is made and, when the crew has routes, the route event is logged. n names the rest of the task; its role, asked
// text, author and route are the pick's. The task exists on the ledger even when the error says something went wrong after
// it was made (a worktree that could not be made: its id is in the error and the task, dropped, is on the ledger).
func (a *app) openTask(s *shift.Shift, pick rolePick, n ledger.NewTask) (task.Task, tmux.Pane, error) {
	if _, err := s.Role(pick.role); err != nil {
		return task.Task{}, tmux.Pane{}, err
	}

	// A task for a role the crew file places on another node is that node's ledger's: asked of it there (taskAcross), never here.
	if line := s.PlacedAway(pick.role); line != "" {
		return task.Task{}, tmux.Pane{}, errors.New(line)
	}

	// Nor to one that is being moved: what is given to a role that is going down would be left behind.
	if line := s.MovingLine(pick.role); line != "" {
		return task.Task{}, tmux.Pane{}, errors.New(line)
	}

	pane, err := s.Tmux.Probe(pick.role)
	if err != nil {
		return task.Task{}, pane, err
	}

	n.Role, n.Asked, n.By, n.Route = pick.role, pick.asked, s.By, pick.record()

	t, err := a.Ledger(s).New(n)
	if t.ID != "" {
		pick.log(s, t)
		a.tellFull(s, pick, t)
	}

	return t, pane, err
}

// tellFull tells the dispatcher that a task for a role with instances: queues at its least loaded instance because every
// one of them is busy; the dispatcher that made the task reads it in the command's answer.
func (a *app) tellFull(s *shift.Shift, pick rolePick, t task.Task) {
	// A worker's task is filed by its lead or the owner, who read it in the command's answer.
	if !pick.full || s.By == s.Crew.Dispatcher || s.Crew.LeadOf(t.Role) != "" {
		return
	}

	text := fmt.Sprintf("%s queues at %s: every instance of %s is busy (instances: %s)", t.ID, t.Role, route.Base(t.Role), instancesOf(s, t.Role))
	if _, err := s.Note("zmina", text, false); err != nil {
		fmt.Fprintln(a.Err, "zmina: warning:", err)
	}
}

// queuesBehind reports whether a task recorded for an instance of a role with instances: waits behind another: the instance
// holds another active task, or closed one and goes down. Its packet is then not handed (an instance takes one task to a
// session): the instance starts on it in a fresh session once it is down (reconcile: assign, else the dispatcher is told of it
// with the command that starts it). The line that says so goes to stderr.
func (a *app) queuesBehind(s *shift.Shift, t task.Task) bool {
	r, err := s.Role(t.Role)
	if err != nil || r.Instances == 0 || s.Tasks == nil {
		return false
	}

	behind := ""

	for _, o := range s.Tasks.Active() {
		if o.Role == t.Role && o.ID != t.ID {
			behind = o.ID

			break
		}
	}

	id := s.Spent()[t.Role]

	switch {
	case behind == "" && id == t.ID:
		// The instance runs another conversation, idle: the task waits for it to go down and resumes in a session of its own.
		text := fmt.Sprintf("%s waits at %s, idle in another conversation: %s goes down at its prompt and resumes %s in its own; "+
			"with reconcile: assign zmina starts it, else %s", t.ID, t.Role, t.Role, t.ID, a.upTaskLine(s, t))
		fmt.Fprintln(a.Err, "zmina: "+text)

		if _, err := s.NoteOnce("instance-waits/"+t.ID+"/"+t.Updated.Format(time.RFC3339Nano), "zmina", text, false); err != nil {
			fmt.Fprintln(a.Err, "zmina: warning:", err)
		}

		return true
	case behind == "":
		behind = id
	}

	if behind == "" {
		return false
	}

	fmt.Fprintf(a.Err, "zmina: %s queues behind %s on %s: it is handed in a fresh session once %s is done and %s is down\n",
		t.ID, behind, t.Role, behind, t.Role)

	return true
}

// instancesOf is the instances: key of a seat's role, as a word.
func instancesOf(s *shift.Shift, name string) string {
	if r, err := s.Role(name); err == nil {
		return strconv.Itoa(r.Instances)
	}

	return "?"
}

// startsSeats reports whether whoever runs this command may have a seat started by what it gives it: the owner's hand, the cockpit
// (ui), the ticker (the later sweep), and the dispatcher. A seat that starts others by giving them work would let one start another in
// a chain, so no other role does: what it gives a seat that is down waits, as with the key off.
func startsSeats(s *shift.Shift) bool {
	switch by := s.By; by {
	case "hand", "ui", "ticker":
		return true
	default:
		return by != "" && by == s.Crew.Dispatcher
	}
}

// assignStart reports whether a task given to a role that is down starts it: the crew file's reconcile: assign is on, whoever gives it
// may start a seat (startsSeats), and the role is not the dispatcher, which the ticker opens itself on its own resume policy (a fresh
// start for a task would lose it).
func assignStart(s *shift.Shift, role string) bool {
	return s.Crew.Reconcile.Assign && role != s.Crew.Dispatcher && startsSeats(s)
}

// assignTo is what a task just recorded for a role does to a role that is down (pane): with reconcile: assign the role is started
// on it, handed as up --task does (shift.StartOnTask). It reports whether it was, and a reason: why not when it was refused, or why
// its packet was not handed when it was started but not handed; with the key off, or for a role that is up, it does nothing, as before.
func (a *app) assignTo(s *shift.Shift, t task.Task, pane tmux.Pane) (started bool, why string) {
	if pane.State == tmux.Up || !assignStart(s, t.Role) {
		return false, ""
	}

	why, started = a.handTo(s, t, pane, true)

	switch {
	case started && why != "":
		s.Log(t.Role, "assign-started", t.ID, "up for the task it was given (reconcile: assign); its packet was not handed: "+why)
	case started:
		s.Log(t.Role, "assign-started", t.ID, "up for the task it was given (reconcile: assign)")
	case why != "":
		s.Log(t.Role, "assign-refused", t.ID, why)
	}

	return started, why
}

// saidAssigned says what became of a task recorded for a role that is down: the start, or, when the role stays down, the command
// that starts it, with why zmina did not when it tried (reconcile: assign). A role that is up has nothing to say. With asJSON the
// output on stdout is the task's, so the start is said on stderr and the command is not said at all, as before. A seat that was
// started and not handed its packet is said to be up, and the packet is named as the thing that is missing.
func (a *app) saidAssigned(s *shift.Shift, t task.Task, pane tmux.Pane, started bool, why string, asJSON bool) {
	switch {
	case pane.State == tmux.Up:
		return
	case started:
		out := a.Out
		if asJSON {
			out = a.Err
		}

		fmt.Fprintln(out, s.StartedLine(t.Role, t.ID))

		if why != "" {
			fmt.Fprintf(a.Err, "zmina: %s is up, but its packet was not handed: %s (zmina task handoff %s --queue hands it)\n", t.Role, why, t.ID)
		}
	case asJSON && why == "":
		return
	default:
		fmt.Fprintf(a.Err, "zmina: %s is down: %s starts it on the task%s\n", t.Role, a.upTaskLine(s, t), notStartedWhy(why))
	}
}

// notStartedWhy is the tail a refused start adds to the line that says how to start the role by hand.
func notStartedWhy(why string) string {
	if why == "" {
		return ""
	}

	return " (not started: " + why + ")"
}

// handOut gives a task recorded for a role that is up its handoff packet: the line is queued, and goes now when the role can
// take it, else with the beat. It returns the task as the hand-out left it.
func (a *app) handOut(s *shift.Shift, t task.Task) (task.Task, error) {
	if a.queuesBehind(s, t) {
		return t, nil
	}

	if _, err := s.HandTask(t.Role, t); err != nil {
		return t, fmt.Errorf("%s recorded, but handoff failed: %w", t.ID, err)
	}

	s.DeliverTo(t.Role)

	return s.Tasks.Get(t.ID)
}

// checkFlags is the flags that give a task its check: --check, with --check-timeout, --check-commit and --check-env-rc.
type checkFlags struct {
	run, timeout string
	commit       bool
	envRC        int
}

func (f *checkFlags) flags(c *cobra.Command) {
	c.Flags().StringVar(&f.run, "check", "", "the command closing the task as done runs in its worktree, and it closes "+
		"only if it exits 0 (the owner and the dispatcher set it; needs a worktree; with set, - clears it)")
	c.Flags().StringVar(&f.timeout, "check-timeout", "", "how long the check may run (default 10m, at most 30m)")
	c.Flags().BoolVar(&f.commit, "check-commit", false, "the check also wants a commit on the branch beyond its base")
	c.Flags().IntVar(&f.envRC, "check-env-rc", 0, "an exit status (3-255; 1 and 2 mean a failed check) the check uses to say it could "+
		"not run (a tool or service missing): an environment fault, not a failed check; the shell's 126 and 127 always are")
}

// spec is the check the flags give: nil when --check was not given, cleared when it was given as - (set only).
func (f *checkFlags) spec(cmd *cobra.Command) (spec *donecheck.Spec, cleared bool, err error) {
	given := cmd.Flags().Changed("check")
	extra := cmd.Flags().Changed("check-timeout") || cmd.Flags().Changed("check-commit") || cmd.Flags().Changed("check-env-rc")

	switch {
	case !given && !extra:
		return nil, false, nil
	case !given:
		return nil, false, errors.New("--check-timeout, --check-commit and --check-env-rc go with --check")
	case f.run == "-" && extra:
		return nil, false, errors.New("--check - clears the check: --check-timeout, --check-commit and --check-env-rc have " +
			"nothing to go with")
	case cmd.Flags().Changed("check-env-rc") && f.envRC == 0:
		return nil, false, errors.New("--check-env-rc 0: an exit status from 3 to 255 (leave the flag out for none)")
	case cmd.Flags().Changed("check-env-rc") && donecheck.CheckEnvFaultRC(f.envRC) != nil:
		return nil, false, fmt.Errorf("--check-env-rc: %w", donecheck.CheckEnvFaultRC(f.envRC))
	case f.run == "-":
		return nil, true, nil
	}

	return &donecheck.Spec{Run: f.run, Timeout: f.timeout, Commit: f.commit, EnvFaultRC: f.envRC}, false, nil
}

// upTaskLine is the command that starts a role on a task recorded for it: a copy (dev#2) is started as its role.
func (a *app) upTaskLine(s *shift.Shift, t task.Task) string {
	crewArg := "zmina --crew " + txt.QuoteArg(s.Crew.Path)

	if base, num, ok := shift.SplitInstance(t.Role); ok {
		return fmt.Sprintf("%s up %s --as %d --task %s", crewArg, txt.QuoteArg(base), num, t.ID)
	}

	return fmt.Sprintf("%s up %s --task %s", crewArg, txt.QuoteArg(t.Role), t.ID)
}

func (a *app) taskLsCommand() *cobra.Command {
	var (
		all    bool
		role   string
		asJSON bool
	)

	c := &cobra.Command{
		Use:   "ls [<node>/<crew>]",
		Short: "Active tasks (open, waiting); --all also the closed ones (done, dropped, parked); <node>/<crew>: another crew's",
		Example: `  zmina task ls
  zmina task ls --role alex --all
  zmina task ls node1/acme`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			done, args, err := a.remote(cmd, args, false)
			if done || err != nil {
				return err
			}

			if len(args) != 0 {
				return fmt.Errorf("unknown argument %q: task ls takes only a <node>/<crew> address", args[0])
			}

			return a.ReadState(func(s *shift.Shift) error {
				a.warnStanding(s)

				tasks, problems, err := cli.TaskStore(s.Crew).Scan()
				if err != nil {
					return err
				}

				for _, p := range problems {
					fmt.Fprintln(a.Err, "zmina: warning:", p)
				}

				out := []task.Task{}

				for _, t := range tasks {
					if (all || t.State.Active()) && (role == "" || t.Role == s.Crew.Canonical(role)) {
						out = append(out, t)
					}
				}

				if asJSON {
					return a.printJSON(out)
				}

				if len(out) == 0 {
					fmt.Fprintln(a.Out, "no tasks")

					return nil
				}

				w := tabwriter.NewWriter(a.Out, 0, 0, 2, ' ', 0)
				fmt.Fprintln(w, "ID\tROLE\tSTATE\tAGE\tPROJECT\tWORK")

				for _, t := range out {
					status := t.Status()
					if t.Closed != nil && t.Closed.Unchecked != nil {
						status += " (unchecked)"
					}

					fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", t.ID, t.Role, status, txt.Age(s.Now().Sub(t.Created)),
						txt.Dash(t.Where()), txt.Clip(t.Headline(), 70))
				}

				return w.Flush()
			})
		},
	}

	c.Flags().BoolVar(&all, "all", false, "also done, dropped and parked tasks")
	c.Flags().StringVar(&role, "role", "", "only this role's tasks")
	c.Flags().BoolVar(&asJSON, "json", false, "JSON output")

	return c
}

func (a *app) taskShowCommand() *cobra.Command {
	var asJSON, full bool

	c := &cobra.Command{
		Use:   "show [<node>/<crew>] <id>",
		Short: "One task: what was asked (clipped), its note, result and the last events (--full: all of it); <node>/<crew>: another crew's",
		Example: `  zmina task show T-1
  zmina task show T-1 --full
  zmina task show node1/acme T-1`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			// <node>/T-n: a task of this crew kept on another of its nodes (a lead's worker's), read there as task show
			// <node>/<crew> T-n reads it; this node's own is read here.
			if m := farIDRe.FindStringSubmatch(strings.TrimSpace(args[0])); len(args) == 1 && m != nil && farTaskRe.MatchString(m[2]) {
				ref, far, err := a.farID(args[0], "T-")
				switch {
				case err != nil:
					return err
				case far && ref.here:
					args = []string{ref.id}
				case far:
					args = []string{ref.node + "/" + a.CrewKey(), ref.id}
				}
			}

			done, args, err := a.remote(cmd, args, false)
			if done || err != nil {
				return err
			}

			if len(args) != 1 {
				return fmt.Errorf("task show takes one task, or <node>/<crew> and one task; got %d arguments", len(args))
			}

			return a.ReadState(func(s *shift.Shift) error {
				a.warnStanding(s)

				t, err := cli.TaskStore(s.Crew).Get(args[0])
				if err != nil {
					return err
				}

				// Showing a task is reading its note, for the rotation that handed it to a fresh conversation.
				noteFetched(s, t)

				if asJSON {
					return a.printJSON(t)
				}

				// Who set the criteria and the check of a task written before zmina kept it is read from the log, and said so.
				criteriaWas, checkWas, ranWas := t.CriteriaBy, t.CheckBy, ""
				if t.Closed != nil {
					ranWas = t.Closed.CheckBy
				}

				one := []task.Task{t}
				withSetByFromLog(s.Crew, one)
				t = one[0]
				logged := func(was, now string) string {
					if was == "" && now != "" {
						return ", from the log"
					}

					return ""
				}

				by := txt.Dash(t.By)
				if ledger.SelfSet(t.By, t.Role, s.Crew.Dispatcher) {
					by += " (handed itself)"
				}

				fmt.Fprintf(a.Out, "%s · %s · %s · by %s · %s\n", t.ID, t.Role, t.Status(), by,
					t.Created.Local().Format(time.DateTime))
				if t.Title != "" {
					fmt.Fprintln(a.Out, "title:", t.Title)
				}

				if full {
					fmt.Fprintln(a.Out, "asked:", t.Asked)
				} else {
					asked := txt.Clip(oneLine(t.Asked), 300)
					if asked != t.Asked && len([]rune(asked)) < len([]rune(t.Asked)) {
						asked += fmt.Sprintf(" (+%d chars, --full)", len([]rune(oneLine(t.Asked)))-len([]rune(asked))+1)
					}
					fmt.Fprintln(a.Out, "asked:", asked)
				}

				if len(t.Criteria) > 0 {
					fmt.Fprintf(a.Out, "criteria (set by %s%s):\n", ledger.SetterWords(t.CriteriaBy, t.Role, s.Crew.Dispatcher),
						logged(criteriaWas, t.CriteriaBy))

					for i, c := range t.Criteria {
						fmt.Fprintf(a.Out, "  %d. %s\n", i+1, c)
					}
				}

				if p := t.Where(); p != "" {
					fmt.Fprintln(a.Out, "project:", p)
				}

				if t.URL != "" {
					fmt.Fprintln(a.Out, "url:", t.URL)
				}

				if len(t.Refs) > 0 {
					fmt.Fprintln(a.Out, "refs:", cli.PrintableLine(strings.Join(t.Refs, " ")))
				}

				if t.Repo != "" {
					fmt.Fprintln(a.Out, "repo:", t.Repo)
				}

				if t.Origin != "" {
					fmt.Fprintln(a.Out, "moved from:", t.Origin)
				}

				if r := t.RemoteRequest; r != nil {
					fmt.Fprintf(a.Out, "asked from: %s (request %s)\n", cli.PrintableLine(r.From.String()), cli.PrintableLine(r.ID))
				}

				if t.Route != nil {
					fmt.Fprintln(a.Out, "route:", routeLine(t.Route))
				}

				if line := classLine(t); line != "" {
					fmt.Fprintln(a.Out, "class:", line)
				}

				if line := pacedLine(t, s.Crew.Location()); line != "" {
					fmt.Fprintln(a.Out, "paced:", line)
				}

				if t.Scout != nil {
					fmt.Fprintf(a.Out, "scout: %s · memory %s\n", t.Scout.Watch, t.Scout.Memory)
				}

				review.Print(a.Out, t)

				if t.Worktree != "" {
					fmt.Fprintf(a.Out, "worktree: %s (branch %s from %s)\n", t.Worktree, t.Branch, t.Base)
				}

				if t.Brief != "" {
					fmt.Fprintf(a.Out, "brief: %s (read it with the latest note instead of the big documents)\n", t.Brief)
				}

				ranLogged := ""
				if t.Closed != nil {
					ranLogged = logged(ranWas, t.Closed.CheckBy)
				}

				a.printCheck(s, t, full, logged(checkWas, t.CheckBy), ranLogged)

				if t.Note != "" {
					note := t.Note
					if !full {
						note = txt.Clip(oneLine(note), 300)
					}
					fmt.Fprintln(a.Out, "note:", note)
				}

				if l := t.Landed; l != nil {
					fmt.Fprintf(a.Out, "landed: %s at %s\n", landedWords(*l), l.At.In(s.Crew.Location()).Format("2006-01-02 15:04"))
				}

				if r := t.Reached; r != nil {
					by := ""
					if r.By != "" {
						by = ", recorded by " + r.By
					}

					fmt.Fprintf(a.Out, "reached: %s at %s%s\n", reached.Words(*r), r.At.In(s.Crew.Location()).Format("2006-01-02 15:04"), by)
				}

				if t.Delivery != nil {
					fmt.Fprintf(a.Out, "handoff: %s · %s", t.Delivery.ID, t.Delivery.Status())

					if t.Delivery.Gen > 0 {
						fmt.Fprintf(a.Out, " · hand-out %d to %s", t.Delivery.Gen, t.Delivery.Role)
					}

					fmt.Fprintln(a.Out)
				}

				if hint := s.ExecutionHint(t); hint != "" {
					fmt.Fprintln(a.Out, "execution:", hint)
				}
				a.printClosedGen(t)
				a.printLate(t, full)

				view := recordLine
				if full {
					view = recordFull
				}
				if t.Checkpoint != nil {
					if err := a.printTaskRecord(s, t, "checkpoint", t.Checkpoint.Revision, view); err != nil {
						return err
					}
				}
				if t.HandoffIncomplete {
					fmt.Fprintln(a.Out, "handoff: incomplete; checkpoint missing, stale or unavailable")
				}
				if t.Result != nil {
					if err := a.printTaskRecord(s, t, "result", t.Result.Revision, view); err != nil {
						return err
					}
				}

				fmt.Fprintln(a.Out, a.taskCost(t, s))

				last := 20
				if !full {
					last = 8
				}
				evs, _ := cli.EventLog(s.Crew).Read(events.Filter{Task: t.ID, Last: last})
				for _, e := range evs {
					detail := e.Detail
					if !full {
						detail = oneLine(detail)
					}
					line := fmt.Sprintf("  %s  %s  %s  %s", e.TS.Local().Format(time.DateTime), e.By, e.Event, detail)
					if !full {
						line = txt.Clip(line, 160)
					}
					fmt.Fprintln(a.Out, line)
				}
				if !full && (t.Result != nil || t.Checkpoint != nil || len(evs) == last) {
					fmt.Fprintf(a.Out, "more: zmina task show %s --full", t.ID)
					if t.Result != nil {
						fmt.Fprintf(a.Out, " · zmina task result %s", t.ID)
					}
					fmt.Fprintln(a.Out)
				}

				return nil
			})
		},
	}

	c.Flags().BoolVar(&asJSON, "json", false, "JSON output")
	c.Flags().BoolVar(&full, "full", false, "the asked text, result, checkpoint and the last 20 events whole")

	return c
}

// checkSetter is who set a task's own check, for the check line: ` · set by dispatcher (lead)`; ` · set by the author (dev):
// self-set` for the dispatcher's check on a task it does itself. A crew's check is the crew file's, and says nothing more.
func checkSetter(s *shift.Shift, t task.Task, source, logged string) string {
	if source != donecheck.FromTask {
		return ""
	}

	return " · set by " + ledger.SetterWords(t.CheckBy, t.Role, s.Crew.Dispatcher) + logged
}

// ranSetter is who had set the task's own check a closed task ran, for its checked line: as the closure kept it with the run, not
// whoever set the task's check since, and judged against the role the task was on then.
func ranSetter(s *shift.Shift, t task.Task, source, logged string) string {
	if source != donecheck.FromTask || t.Closed == nil {
		return ""
	}

	role := t.Closed.CheckRole
	if role == "" {
		role = t.Role
	}

	return " · set by " + ledger.SetterWords(t.Closed.CheckBy, role, s.Crew.Dispatcher) + logged
}

// printCheck says what closing the task as done runs, for a task still active, and how a closed one was checked: what ran
// and at which commit, or that it was closed past its check. The tail of the output goes with --full. A check says that
// its command exited 0 at that commit, which is all it says.
func (a *app) printCheck(s *shift.Shift, t task.Task, full bool, logged, ranLogged string) {
	if spec, source, ok := a.Ledger(s).CheckFor(t); ok && t.State.Active() {
		fmt.Fprintf(a.Out, "check: %s · %s's, run by zmina task done; it passing says the command exited 0, not that the work is right%s\n",
			spec, source, checkSetter(s, t, source, logged))

		if spec.Turn {
			if words := checkTurnWords(s.Crew.Path, t.ID); words != "" {
				fmt.Fprintln(a.Out, words)
			}
		}
	}

	if len(t.Sweep) > 0 && t.State.Active() {
		items, _, _ := cli.LaterStore(s.Crew).Scan()
		fmt.Fprintf(a.Out, "check: zmina later swept %s · closing it as done waits on it; %d of %d parked items have no verdict\n",
			t.ID, len(later.Unswept(items, t.Sweep, t.ID)), len(t.Sweep))
	}

	if am := t.AfterMerge; am != nil {
		fmt.Fprintln(a.Out, strings.Replace(afterMergeWords(t, *am, s.Crew), t.ID+": ", "", 1))
	}

	if t.AfterMergeOf != "" {
		fmt.Fprintf(a.Out, "after merge of %s: its check failed and made this task\n", t.AfterMergeOf)
	}

	if l := t.Loop; l != nil {
		fmt.Fprintln(a.Out, "loop: "+loopWords(*l, s.Crew.Location()))
	}

	if c := t.CheckEnv; c != nil && t.State.Active() {
		why := "the environment is broken"
		if strings.HasPrefix(c.Err, ledger.NoTurnCause) {
			why = "the machine was busy with other checks and test runs"
		}

		fmt.Fprintf(a.Out, "check could not run: %s · %s at %s · %s · %s, the work was not judged\n",
			donecheck.Line(c.Run), donecheck.Line(c.Fault()), donecheck.Line(c.Commit), c.At.Local().Format(time.DateTime), why)

		if full && c.Output != "" {
			fmt.Fprintln(a.Out, "  "+strings.ReplaceAll(donecheck.Clean(c.Tail()), "\n", "\n  "))
		}
	}

	if t.Closed == nil {
		return
	}

	// What a file says of a command or an output is shown as plain text: a file edited by hand may hold more.
	if c := t.Closed.Check; c != nil && c.Nothing() {
		fmt.Fprintf(a.Out, "unchecked: %s found nothing to check · exit %d in %s at %s · %s · %s's check\n",
			donecheck.Line(c.Run), c.Exit, c.Duration().Round(time.Millisecond), donecheck.Line(c.Commit),
			c.At.Local().Format(time.DateTime), donecheck.Line(c.Source))

		if full && c.Output != "" {
			fmt.Fprintln(a.Out, "  "+strings.ReplaceAll(donecheck.Clean(c.Tail()), "\n", "\n  "))
		}
	} else if c != nil {
		fmt.Fprintf(a.Out, "checked: %s · exit %d in %s at %s · %s · %s's check%s\n", donecheck.Line(c.Run), c.Exit,
			c.Duration().Round(time.Millisecond), donecheck.Line(c.Commit), c.At.Local().Format(time.DateTime), donecheck.Line(c.Source),
			ranSetter(s, t, c.Source, ranLogged))

		if full && c.Output != "" {
			fmt.Fprintln(a.Out, "  "+strings.ReplaceAll(donecheck.Clean(c.Tail()), "\n", "\n  "))
		}
	}

	if u := t.Closed.Unchecked; u != nil {
		fmt.Fprintf(a.Out, "unchecked: closed by %s past its check (%s), which was not run\n", donecheck.Line(u.By), donecheck.Line(u.Run))
	}
}

// taskChange is the flags of set, done and drop.
type taskChange struct {
	note, role, on      string
	title, project, url string
	// refs and unrefs are --ref and --unref: refs added to the task, refs taken from it (set only).
	refs, unrefs []string
	budget       string
	// class is --class: the task's class, - its default (set only).
	class string
	// handoff is the packet --handoff names: the hand-out the caller reports for.
	handoff string
	force   bool
	// verdict is --verdict: what a review task is closed with (done only).
	verdict string
	// noReview is --no-review: the dispatcher closes a role's worktree task with no review (done only).
	noReview bool
	// findings is --findings read: the verifier's verdicts a verify task is closed with (done only).
	findings []byte
	// criteria is the values of --criteria; setCriteria the list they make when the flag was given (set only).
	criteria    []string
	setCriteria *[]string
	// check is the check --check gave, clearCheck says --check - (set only).
	check      *donecheck.Spec
	clearCheck bool
}

func (o *taskChange) flags(c *cobra.Command, withRole bool) {
	handoffFlag(c, &o.handoff)
	c.Flags().StringVar(&o.note, "note", "", "a note on the task")
	c.Flags().BoolVar(&o.force, "force", false, "close it although its worktree has uncommitted changes, or (done) "+
		"it has criteria and no result, or (the owner and the dispatcher) its check was not run or failed: it is then "+
		"recorded as unchecked")

	if withRole {
		c.Flags().StringVar(&o.role, "role", "", "hand the task to another role")
		c.Flags().StringVar(&o.title, "title", "", "the work in one short plain sentence (- clears it)")
		c.Flags().StringVar(&o.project, "project", "", "the project or product it is for (- clears it)")
		c.Flags().StringVar(&o.url, "url", "", "the live thing to look at (- clears it)")
		c.Flags().StringArrayVar(&o.refs, "ref", nil, "add the key of a thing the work is about, one word; repeatable (one "+
			"held already changes nothing)")
		c.Flags().StringArrayVar(&o.unrefs, "unref", nil, "take a ref away; repeatable")
		c.Flags().StringVar(&o.budget, "budget", "", "what the task may cost, API-equivalent dollars (- clears it)")
		c.Flags().StringVar(&o.class, "class", "", "what the work is worth against its plan's pace: urgent, normal or "+
			"background (- its default)")
		c.Flags().StringArrayVar(&o.criteria, "criteria", nil, "what must be true for the task to count as finished, "+
			"one line, the flag repeated for each; it replaces the list (an empty value alone clears it)")
		c.Flags().StringVar(&o.on, "on", "", "with waiting: a task ([[node/]crew/]T-n), a role or a person "+
			"(- the owner again); it stays off the owner's todo")
	}
}

func (a *app) taskSetCommand() *cobra.Command {
	var (
		o     taskChange
		check checkFlags
	)

	c := &cobra.Command{
		Use: "set <id> [state]",
		Short: "Change a task: state (open, waiting [--on who], done, dropped), --note, --role, --title, --project, " +
			"--url, --ref, --unref, --budget, --class, --criteria, --check",
		Example: `  # the state is the word after the id (there is no --state flag)
  zmina task set T-1 waiting --on alex
  zmina task set T-1 open --note "answer received, going on"
  zmina task set T-1 --note "parser done · left: tests"`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var st task.State

			var err error
			if o.check, o.clearCheck, err = check.spec(cmd); err != nil {
				return err
			}

			if cmd.Flags().Changed("criteria") {
				list, err := replacementCriteria(o.criteria)
				if err != nil {
					return err
				}

				o.setCriteria = &list
			}

			if len(args) == 2 {
				if st, err = task.ParseState(args[1]); err != nil {
					return err
				}
			}

			return a.setTask(args[0], st, o)
		},
	}

	o.flags(c, true)
	check.flags(c)

	return c
}

func (a *app) taskCloseCommand(use string, st task.State) *cobra.Command {
	var o taskChange
	var resultFile, findingsFile string

	c := &cobra.Command{
		Use:   use + " <id>",
		Short: "Close a task as " + string(st) + " (refuses " + closeRefuses(st) + " without --force)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if findingsFile != "" {
				raw, err := readSmallFile(findingsFile, cmd)
				if err != nil {
					return fmt.Errorf("--findings: %w", err)
				}

				o.findings = raw
			}
			if resultFile != "" && strings.Contains(args[0], "/") {
				return fmt.Errorf("%s: a result is saved on the task's own node, by its role (zmina task result there)", args[0])
			}
			if resultFile != "" {
				if err := a.saveRecordFile(args[0], "result", resultFile, o.handoff, cmd); err != nil {
					return err
				}
			}
			return a.setTask(args[0], st, o)
		},
	}

	if st == task.Done {
		c.Example = `  zmina task done T-1                        # the id and nothing after it: the report is task result
  zmina task done T-1 --result result.json   # save the result (a file, or -) and close
  zmina task done T-2 --verdict accept       # only a review task zmina made (auto_review): accept or reject`

		c.Flags().StringVar(&resultFile, "result", "", "save a role-shaped JSON result before closing (file or -)")
		c.Flags().StringVar(&o.verdict, "verdict", "", "accept or reject: how a review task zmina made (auto_review) is closed; "+
			"closing one without it is refused")
		c.Flags().BoolVar(&o.noReview, "no-review", false, "the dispatcher closes a role's worktree task with no review made of "+
			"it (auto_review): it was reviewed already, or it is no code")
		c.Flags().StringVar(&findingsFile, "findings", "", "a verify task zmina made (auto_review verify) is closed with a JSON verdict on each "+
			`finding, [{"id":"F1","verdict":"confirmed|unconfirmed|cosmetic|fixed","why":"…"}] (file or -)`)
	}

	o.flags(c, false)

	return c
}

// closeRefuses is what closing as st refuses without --force, for the command's short text.
func closeRefuses(st task.State) string {
	if st == task.Done {
		return "a worktree with uncommitted changes, a task with criteria and no saved result, and a task whose check fails,"
	}

	return "a worktree with uncommitted changes"
}

// replacementCriteria is the list a task's criteria are replaced with by the values of a repeated --criteria: an
// empty value alone clears the list.
func replacementCriteria(values []string) ([]string, error) {
	if len(values) == 1 && strings.TrimSpace(values[0]) == "" {
		return []string{}, nil
	}

	list, err := task.CleanCriteria(values)
	if err != nil {
		return nil, fmt.Errorf("%w (an empty --criteria alone clears the list)", err)
	}

	return list, nil
}

func (a *app) taskParkCommand() *cobra.Command {
	var note, handoff string

	c := &cobra.Command{
		Use:   "park <id>",
		Short: "Move an active task to the later list with what remains (--note); it closes as parked L-n",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var parked task.Task

			err := a.WithState(func(s *shift.Shift) error {
				t, err := cli.TaskStore(s.Crew).Get(args[0])
				if err != nil {
					return err
				}

				// A session that does not hold the task does not park it.
				t, st, err := a.hold(s, t, handoff, true)
				if err != nil {
					return err
				}

				if st.Late {
					return a.lateReport(s, t, "park", "", st)
				}

				it, err := s.Park(t, note)
				if err != nil {
					return err
				}

				fmt.Fprintf(a.Out, "%s · %s · parked %s\n", t.ID, t.Role, it.ID)
				parked = t

				return nil
			})
			if err != nil {
				return err
			}

			a.closedCost(parked)

			return nil
		},
	}

	c.Flags().StringVar(&note, "note", "", "what remains, in one or two lines (default: the task's title)")
	handoffFlag(c, &handoff)

	return c
}

// exitCheckFailed is the exit code of a task done that its check refused: the command failed or timed out, or the
// commit it asks for is not there.
const exitCheckFailed = 4

// exitCheckEnv is the exit code of a task done whose check could not run: the environment is broken (the shell's 126 or
// 127, a shell that did not start, or the check's env_fault_rc), so the work was not judged and the task is open, with no
// failed check recorded.
const exitCheckEnv = 6

// checkSignals are the signals that end a check along with the command that runs it. A check has a session and process
// group of its own, which none of these reaches by itself: a terminal's interrupt, a pane that is killed (hangup), a
// service stopped or a quit.
var checkSignals = []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT}

// doneCheck runs the check that closing task id as done needs, before the close takes the state lock, and holds no lock
// while it runs: it can take minutes, and the ticker and every other command wait for that lock. It first refuses what
// the close would refuse anyway (a change that is no good, a task already done aside), reads the task and its worktree,
// runs the command, and hands the result to the close, which writes it only if the task, its commit and its check are
// still the ones it ran against. nil: nothing to run (not a close as done, no check, a task that is done, or --force).
func (a *app) doneCheck(id string, st task.State, o taskChange) (*ledger.Checked, error) {
	if st != task.Done || o.force {
		return nil, nil //nolint:nilnil // no check to run is not an error
	}

	// The crew file and the state are read here without the lock; the crew file's warnings are said once, by the close. The
	// state names the role's live conversation, which a delivery not yet submitted to one is held by.
	quiet := a.copy()
	quiet.Err = io.Discard

	var (
		l        *ledger.Ledger
		plan     *ledger.CheckPlan
		crewPath string
	)

	err := quiet.ReadState(func(s *shift.Shift) error {
		if o.role != "" {
			if _, err := s.Role(o.role); err != nil {
				return err
			}
		}

		l, crewPath = a.Ledger(s), s.Crew.Path

		var err error

		// A session that does not hold the task is refused here, before anything runs for it.
		plan, err = l.PlanCheck(id, a.changeOf(s, st, o))

		return err
	})
	if err != nil || plan == nil {
		return nil, checkExit(err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), checkSignals...)
	defer stop()

	// The wait for the machine's turn comes first, so the check's timeout is all its own.
	release, err := a.checkTurn(ctx, l, plan, crewPath)
	if err != nil {
		return nil, checkExit(err)
	}

	defer release()

	fmt.Fprintf(a.Err, "zmina: %s: running its check: %s\n", plan.Task.ID, plan.Spec)

	checked, err := l.RunCheck(ctx, plan)

	return checked, checkExit(err)
}

// checkEnvFault keeps a check that could not run on its task and queues a note to the dispatcher once for each task and cause
// (shift.RecordCheckEnv), then ends the command with exitCheckEnv: the task stays open and nothing is recorded as a failed
// check. The dispatcher is said to have been told only when the note was queued and the state that holds it was saved; the
// cause is marked told after that, so a note or a save that failed is tried again by the next run of the check. The error is
// partial: the state, which holds the note, is saved.
func (a *app) checkEnvFault(f *ledger.EnvFault) error {
	var tell shift.CheckEnvTell

	msg := f.Error()

	err := a.WithState(func(s *shift.Shift) error {
		t, err := s.Tasks.Get(f.ID)
		if err != nil {
			return err
		}

		tell, err = s.RecordCheckEnv(t, s.By, f.Result)

		return err
	})
	if err != nil {
		return &cli.ExitError{Code: exitCheckEnv, Msg: msg + "\nthe fault could not be kept on the task, and the dispatcher was not told: " + err.Error()}
	}

	switch {
	case tell.Err != nil:
		msg += "\nthe dispatcher could not be told: " + tell.Err.Error()
	case tell.Already:
		msg += "\nthe dispatcher was told of this cause already"
	case tell.Queued:
		if err := a.WithState(func(s *shift.Shift) error { return s.MarkCheckEnvTold(f.ID, f.Result) }); err != nil {
			msg += "\nthe dispatcher has been told (zmina could not note it on the task, so it may be told again: " + err.Error() + ")"
		} else {
			msg += "\nthe dispatcher has been told"
		}
	}

	return &cli.ExitError{Code: exitCheckEnv, Msg: msg}
}

// checkExit gives a refusal by the check its own exit code.
func checkExit(err error) error {
	if errors.Is(err, ledger.ErrCheckFailed) {
		return &cli.ExitError{Code: exitCheckFailed, Msg: err.Error()}
	}

	return err
}

// changeOf is the ledger's change that a close or set of a task with these flags is, made by whoever runs this command: it
// is held to the task's current hand-out (ledger.Current).
func (a *app) changeOf(s *shift.Shift, st task.State, o taskChange) ledger.Change {
	if o.on != "" {
		o.on = a.coordWait(o.on)
	}
	return ledger.Change{State: st, On: o.on, Note: o.note, Role: o.role, Force: o.force, Title: o.title,
		Project: o.project, URL: o.url, Refs: o.refs, Unrefs: o.unrefs, Budget: o.budget, Class: o.class, Criteria: o.setCriteria, By: s.By, Check: o.check,
		ClearCheck: o.clearCheck, Verdict: o.verdict, Findings: o.findings, NoReview: o.noReview, Caller: a.closer(s, o.handoff, st)}
}

// afterDrop is what a drop does to the seat a task was handed to (shift.TaskDropped): its packet that still waits is taken out,
// a seat that has it is told once. was is the task before the change, t after it; any other change does nothing. What could
// not be told is a warning: the drop stands.
func (a *app) afterDrop(s *shift.Shift, was, t task.Task) {
	told, err := s.TaskDropped(was, t)
	if err != nil {
		fmt.Fprintln(a.Err, "zmina: warning:", err)
	}

	if told != "" {
		fmt.Fprintf(a.Err, "zmina: %s is told %s is dropped, to stop work on it\n", told, t.ID)
	}
}

// alreadyDone says a task closed as done again, with nothing new, is done already: no event, no line for the
// dispatcher, exit 0. A role and the dispatcher that both close a task do not make two closures of it.
func (a *app) alreadyDone(id string) error {
	return a.ReadState(func(s *shift.Shift) error {
		t, err := s.Tasks.Get(id)
		if err != nil {
			return err
		}

		at := t.Updated
		if t.Closed != nil && !t.Closed.At.IsZero() {
			at = t.Closed.At
		}

		fmt.Fprintf(a.Out, "%s · %s · %s already (closed %s): not closed again\n", t.ID, t.Role, t.Status(),
			at.Local().Format("Jan 2 15:04"))

		return nil
	})
}

func (a *app) setTask(id string, st task.State, o taskChange) error {
	// A worker's task its lead filed on another node is closed or reopened there (lead_across.go).
	if ref, far, err := a.farID(id, "T-"); err != nil {
		return err
	} else if far && !ref.here {
		return a.closeAcross(ref, st, o)
	} else if far {
		id = ref.id
	}

	var (
		closed *task.Task
		late   *ledger.LateError
	)

	var envFault *ledger.EnvFault

	// again is a done task closed as done with nothing more to say: said, and nothing else happens.
	var again bool

	checked, err := a.doneCheck(id, st, o)
	if errors.As(err, &late) {
		// Refused below, under the lock, where it is kept and told once; no check ran for it.
		checked, err = nil, nil
	}

	if errors.As(err, &envFault) {
		return a.checkEnvFault(envFault)
	}

	if err != nil {
		return err
	}

	err = a.WithState(func(s *shift.Shift) error {
		if o.role != "" {
			if _, err := s.Role(o.role); err != nil {
				return err
			}

			// A role's old name (was:) is the role.
			o.role = s.Crew.Canonical(o.role)

			if err := landedRole(s, id, o.role); err != nil {
				return err
			}
		}

		// A closed task reopened for an instance of a role with instances: that is busy with another task goes to a free one.
		var full, kept bool

		if held, gerr := s.Tasks.Get(id); gerr == nil && st == task.Open && o.role == "" && !held.State.Active() {
			role, f := a.reopenSeat(s, held)
			if role != held.Role {
				o.role, full = role, f
			}

			kept = role == held.Role
		}

		change := a.changeOf(s, st, o)
		change.Checked = checked

		// was is the task before this change: a drop tells the seat that has it, a reopen of a dropped one hands it again.
		var was task.Task

		// A session that is the role's live one holds the hand-out, whatever conversation it was submitted to: moved to it.
		if held, err := s.Tasks.Get(id); err == nil {
			if was, _, err = a.hold(s, held, o.handoff, change.Caller.Work); err != nil {
				return err
			}
		}

		t, err := a.Ledger(s).Set(id, change)
		if errors.Is(err, ledger.ErrRefsAsAsked) {
			fmt.Fprintf(a.Out, "%s · refs as asked already\n", task.Normalize(id))

			return nil
		}

		if errors.Is(err, ledger.ErrAlreadyDone) {
			again = true

			// A close that was told nothing of its review, by a crash, is finished by the next one that says nothing new.
			a.reviewLoop(s, id)

			return nil
		}

		if errors.As(err, &late) {
			// A session that does not hold the task is not the one to close or change it.
			held, gerr := s.Tasks.Get(id)
			if gerr != nil {
				return gerr
			}

			return a.lateReport(s, held, closeWhat(st), "", late.Standing)
		}

		if err != nil {
			return err
		}

		a.tellFull(s, rolePick{full: full}, t)

		a.afterDrop(s, was, t)

		// Reopened for its own instance, which runs another conversation now: it waits for that one to go down (said once).
		waits := kept && t.State == task.Open && s.Spent()[t.Role] == t.ID
		if waits {
			a.queuesBehind(s, t)
		}

		// A dropped task reopened is handed to its seat again as a task given to it is: its packet was taken out of the queues,
		// or its seat was told to stop.
		rehand := was.State == task.Dropped && t.State == task.Open && !waits

		// A task given to a seat that is down starts it when the crew file says reconcile: assign (a task waiting on the owner is
		// not started: it waits); the hand-out is the start's. Otherwise the packet is queued, as always, and waits for the seat.
		var (
			startedOn   bool
			notStartedW string
		)

		if (o.role != "" || rehand) && t.State.Active() {
			if t.State == task.Open && assignStart(s, t.Role) {
				if pane, perr := s.Tmux.Probe(t.Role); perr == nil {
					startedOn, notStartedW = a.assignTo(s, t, pane)
				}
			}

			if !startedOn && !a.queuesBehind(s, t) {
				if _, err := s.HandTask(t.Role, t); err != nil {
					return err
				}

				s.DeliverTo(t.Role)
			}
		}
		fmt.Fprintf(a.Out, "%s · %s · %s\n", t.ID, t.Role, t.Status())

		if startedOn {
			fmt.Fprintln(a.Out, s.StartedLine(t.Role, t.ID))

			if notStartedW != "" {
				fmt.Fprintf(a.Err, "zmina: %s is up, but its packet was not handed: %s (zmina task handoff %s --queue hands it)\n", t.Role, notStartedW, t.ID)
			}
		} else if notStartedW != "" {
			fmt.Fprintf(a.Err, "zmina: %s is down: %s starts it on the task%s\n", t.Role, a.upTaskLine(s, t), notStartedWhy(notStartedW))
		}

		if st != "" && !st.Active() {
			closed = &t

			// The review of a task a role closed is made, and the verdict of one is acted on, before the dispatcher is told.
			a.reviewLoop(s, t.ID)
			a.branchReviewClosed(s, t)

			// A role that closes a task tells the dispatcher, with its note, like a result does.
			s.NotifyClosed()
			s.ReleaseWaiters()
			s.Deliver()
		}

		return nil
	})

	if err == nil && again {
		return a.alreadyDone(id)
	}

	// The cost of a closed task is read after the lock: the transcripts take a while, the ticker must not wait.
	if err == nil && closed != nil {
		a.closedCost(*closed)
	}

	return err
}

func (a *app) taskGCCommand() *cobra.Command {
	var dryRun, force, dropGone, noPreserve bool

	c := &cobra.Command{
		Use: "gc",
		Short: "Remove the worktrees and branches of closed tasks whose branch is merged (--force: also unmerged dropped ones, " +
			"their work kept in git first)",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if noPreserve && !force {
				return errors.New("--no-preserve goes with --force: only a forced collection removes work that is not merged")
			}

			// No state lock for the whole run: removing many worktrees takes minutes, and every other zmina waits on the
			// lock. The ledger takes it for one task at a time, while it reads the task again and removes its worktree (or
			// drops its record), and leaves a task whose record changed since it was judged.
			return a.ReadState(func(s *shift.Shift) error {
				l := a.Ledger(s)
				l.Hold = a.HoldState(s)

				got, err := l.GCWith(context.Background(), ledger.GCOptions{DryRun: dryRun, Force: force, DropGone: dropGone,
					NoPreserve: noPreserve})
				if err != nil {
					return err
				}

				if len(got) == 0 {
					fmt.Fprintln(a.Out, "nothing to collect")
				}

				a.printCollected(got, dryRun, dropGone)

				return nil
			})
		},
	}

	c.Flags().BoolVar(&dryRun, "dry-run", false, "say what would be removed")
	c.Flags().BoolVar(&force, "force", false, "also remove dropped tasks' unmerged branches and changes; the commits and the "+
		"uncommitted changes are kept in git first (a zmina-preserve/ branch, a refs/zmina-preserve-dirty/ ref), and a task "+
		"whose work cannot be kept is not removed")
	c.Flags().BoolVar(&noPreserve, "no-preserve", false, "with --force: remove the work without keeping it, also when it "+
		"could not be kept")
	c.Flags().BoolVar(&dropGone, "drop-gone", false,
		"also drop the worktree record of a closed task whose repository and worktree directory are both gone")

	return c
}

// printCollected is what `task gc` says: a line for each task, one line for each repository that is not where its
// tasks record it, and a summary.
func (a *app) printCollected(got []ledger.Collected, dryRun, dropGone bool) {
	rest, missing := ledger.GroupMissing(got)

	removed, dropped, kept := 0, 0, 0

	for _, c := range rest {
		switch {
		case c.Kept != "":
			kept++

			fmt.Fprintf(a.Out, "%s: kept: %s\n", c.ID, c.Kept)
		case c.Dropped && dryRun:
			dropped++

			fmt.Fprintf(a.Out, "%s: would drop the worktree record of %s\n", c.ID, c.Detail)
		case c.Dropped:
			dropped++

			fmt.Fprintf(a.Out, "%s: dropped the worktree record of %s\n", c.ID, c.Detail)
		case dryRun:
			removed++

			fmt.Fprintf(a.Out, "%s: would remove %s\n", c.ID, c.Detail)

			if c.WouldPreserve {
				fmt.Fprintf(a.Out, "%s: its unmerged commits and uncommitted changes, if it has any, would be kept in git first (ignored files are not)\n", c.ID)
			}
		default:
			removed++

			fmt.Fprintf(a.Out, "%s: removed %s\n", c.ID, c.Detail)
		}

		a.printPreserved(c)
	}

	noTree := 0

	for _, m := range missing {
		kept += len(m.Tasks)
		noTree += m.NoTree

		fmt.Fprintln(a.Out, m.Line())
	}

	if len(missing) > 0 {
		fmt.Fprintln(a.Out, "zmina task relocate <old-repo-path> <new-repo-path> points their records at the new place")
	}

	if noTree > 0 && !dropGone {
		fmt.Fprintf(a.Out, "%d of them have no worktree directory left: zmina task gc --drop-gone drops those worktree records\n", noTree)
	}

	if len(got) == 0 {
		return
	}

	verb := [3]string{"removed", "dropped", "kept"}
	if dryRun {
		verb = [3]string{"would remove", "would drop", "kept"}
	}

	summary := fmt.Sprintf("%s %d", verb[0], removed)

	if dropGone || dropped > 0 {
		summary += fmt.Sprintf(", %s %d worktree records", verb[1], dropped)
	}

	fmt.Fprintf(a.Out, "%s, %s %d\n", summary, verb[2], kept)
}

// printPreserved says where the work of a collected task was kept before its worktree went, and how to get it back: a
// branch for the commits, a worktree that checks the uncommitted changes out. Nothing for a task that had none.
func (a *app) printPreserved(c ledger.Collected) {
	p := c.Preserved
	if p.Empty() {
		return
	}

	repo := txt.QuoteArg(c.Repo)
	dir := "<a new directory>"

	for _, b := range p.Branches {
		fmt.Fprintf(a.Out, "%s: kept %d commit(s) beyond the base on branch %s; restore: git -C %s worktree add %s %s\n", c.ID, b.Commits,
			b.Name, repo, dir, b.Name)
	}

	if p.Dirty != "" {
		over := ""
		if p.DirtyOver != "" {
			over = " (a commit over " + p.DirtyOver + ")"
		}

		fmt.Fprintf(a.Out, "%s: kept its uncommitted changes, untracked files included (ignored files are not kept), as %s%s; restore: git -C %s worktree add --detach %s %s\n",
			c.ID, p.Dirty, over, repo, dir, p.Dirty)
	}

	if p.Index != "" {
		over := ""
		if p.IndexOver != "" {
			over = " (a commit over " + p.IndexOver + ")"
		}

		fmt.Fprintf(a.Out, "%s: kept what its own index holds, which is neither the commit nor the files (a file staged and gone from the disk, an ignored file added with force), as %s%s; restore: git -C %s worktree add --detach %s %s\n",
			c.ID, p.Index, over, repo, dir, p.Index)
	}
}

func (a *app) printJSON(v any) error {
	enc := json.NewEncoder(a.Out)
	enc.SetIndent("", "  ")

	return enc.Encode(v)
}
