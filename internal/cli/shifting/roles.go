package shifting

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/iamnikolie/zmina/internal/alarm"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/roleops"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/screenview"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/spf13/cobra"
)

// The role commands, and the group each is listed in (attach registers in its own file).
func init() {
	commands.Add(cli.GroupSetup, build((*area).initCommand))
	commands.Add(cli.GroupOwner, build((*area).lsCommand))
	commands.Add(cli.GroupOwner, build((*area).upCommand))
	commands.Add(cli.GroupOwner, build((*area).downCommand))
	commands.Add(cli.GroupDispatcher, build((*area).restartCommand))
	commands.Add(cli.GroupOwner, build((*area).peekCommand))
}

func (a *area) initCommand() *cobra.Command {
	var (
		force  bool
		agents string
	)

	c := &cobra.Command{
		Use:   "init",
		Short: "Write a starter crew file with the dispatcher and every role that has an AGENT.md",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			path := a.CrewPath()
			if _, err := os.Stat(path); err == nil && !force {
				return fmt.Errorf("%s exists; --force overwrites it", path)
			}

			if err := fsx.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				return err
			}

			if agents == "" {
				agents = cli.TildeHome(filepath.Join(filepath.Dir(path), "agents"))
			}

			if err := fsx.WriteFile(path, []byte(crew.Starter(agents)), 0o600); err != nil {
				return err
			}

			if _, err := crew.Load(path); err != nil {
				return err
			}

			fmt.Fprintln(a.Out, "wrote", path)
			fmt.Fprintln(a.Out, "bypass: on — the roles run without permission prompts; zmina bypass off brings them back")
			fmt.Fprintln(a.Out, "to set: notify: [<a command that pushes its last word to your phone>] (or plugins:), so what "+
				"waits on you reaches you, or notify: off; later_sweep: {role: dispatcher}, so parked items get a verdict "+
				"instead of piling up")

			if _, err := os.Stat(filepath.Join(crew.ExpandHome(agents), "dispatcher", "AGENT.md")); err != nil {
				fmt.Fprintln(a.Out, "no", filepath.Join(agents, "dispatcher", "AGENT.md"), "yet: the dispatcher boots "+
					"without a routing procedure — the repository's examples/ has one to start from")
			}

			a.sayGitFirst(path)

			return nil
		},
	}

	c.Flags().BoolVar(&force, "force", false, "overwrite an existing crew file")
	c.Flags().StringVar(&agents, "agents", "", "directory of <role>/AGENT.md boot documents (default: agents/ next "+
		"to the crew file)")

	return c
}

// sayGitFirst says what a new crew file still needs before zmina up takes it: a commit.
func (a *area) sayGitFirst(path string) {
	switch crew.ReadSource(path).State {
	case crew.SourceClean:
		return
	case crew.SourceNoRepo:
	default:
		fmt.Fprintln(a.Out, "before zmina up: commit the crew file, a crew starts only from a committed one")

		return
	}

	zmina := "zmina"
	if crew.Tilde(path) != "~/.zmina/crew.yaml" {
		if abs, err := filepath.Abs(path); err == nil {
			path = abs
		}

		zmina += " --crew " + txt.QuoteArg(path)
	}

	fmt.Fprintf(a.Out, "before zmina up: put the crew file into a git repository, a crew starts only from a committed one\n"+
		"  git init ~/zmina-crew\n  %s crew source ~/zmina-crew/crew.yaml\n", zmina)
}

func (a *area) lsCommand() *cobra.Command {
	var asJSON, all, wide bool

	c := &cobra.Command{
		Use:   "ls [<node>/<crew>] [role...]",
		Short: "List the roles: up ones a line each, the down ones in one line (--all, --wide, or name roles for more); <node>/<crew>: another crew's",
		RunE: func(cmd *cobra.Command, args []string) error {
			done, args, err := a.RunRemote(cmd, args, false)
			if done || err != nil {
				return err
			}

			return a.ReadState(func(s *shift.Shift) error {
				views, err := pickViews(s.Views(), args)
				if err != nil {
					return err
				}

				if asJSON {
					a.WarnStanding(s)

					return a.PrintJSON(views)
				}

				views = shift.FoldUnderLeads(views)

				if wide || len(args) > 0 {
					return a.lsWide(s, views, len(args) > 0)
				}

				return a.lsCompact(s, views, all)
			})
		},
	}

	c.Flags().BoolVar(&asJSON, "json", false, "JSON output")
	c.Flags().BoolVar(&all, "all", false, "a line for every role, the down ones too")
	c.Flags().BoolVar(&wide, "wide", false, "every role with its session, keep and about")

	return c
}

// pickViews keeps the named roles (and their copies: dev names dev#2 too), in the crew's order.
func pickViews(views []shift.View, names []string) ([]shift.View, error) {
	if len(names) == 0 {
		return views, nil
	}

	var out []shift.View

	for _, n := range names {
		found := false

		for _, v := range views {
			if base, _, _ := shift.SplitInstance(v.Role); v.Role == n || base == n {
				out = append(out, v)
				found = true
			}
		}

		if !found {
			return nil, fmt.Errorf("no role %q in the crew", n)
		}
	}

	return out, nil
}

// lsCompact is the default view: a line per role that is not down (state and status, for how long, context,
// tasks), then the down roles in one line, each with what is worth knowing about it in brackets.
func (a *area) lsCompact(s *shift.Shift, views []shift.View, all bool) error {
	var rows, down []shift.View

	for _, v := range views {
		if v.State == shift.PresenceDown && !all {
			down = append(down, v)
		} else {
			rows = append(rows, v)
		}
	}

	head := shiftLine(s) + fmt.Sprintf(" · %d up, %d down", len(views)-countDown(views), countDown(views))
	fmt.Fprintln(a.Out, head)

	if n := s.Standing(); n != "" {
		fmt.Fprintln(a.Out, n)
	}

	if line := dispatchLine(s.Crew, a.CrewKey(), s.Now()); line != "" {
		fmt.Fprintln(a.Out, line)
	}

	w := tabwriter.NewWriter(a.Out, 0, 0, 2, ' ', 0)
	under := leadCells(rows)

	for i, v := range rows {
		role := under[i]
		if v.Role == s.Crew.Dispatcher {
			role += " *"
		}

		state := roleCell(v)

		// A rotation in flight is said where the status is.
		if mark := rotationMark(v, time.Now()); mark != "" {
			state += " " + mark
		}

		// A role the crew file places on another node is not this node's: up here, it is a mistake the line shows.
		if mark := placeMark(v); mark != "" {
			state += " " + mark
		}

		// A temporary role says so, and until when: it is removed then.
		if v.Temp {
			state += " (" + tempMark(v) + ")"
		}

		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", role, state, shortSince(v), contextCell(v), txt.Dash(strings.Join(v.Tasks, ",")))
	}

	if err := w.Flush(); err != nil {
		return err
	}

	if len(down) > 0 {
		names := make([]string, 0, len(down))
		for _, v := range down {
			names = append(names, v.Role+downMarks(v))
		}

		fmt.Fprintln(a.Out, "down: "+strings.Join(names, ", "))
	}

	if n := len(cli.LaterStore(s.Crew).Parked()); n > 0 {
		fmt.Fprintf(a.Out, "later: %d parked (zmina later ls)\n", n)
	}

	if line := lesson.Line(s.Crew); line != "" {
		fmt.Fprintln(a.Out, line)
	}

	if line := flowLine(s.Crew, s.Now()); line != "" {
		fmt.Fprintln(a.Out, line)
	}

	for _, line := range sourceFooter(s) {
		fmt.Fprintln(a.Out, line)
	}

	for _, line := range append(holdFooter(s), oldModeLines(views)...) {
		fmt.Fprintln(a.Out, line)
	}

	return nil
}

// leadCells are the role cells of rows folded under their leads (shift.FoldUnderLeads): a worker right under its lead's
// rows (or a fellow worker's) is indented with └, one whose lead is not listed above it says whom it works under.
func leadCells(rows []shift.View) []string {
	cells := make([]string, len(rows))
	group := ""

	for i, v := range rows {
		base, _, _ := shift.SplitInstance(v.Role)

		switch {
		case v.Lead == "":
			cells[i], group = v.Role, base
		case group == v.Lead:
			cells[i] = "└ " + v.Role
		default:
			cells[i], group = v.Role+" (under "+v.Lead+")", v.Lead
		}
	}

	return cells
}

// roleCell is a role's state and status as the compact zmina ls writes them, and zmina peek --why says them again: `up idle
// (dialog)`. Both read it from the one look at the role (shift.Look).
func roleCell(v shift.View) string {
	state := stateCell(v)
	if v.Status != "" {
		state += " " + statusCell(v)
	}

	if v.Prompt {
		state += " (dialog)"
	}

	return state
}

func countDown(views []shift.View) int {
	n := 0

	for _, v := range views {
		if v.State == shift.PresenceDown {
			n++
		}
	}

	return n
}

// failedMarks says what a role's failed lines are: those that may have reached it need attention, the rest could not be
// typed (queue ls tells them apart).
func failedMarks(v shift.View) []string {
	var m []string

	if v.Attention > 0 {
		m = append(m, fmt.Sprintf("%d %s", v.Attention, txt.Plural(v.Attention, "line needs attention", "lines need attention")))
	}

	if n := v.Failed - v.Attention; n > 0 {
		m = append(m, fmt.Sprintf("%d failed %s", n, txt.Plural(n, "line", "lines")))
	}

	return m
}

// downMarks is what a down role's name carries in the compact view: its tasks, a broken mark, a bad dir, failed
// lines, its wake-up, its next scheduled run, its expiry. Empty for a plain down role.
func downMarks(v shift.View) string {
	var m []string

	if len(v.Tasks) > 0 {
		m = append(m, strings.Join(v.Tasks, ","))
	}

	if w := placeWords(v); w != "" {
		m = append(m, w)
	}

	if v.Lead != "" {
		m = append(m, "under "+v.Lead)
	}

	if mark := rotationMark(v, time.Now()); mark != "" {
		m = append(m, mark)
	}

	if v.Broken {
		m = append(m, "broken")
	}

	if e := v.Ended; endTold(e) {
		m = append(m, strings.TrimSpace("ended "+e.At.Local().Format("15:04")+" "+e.Exit))
	}

	if v.Problem != "" {
		m = append(m, "bad dir")
	}

	m = append(m, failedMarks(v)...)

	if !v.Asleep.IsZero() {
		m = append(m, "asleep until "+v.Asleep.Local().Format("Mon 15:04"))
	}

	if v.Sleeps {
		m = append(m, "asleep, a line wakes it")
	}

	if !v.NextRun.IsZero() {
		m = append(m, "next "+v.NextRun.Format("01-02 15:04"))
	}

	if v.Temp {
		m = append(m, tempMark(v))
	} else if !v.Expires.IsZero() {
		m = append(m, "expires "+v.Expires.Format("01-02"))
	}

	if len(m) == 0 {
		return ""
	}

	return " (" + strings.Join(m, " · ") + ")"
}

// shortSince is for how long the role has been in its state, in one unit or two: 3m, 4h12m, 2d.
func shortSince(v shift.View) string {
	if v.Since.IsZero() {
		return "-"
	}

	d := time.Since(v.Since)

	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	default:
		return fmt.Sprintf("%dd%dh", int(d.Hours()/24), int(d.Hours())%24)
	}
}

// lsWide is the whole table: session, keep and about too; with named roles also what each says it does.
func (a *area) lsWide(s *shift.Shift, views []shift.View, now bool) error {
	fmt.Fprintln(a.Out, shiftLine(s))

	if n := s.Standing(); n != "" {
		fmt.Fprintln(a.Out, n)
	}

	if line := dispatchLine(s.Crew, a.CrewKey(), s.Now()); line != "" {
		fmt.Fprintln(a.Out, line)
	}

	w := tabwriter.NewWriter(a.Out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ROLE\tSESSION\tSTATE\tSTATUS\tFOR\tCONTEXT\tTASKS\tKEEP\tABOUT")

	under := leadCells(views)

	for i, v := range views {
		role := under[i]
		if v.Role == s.Crew.Dispatcher {
			role += " *"
		}

		if mark := placeMark(v); mark != "" {
			role += " " + mark
		}

		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", role, v.Session, stateCell(v),
			txt.Dash(statusCell(v)), viewSince(v), contextCell(v), txt.Dash(strings.Join(v.Tasks, ",")), keepColumn(v), v.About)
	}

	if err := w.Flush(); err != nil {
		return err
	}

	for _, v := range views {
		if line := endLine(v); line != "" {
			fmt.Fprintln(a.Out, line)
		}
	}

	for _, v := range views {
		if last := rotationLast(v, time.Now()); last != "" {
			fmt.Fprintf(a.Out, "%s last rotation: %s\n", v.Role, last)
		}
	}

	for _, line := range append(holdFooter(s), oldModeLines(views)...) {
		fmt.Fprintln(a.Out, line)
	}

	if now {
		for _, v := range views {
			if v.Now != "" {
				fmt.Fprintf(a.Out, "%s now: %s\n", v.Role, v.Now)
			}
		}

		return nil
	}

	if n := len(cli.LaterStore(s.Crew).Parked()); n > 0 {
		fmt.Fprintf(a.Out, "later: %d parked (zmina later ls)\n", n)
	}

	if line := lesson.Line(s.Crew); line != "" {
		fmt.Fprintln(a.Out, line)
	}

	if line := flowLine(s.Crew, s.Now()); line != "" {
		fmt.Fprintln(a.Out, line)
	}

	for _, line := range sourceFooter(s) {
		fmt.Fprintln(a.Out, line)
	}

	return nil
}

// contextCell is how full the conversation is, with the role's context_max when it has one: 362k/150k; "long" after
// it when nothing of zmina's will shorten it (362k long).
func contextCell(v shift.View) string {
	cell := "-"
	if v.Context > 0 {
		cell = shift.Tokens(v.Context)
	}

	if v.ContextMax > 0 {
		cell += "/" + shift.Tokens(v.ContextMax)
	}

	if v.Long {
		cell += " long"
	}

	return cell
}

// oldModeLines names the roles that still run in the permission mode of before the last zmina bypass.
func oldModeLines(views []shift.View) []string {
	var old []string

	for _, v := range views {
		if v.OldMode {
			old = append(old, v.Role)
		}
	}

	if len(old) == 0 {
		return nil
	}

	return []string{"bypass was switched; still in the old mode until their turn ends: " + strings.Join(old, ", ") + " (zmina bypass)"}
}

func (a *area) upCommand() *cobra.Command {
	var (
		all, wholeShift     bool
		fresh, continueTask bool
		as                  int
		resume, taskID, dir string
	)

	c := &cobra.Command{
		Use: "up [role...]",
		Short: "Start roles (--all: every role that is down; --as N: copy N of one role; --resume: its last " +
			"conversation; --task T-n: in the task's worktree, handed the task; --shift: lift a stop, start the dispatcher)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if wholeShift {
				if err := onlyWith(cmd, args, false, "shift", "zmina up --shift"); err != nil {
					return err
				}

				return a.startShift()
			}

			var started []upStart

			upErr := a.WithState(func(s *shift.Shift) error {
				// --all starts the roles that are down and are this node's: a role the crew file places elsewhere is not.
				names, err := pickRoles(s, args, all, func(v shift.View) bool { return v.State == shift.PresenceDown && !v.Away })
				if err != nil {
					return err
				}

				if as != 0 {
					if len(names) != 1 || all {
						return errors.New("--as starts a copy of one role: zmina up dev --as 2")
					}

					names[0] = fmt.Sprintf("%s#%d", names[0], as)
				}

				if (resume != "" || taskID != "" || fresh || continueTask) && len(names) != 1 {
					return errors.New("--resume and --task start one role")
				}

				opts := shift.UpOptions{Resume: resume, Fresh: fresh}

				// --dir puts a conversation back where it ran (the way back a fresh restart names): with the id it resumes.
				if dir != "" {
					if resume == "" || resume == "last" || taskID != "" {
						return errors.New("--dir goes with --resume=<session id>, without --task")
					}

					if st, err := os.Stat(dir); err != nil || !st.IsDir() {
						return fmt.Errorf("--dir %s: no such directory: the conversation ran there; start it fresh", dir)
					}

					opts.Dir = dir
				}
				if continueTask && taskID == "" {
					opts.Resume = "last"
				}

				var t task.Task

				if taskID != "" {
					// Even an explicit --resume must refuse before starting the role.
					if why := s.Crew.TakesNoTask(names[0]); why != "" {
						return errors.New(why)
					}

					if t, err = cli.TaskStore(s.Crew).Get(task.Normalize(taskID)); err != nil {
						return err
					}

					if !t.State.Active() {
						return fmt.Errorf("%s is %s; only an active task gets a seat", t.ID, t.State)
					}

					if t.Worktree != "" {
						if st, err := os.Stat(t.Worktree); err != nil || !st.IsDir() {
							return fmt.Errorf("%s: its worktree %s is gone", t.ID, t.Worktree)
						}

						opts.Dir = t.Worktree
					}
				}

				var errs []error

				for _, n := range names {
					mode := "configured resume policy"
					if resume != "" {
						mode = "explicit resume " + resume
					}
					if t.ID != "" && resume == "" {
						var err error
						opts, mode, err = s.TaskStart(n, t, fresh, continueTask)
						if err != nil {
							errs = append(errs, err)
							continue
						}
					}
					// A fresh start of a role that holds tasks hands them, as the one that names a task does: the packet and the
					// line that says why, with a record of the start; a start that resumes, or of a role that holds none, is a plain up.
					up := s.UpWith
					if t.ID == "" {
						up = s.UpHanding
					}

					// A start is the owner's own act and goes on; the role's plan is held, and zmina says that nothing it is sent is delivered.
					if what, until, held := s.PlanHeldWhy(n, s.Now()); held {
						fmt.Fprintf(a.Err, "zmina: warning: %s: its plan is held (%s until %s): nothing is delivered to it but your own line, "+
							"and its boot is a model call you chose (zmina limits)\n", n, what, until.In(s.Crew.Location()).Format("15:04"))
					}

					if err := up(n, opts); err != nil {
						if !errors.Is(err, shift.ErrPartial) {
							errs = append(errs, upAgainHint(s, n, fresh, resume, err))

							continue
						}

						// Up, but its tasks were not handed: said, and the role is reported as started.
						errs = append(errs, err)
					}

					r, _ := s.Role(n)

					// Said once the lock is let go and a resumed start has had its moment: see below.
					st := upStart{name: n, resumed: s.Resumed(n) != "", lines: fmt.Sprintf("%s up as %s · zmina%s attach %s\n", n, r.Session, a.CrewArgs(), n)}

					if t.ID != "" {
						st.lines += fmt.Sprintf("%s conversation: %s\n", n, mode)
						if err := a.handTask(s, n, t); err != nil {
							errs = append(errs, err)
						}
					}

					started = append(started, st)
				}

				if len(started) > 0 {
					return shift.Partial(errors.Join(errs...)) // the roles that did start are saved
				}

				return errors.Join(errs...)
			})

			// A resumed conversation can end at once (claude finds no such conversation): said so, never «up». The
			// wait is outside the state lock, so nothing else waits on it.
			if slices.ContainsFunc(started, func(st upStart) bool { return st.resumed }) {
				time.Sleep(roleops.UpSettle)
			}

			var dead []error

			if rerr := a.ReadState(func(s *shift.Shift) error {
				for _, st := range started {
					if why := ""; st.resumed {
						if why = roleops.DeadWhy(s, st.name); why != "" {
							dead = append(dead, fmt.Errorf("%s ended right after its start: %s (zmina peek %s; zmina up %s --fresh)", st.name, why, st.name, st.name))

							continue
						}
					}

					fmt.Fprint(a.Out, st.lines)
				}

				return nil
			}); rerr != nil {
				dead = append(dead, rerr)
			}

			return errors.Join(append([]error{upErr}, dead...)...)
		},
	}

	c.Flags().BoolVar(&all, "all", false, "every role that is down")
	c.Flags().BoolVar(&wholeShift, "shift", false, "lift a stop of the shift and start the dispatcher")
	c.Flags().IntVar(&as, "as", 0, "start copy N (2-9) of the role, as <role>#N under <session>-N")
	c.Flags().StringVar(&resume, "resume", "", "resume the role's last conversation, or --resume=<session id>")
	c.Flags().Lookup("resume").NoOptDefVal = "last"
	c.Flags().StringVar(&dir, "dir", "", "with --resume=<session id>: start it in that directory, where the conversation ran")
	c.Flags().StringVar(&taskID, "task", "", "start in the task's worktree (when it has one) and queue the task for it")

	c.Flags().BoolVar(&fresh, "fresh", false, "start a new conversation; for tasks, bypass saved task conversation")
	c.Flags().BoolVar(&continueTask, "continue", false, "require a compatible task conversation (--task) or the last role conversation")
	c.MarkFlagsMutuallyExclusive("fresh", "continue", "resume")
	return c
}

// handTask gives a task to the role just started for it: the task names the role, and the role's first line is
// the task.
func (a *area) handTask(s *shift.Shift, name string, t task.Task) error {
	if t.Role != name {
		updated, err := a.Ledger(s).Set(t.ID, ledger.Change{Role: name})
		if err != nil {
			return err
		}
		t = updated
	}

	if _, err := s.HandTask(name, t); err != nil {
		return err
	}

	fmt.Fprintf(a.Out, "%s handed to %s; it gets the task once booted\n", t.ID, name)

	return nil
}

func (a *area) downCommand() *cobra.Command {
	var all, force, clear, wholeShift bool
	var as int
	var until, note string

	c := &cobra.Command{
		Use: "down [role...]",
		Short: "End roles with /exit into an empty input line (--all: every role up but the dispatcher; --shift: stop the shift; " +
			"<role> --until <when>: put it to sleep)",
		RunE: func(cmd *cobra.Command, args []string) error {
			switch {
			case wholeShift:
				if err := onlyWith(cmd, args, false, "shift", "zmina down --shift [--clear]", "clear"); err != nil {
					return err
				}

				return a.stopShift(clear)
			case cmd.Flags().Changed("until"):
				line := "zmina down <role> --until <when> [--note <file>] [--clear]"
				if err := onlyWith(cmd, args, true, "until", line, "note", "clear"); err != nil {
					return err
				}

				if len(args) != 1 || until == "" {
					return errors.New("--until puts one role to sleep: " + line)
				}

				return roleops.SleepRole(a.App, cmd, args[0], until, note, clear)
			case note != "":
				return errors.New("--note is what a role is told when it wakes: zmina down <role> --until <when> --note <file>")
			}

			return roleops.DownRoles(a.App, func(s *shift.Shift) ([]string, error) {
				if cmd.Flags().Changed("as") {
					if all || len(args) != 1 || as < 2 || as > 9 || strings.Contains(args[0], "#") {
						return nil, errors.New("--as ends copy N (2-9) of one role: zmina down dev --as 2 (or zmina down 'dev#2')")
					}
					args = []string{fmt.Sprintf("%s#%d", args[0], as)}
				}
				return pickRoles(s, args, all, func(v shift.View) bool {
					return v.State == shift.PresenceUp && v.Role != s.Crew.Dispatcher
				})
			}, shift.DownOptions{Force: force, Clear: clear}, false, true)
		},
	}

	c.Flags().BoolVar(&all, "all", false, "every role that is up, but the dispatcher")
	c.Flags().IntVar(&as, "as", 0, "end copy N (2-9) of one role, as <role>#N")
	c.Flags().BoolVar(&force, "force", false, "also end the dispatcher")
	c.Flags().BoolVar(&clear, "clear", false, "drop a draft (C-c) or close a dialog (Escape) first instead of refusing")
	c.Flags().BoolVar(&wholeShift, "shift", false, "stop the shift: the ticker starts nothing, then every role goes down, the dispatcher too")
	c.Flags().StringVar(&until, "until", "", "put the role to sleep, holding what it holds, and wake it then: "+alarm.WhenHelp)
	c.Flags().StringVar(&note, "note", "", "with --until: a markdown file with what it is told when it wakes (- reads stdin)")

	return c
}

func (a *area) restartCommand() *cobra.Command {
	var clear, fresh, continueLast bool
	var own shift.Own

	c := &cobra.Command{
		Use:   "restart <role>",
		Short: "End and start a role using its configured resume policy (--fresh or --continue override it); from its own session, once that turn ends, on the same conversation",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			if own.Pane != 0 {
				return a.ownRestart(name, own, fresh, continueLast, clear)
			}

			var (
				opts   shift.UpOptions
				asked  shift.Own
				inside bool
			)

			err := a.WithState(func(s *shift.Shift) error {
				var err error
				if asked, inside = s.Inside(name, os.Getpid(), cli.CallerSession(s, name)); inside {
					// Checked now, so a restart that cannot go on fails here, to the role that asked.
					if _, err = s.OwnRestartOptions(name, fresh, continueLast); err != nil {
						return err
					}

					s.Log(name, "restart-pending", "", "asked from its own session: once this turn ends")

					return nil
				}

				opts, err = s.RestartOptions(name, fresh, continueLast)
				return err
			})
			if err != nil {
				return err
			}

			if inside {
				return a.handOwnRestart(name, asked, fresh, continueLast, clear)
			}

			return roleops.Restart(a.App, name, opts, clear)
		},
	}

	c.Flags().BoolVar(&clear, "clear", false, "drop a draft (C-c) or close a dialog (Escape) first instead of refusing")

	c.Flags().BoolVar(&fresh, "fresh", false, "start a new conversation, ignoring resume policy")
	c.Flags().BoolVar(&continueLast, "continue", false, "resume the last known conversation (fail if unknown)")
	c.MarkFlagsMutuallyExclusive("fresh", "continue")
	// The detached half of a restart a role ran from its own session: the pid in its pane and its start then.
	c.Flags().IntVar(&own.Pane, "after-turn", 0, "")
	c.Flags().Int64Var(&own.Started, "started", 0, "")
	_ = c.Flags().MarkHidden("after-turn")
	_ = c.Flags().MarkHidden("started")

	return c
}

// ownRestartWait is the longest the detached half of a restart a role ran from its own session waits for that turn
// to end; ownRestartPoll is how often it looks.
var (
	ownRestartWait = 30 * time.Minute
	ownRestartPoll = time.Second
)

// handOwnRestart hands a restart a role ran from its own session to a detached zmina: run here, putting the role down
// would end this very command (a claude's /exit takes its tools along; a shared Codex bridge interrupts the turn).
func (a *area) handOwnRestart(name string, own shift.Own, fresh, continueLast, clear bool) error {
	args := []string{"--crew", a.CrewPath(), "restart", name, "--after-turn", strconv.Itoa(own.Pane),
		"--started", strconv.FormatInt(own.Started, 10)}
	for _, f := range []struct {
		flag string
		on   bool
	}{{"--fresh", fresh}, {"--continue", continueLast}, {"--clear", clear}} {
		if f.on {
			args = append(args, f.flag)
		}
	}

	spawn := a.Spawn
	if spawn == nil {
		spawn = cli.SpawnDetached
	}

	if err := spawn(args); err != nil {
		return fmt.Errorf("%s: restart from its own session: %w", name, err)
	}

	how := "on this conversation"
	if fresh {
		how = "on a fresh conversation"
	}

	fmt.Fprintf(a.Out, "%s restarts once this turn ends, %s (run from its own session: a process of its own does it; zmina log --role %s)\n",
		name, how, name)

	return nil
}

// ownRestart is the detached half of a restart a role ran from its own session: it waits for that turn to end, then
// restarts that very session on its conversation. Whether it may is decided under the lock that begins the down,
// so a session that replaced it, a new turn, or a competing restart is left alone. A failure is told to the
// dispatcher, as no one waits for this process.
func (a *area) ownRestart(name string, own shift.Own, fresh, continueLast, clear bool) error {
	// The role's session going down must not take this one with it.
	signal.Ignore(syscall.SIGHUP)

	err := a.runOwnRestart(name, own, fresh, continueLast, clear)
	if err == nil {
		return nil
	}

	gone := errors.Is(err, shift.ErrOwnGone)
	_ = a.WithState(func(s *shift.Shift) error {
		if gone {
			s.Log(name, "restart-skipped", "", err.Error())

			return nil
		}

		s.Log(name, "restart-failed", "", err.Error())
		s.AddNotes([]string{name + ": the restart it asked for from its own session failed: " + cli.OneLine(err.Error()) +
			"; restart it from another session (zmina restart " + name + " --continue)"})

		return nil
	})

	if gone {
		return nil
	}

	return err
}

func (a *area) runOwnRestart(name string, own shift.Own, fresh, continueLast, clear bool) error {
	var (
		opts  shift.UpOptions
		wait  bool
		claim time.Time
	)

	for deadline := time.Now().Add(ownRestartWait); ; time.Sleep(ownRestartPoll) {
		if err := a.awaitOwnTurn(name, own, deadline); err != nil {
			return err
		}

		err := a.WithState(func(s *shift.Shift) error {
			var err error
			opts, wait, claim, err = s.ClaimOwnRestart(name, own, fresh, continueLast, clear)
			return err
		})
		if err == nil {
			break
		}

		if !errors.Is(err, shift.ErrOwnTurnRuns) {
			return err
		}

		if time.Now().After(deadline) {
			return fmt.Errorf("its turn did not end within %s", ownRestartWait)
		}
	}

	if wait {
		s, err := a.NewShift()
		if err != nil {
			return err
		}

		s.WaitGone([]string{name}, shift.ExitWait)
	}

	return a.WithState(func(s *shift.Shift) error {
		if err := s.FinishOwnRestart(name, claim, opts); err != nil {
			return err
		}

		fmt.Fprintln(a.Out, name, "restarted")

		return nil
	})
}

// awaitOwnTurn waits, without the lock, until the turn that asked for the restart looks over, so the lock is taken
// only to check and claim it; the check that counts is ClaimOwnRestart's, under the lock.
func (a *area) awaitOwnTurn(name string, own shift.Own, deadline time.Time) error {
	s, err := a.NewShift()
	if err != nil {
		return err
	}

	for ; ; time.Sleep(ownRestartPoll) {
		if st, err := shift.Read(s.Crew.StateDir()); err == nil {
			s.State = st
			s.State.FoldWas(s.Crew.Was())

			over, gone := s.OwnTurnOver(name, own)
			if gone {
				return shift.ErrOwnGone
			}

			if over {
				return nil
			}
		}

		if time.Now().After(deadline) {
			return fmt.Errorf("its turn did not end within %s", ownRestartWait)
		}
	}
}

func (a *area) peekCommand() *cobra.Command {
	var (
		lines            int
		raw, why, asJSON bool
	)

	c := &cobra.Command{
		Use:   "peek [<node>/<crew>] <role>",
		Short: "A role's state, then the last lines of its screen without blank lines, rules and footer (--raw: as is; --why: why its status is what it is); <node>/<crew>: another crew's",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			done, args, err := a.RunRemote(cmd, args, false)
			if done || err != nil {
				return err
			}

			switch len(args) {
			case 0:
				return errors.New("peek takes a role after the address: zmina peek <node>/<crew> <role>")
			case 2:
				return fmt.Errorf("%q is no <node>/<crew> address: zmina peek <role>, or zmina peek <node>/<crew> <role>", args[0])
			}

			if why {
				return a.explain(args[0], asJSON)
			}

			if asJSON {
				return errors.New("--json goes with --why")
			}

			return a.ReadState(func(s *shift.Shift) error {
				if raw {
					if lines <= 0 {
						lines = 40
					}

					text, err := s.Peek(args[0], lines)
					if err != nil {
						return err
					}

					fmt.Fprintln(a.Out, text)

					return nil
				}

				if lines <= 0 {
					lines = 20
				}

				text, err := s.Peek(args[0], max(3*lines, 60))
				if err != nil {
					return err
				}

				for _, v := range s.Views() {
					if v.Role == args[0] {
						fmt.Fprintln(a.Out, peekHead(v))
					}
				}

				fmt.Fprintln(a.Out, screenview.Reader{Rules: s.ScreenRules()}.CompactScreen(text, lines))

				return nil
			})
		},
	}

	c.Flags().IntVarP(&lines, "lines", "n", 0, "how many lines (default 20; 40 with --raw)")
	c.Flags().BoolVar(&raw, "raw", false, "the screen as it is: blank lines, rules and the footer too")
	c.Flags().BoolVar(&why, "why", false, "say why the role's status is what it is: the source that decided (hook record, session file, screen rule) with its evidence, the sources that lost, and what holds its queue")
	c.Flags().BoolVar(&asJSON, "json", false, "with --why: JSON output")

	return c
}

// peekHead is peek's first line: the role's state and status, for how long, its context and tasks.
func peekHead(v shift.View) string {
	parts := []string{v.Role, strings.TrimSpace(stateCell(v)+" "+statusWords(v)) + " " + shortSince(v)}
	if v.Prompt {
		parts = append(parts, "dialog on screen")
	}

	if c := contextCell(v); c != "-" {
		parts = append(parts, c)
	}

	if len(v.Tasks) > 0 {
		parts = append(parts, strings.Join(v.Tasks, ","))
	}

	return strings.Join(parts, " · ")
}

func stateCell(v shift.View) string {
	out := string(v.State)

	switch {
	case v.Broken:
		out += " (broken)"
	case v.State != shift.PresenceUnknown && v.Problem != "":
		out += " (bad dir)"
	}

	for _, mark := range failedMarks(v) {
		out += " (" + mark + ")"
	}

	if !v.Asleep.IsZero() {
		out += " (asleep until " + v.Asleep.Local().Format("Mon 15:04") + ")"
	}

	return out
}

// statusCell is the role's status and, for one that cannot be read, why: the session file Claude Code keeps for it is
// empty or cut short (zmina doctor names it, and the role to restart).
func statusCell(v shift.View) string {
	if v.StatusError != "" {
		return v.Status + " (session file unreadable; zmina doctor)"
	}

	return statusWords(v)
}

// statusWords is the role's status and, for one that waits, what on: `waiting (question)` or `waiting (permission)`;
// for one idle since a turn that ended on an API error, that: `idle (last turn ended in an API error: …)`; a usage limit says
// so, with when it lifts when the message gave it, and an account problem says it needs the owner.
func statusWords(v shift.View) string {
	switch {
	case v.WaitingFor != "":
		return v.Status + " (" + v.WaitingFor + ")"
	case v.TurnError != "":
		return v.Status + " (last turn ended in an API error" + turnErrorKind(v) + ": " + txt.Clip(v.TurnError, 60) + ")"
	}

	return v.Status
}

// turnErrorKind is the words after "an API error" that say what kind it was, after a comma: nothing for a transient one.
func turnErrorKind(v shift.View) string {
	c := shift.FailureClass{Kind: shift.FailureKind(v.TurnErrorKind), Reset: v.TurnErrorReset}

	w := c.Words()

	switch {
	case w != "" && !v.TurnErrorHeldUntil.IsZero() && !v.PlanHeldUntil.IsZero() && !v.TurnErrorHeldUntil.After(v.PlanHeldUntil):
		// The plan's hold keeps the queue as long: it is the one said, and the line waits for whichever ends later.
		w += ", queue held for the " + v.PlanHeld + " until " + v.PlanHeldUntil.Format("15:04 MST")
	case w != "" && !v.TurnErrorHeldUntil.IsZero():
		w += ", queue held until " + v.TurnErrorHeldUntil.Format("15:04 MST")
	}

	if w != "" {
		return ", " + w
	}

	return ""
}

// shiftLine is the line above the table: when the ticker last beat, and whether the shift is stopped.
func shiftLine(s *shift.Shift) string {
	line := "ticker: "

	switch last := s.State.LastTick; {
	case last.IsZero():
		line += "no beat recorded yet (zmina ticker status)"
	case time.Since(last) > 3*time.Minute:
		line += "no beat for " + txt.Age(time.Since(last)) + " — zmina ticker status, tick.log"
	default:
		line += "beat " + time.Since(last).Round(time.Second).String() + " ago"
	}

	if s.Crew.IsRetired() {
		return line + " · RETIRED"
	}

	if !s.State.Stopped.IsZero() {
		line += " · shift STOPPED since " + s.State.Stopped.Format("01-02 15:04") + " (zmina up --shift)"
	}

	return line
}

// upStart is a role up started: what to say of it, once a resumed start is seen to live.
type upStart struct {
	name, lines string
	resumed     bool
}

// endTold is whether zmina ls tells of a down role's last end: one that came soon after its start, or with an exit status
// other than 0. A session ended by a person with /exit is not news.
func endTold(e *shift.RoleEnd) bool {
	return e != nil && (e.Early || (e.Exit != "" && e.Exit != "status 0"))
}

// endLine is the wide view's line on how a down role's last session ended (endTold): when, its exit status, its last
// line, the file its last screen was kept in. Empty when there is none to tell.
func endLine(v shift.View) string {
	e := v.Ended
	if !endTold(e) {
		return ""
	}

	parts := []string{e.At.Local().Format("01-02 15:04")}

	if e.Early {
		parts[0] += " on boot"
	}

	if e.Exit != "" {
		parts = append(parts, e.Exit)
	}

	switch {
	case e.Last != "":
		parts = append(parts, fmt.Sprintf("last line %q", e.Last))
	case e.Screen != "" || e.Exit != "":
		parts = append(parts, "printed nothing")
	}

	if e.Screen != "" {
		parts = append(parts, "screen "+e.Screen)
	}

	return v.Role + " ended " + strings.Join(parts, ", ")
}

// upAgainHint names restart when up asked for a fresh or resumed start of a role that is up: up starts roles that
// are down, and the plain error points at attach, which is not what the flag asked for.
func upAgainHint(s *shift.Shift, name string, fresh bool, resume string, err error) error {
	if !fresh && resume == "" {
		return err
	}

	if p, perr := s.Tmux.Probe(name); perr != nil || p.State != tmux.Up {
		return err
	}

	if fresh {
		return fmt.Errorf("%s is already up: zmina restart %s --fresh ends it and starts it on a new conversation", name, name)
	}

	return fmt.Errorf("%s is already up: --resume starts a role that is down (zmina down %s first)", name, name)
}

// placeMark is what zmina ls says of where a role runs, in brackets (placeWords).
func placeMark(v shift.View) string {
	if w := placeWords(v); w != "" {
		return "(" + w + ")"
	}

	return ""
}

// placeWords say where a role runs: a roaming role's nodes and the one that holds it now, wherever it is; another node's
// role, the node it is placed on; nothing for a role of this node.
func placeWords(v shift.View) string {
	switch {
	case v.Holder != "":
		return "roams: " + v.Place + "; held by " + txt.IfEmpty(strings.TrimPrefix(v.Holder, "-"), "no node") + txt.IfSet("; ", v.Hop)
	case v.Twin:
		return "twin: " + v.Place
	case v.Away:
		return "placed: " + v.Place
	}

	return ""
}
