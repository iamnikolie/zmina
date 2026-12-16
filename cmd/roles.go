package cmd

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

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/host"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/screenrules"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/txt"
)

// The role commands, and the group each is listed in (attach registers in its own file).
func init() {
	register(groupSetup, (*app).initCommand)
	register(groupOwner, (*app).lsCommand)
	register(groupOwner, (*app).upCommand)
	register(groupOwner, (*app).downCommand)
	register(groupDispatcher, (*app).restartCommand)
	register(groupOwner, (*app).sendCommand)
	register(groupOwner, (*app).peekCommand)
	register(groupPlumbing, (*app).keysCommand)
}

func (a *app) initCommand() *cobra.Command {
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
				agents = tildeHome(filepath.Join(filepath.Dir(path), "agents"))
			}

			if err := fsx.WriteFile(path, []byte(crew.Starter(agents)), 0o600); err != nil {
				return err
			}

			if _, err := crew.Load(path); err != nil {
				return err
			}

			fmt.Fprintln(a.Out, "wrote", path)
			fmt.Fprintln(a.Out, "to set: notify: [<a command that pushes its last word to your phone>] (or plugins:), so what "+
				"waits on you reaches you, or notify: off; later_sweep: {role: dispatcher}, so parked items get a verdict "+
				"instead of piling up")

			if _, err := os.Stat(filepath.Join(crew.ExpandHome(agents), "dispatcher", "AGENT.md")); err != nil {
				fmt.Fprintln(a.Out, "no", filepath.Join(agents, "dispatcher", "AGENT.md"), "yet: the dispatcher boots "+
					"without a routing procedure — the repository's examples/ has one to start from")
			}

			return nil
		},
	}

	c.Flags().BoolVar(&force, "force", false, "overwrite an existing crew file")
	c.Flags().StringVar(&agents, "agents", "", "directory of <role>/AGENT.md boot documents (default: agents/ next "+
		"to the crew file)")

	return c
}

func (a *app) lsCommand() *cobra.Command {
	var asJSON, all, wide bool

	c := &cobra.Command{
		Use:   "ls [<node>/<crew>] [role...]",
		Short: "List the roles: up ones a line each, the down ones in one line (--all, --wide, or name roles for more); <node>/<crew>: another crew's",
		RunE: func(cmd *cobra.Command, args []string) error {
			done, args, err := a.remote(cmd, args, false)
			if done || err != nil {
				return err
			}

			return a.ReadState(func(s *shift.Shift) error {
				views, err := pickViews(s.Views(), args)
				if err != nil {
					return err
				}

				if asJSON {
					a.warnStanding(s)

					return a.printJSON(views)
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
func (a *app) lsCompact(s *shift.Shift, views []shift.View, all bool) error {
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

	for _, line := range holdFooter(s) {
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
func (a *app) lsWide(s *shift.Shift, views []shift.View, now bool) error {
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

	for _, line := range holdFooter(s) {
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

func (a *app) upCommand() *cobra.Command {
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
					st := upStart{name: n, resumed: s.Resumed(n) != "", lines: fmt.Sprintf("%s up as %s · zmina attach %s\n", n, r.Session, n)}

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
				time.Sleep(upSettle)
			}

			var dead []error

			if rerr := a.ReadState(func(s *shift.Shift) error {
				for _, st := range started {
					if why := ""; st.resumed {
						if why = deadWhy(s, st.name); why != "" {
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
func (a *app) handTask(s *shift.Shift, name string, t task.Task) error {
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

func (a *app) downCommand() *cobra.Command {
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

				return a.sleepRole(cmd, args[0], until, note, clear)
			case note != "":
				return errors.New("--note is what a role is told when it wakes: zmina down <role> --until <when> --note <file>")
			}

			return a.downRoles(func(s *shift.Shift) ([]string, error) {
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
	c.Flags().StringVar(&until, "until", "", "put the role to sleep, holding what it holds, and wake it then: "+whenHelp)
	c.Flags().StringVar(&note, "note", "", "with --until: a markdown file with what it is told when it wakes (- reads stdin)")

	return c
}

// downRoles ends roles in three steps so the wait for /exit happens outside the lock: begin every down under it,
// wait up to ExitWait without it, then finish under it again. quietNotUp skips roles that were not up.
func (a *app) downRoles(names func(s *shift.Shift) ([]string, error), o shift.DownOptions, quietNotUp, routine bool) error {
	var (
		begun, waitFor []string
		errs           []error
	)

	err := a.WithState(func(s *shift.Shift) error {
		list, err := names(s)
		if err != nil {
			return err
		}

		for _, n := range list {
			wait, err := s.BeginDown(n, o)
			if err != nil {
				if !quietNotUp || !errors.Is(err, shift.ErrNotUp) {
					errs = append(errs, err)
				}

				continue
			}

			// A down by a seat of the crew of a seat with no open task is a routine one, not a down on purpose (zmina down only).
			if routine {
				s.ReleaseRoutineDown(n)
			}

			begun = append(begun, n)
			if wait {
				waitFor = append(waitFor, n)
			}
		}

		return nil
	})
	if err != nil {
		return err
	}

	if len(waitFor) > 0 {
		s, err := a.NewShift()
		if err != nil {
			return err
		}

		s.WaitGone(waitFor, shift.ExitWait)
	}

	if len(begun) > 0 {
		err = a.WithState(func(s *shift.Shift) error {
			for _, n := range begun {
				if err := s.FinishDown(n); err != nil {
					errs = append(errs, err)

					continue
				}

				fmt.Fprintln(a.Out, n, "down")
			}

			return nil
		})
	}

	return errors.Join(append(errs, err)...)
}

func (a *app) restartCommand() *cobra.Command {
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
				if asked, inside = s.Inside(name, os.Getpid(), callerSession(s, name)); inside {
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

			return a.restart(name, opts, clear)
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

// callerSession is the conversation this command runs in when a runtime's tool runs it, as role's: Claude Code and Codex name
// theirs in their tools' environment (a shared Codex daemon's tools carry no ZMINA_ROLE, but their thread). Both can be there: a
// daemon started from a Claude session's tool keeps that session (CLAUDE_CODE_SESSION_ID) in its environment, and so does every
// seat's tool on it. So the runtime of role says which one is its conversation: a Codex role's is its thread, any other's (a
// Claude role, the owner's hand, a name the crew does not know) its Claude session first.
func callerSession(s *shift.Shift, role string) string {
	claude, thread := os.Getenv("CLAUDE_CODE_SESSION_ID"), os.Getenv("CODEX_THREAD_ID")
	if r, err := s.Role(role); err == nil && r.IsCodex() && thread != "" {
		return thread
	}

	if claude != "" {
		return claude
	}

	return thread
}

// restart ends a role and starts it again with opts, in three steps like downRoles so that the wait for /exit happens
// outside the lock: begin the down (with the record of the rotation it is), wait, then finish it and start the role in one hold
// of the lock. A role that is not up is only started. A fresh start of a role that holds tasks hands them to it.
func (a *app) restart(name string, opts shift.UpOptions, clear bool) error {
	var (
		begun, wait bool
		claim       time.Time
	)

	err := a.WithState(func(s *shift.Shift) error {
		if _, err := s.Role(name); err != nil {
			return err
		}

		var err error

		wait, claim, err = s.BeginRotationDown(name, shift.KindManual, shift.DownOptions{Force: true, Clear: clear})

		switch {
		case errors.Is(err, shift.ErrNotUp):
			return nil
		case err != nil:
			return err
		}

		begun = true

		return nil
	})
	if err != nil {
		return err
	}

	if wait {
		s, err := a.NewShift()
		if err != nil {
			return err
		}

		s.WaitGone([]string{name}, shift.ExitWait)
	}

	return a.WithState(func(s *shift.Shift) error {
		id := ""

		if begun {
			var err error

			if id, err = s.FinishRotationDown(name, claim); err != nil {
				return err
			}

			fmt.Fprintln(a.Out, name, "down")
		}

		err := s.StartRotation(name, id, opts, shift.KindManual)
		if err == nil || errors.Is(err, shift.ErrPartial) {
			// Up: a hand-out that failed is the error, and what was done is kept.
			fmt.Fprintln(a.Out, name, "restarted")
		}

		return err
	})
}

// ownRestartWait is the longest the detached half of a restart a role ran from its own session waits for that turn
// to end; ownRestartPoll is how often it looks.
var (
	ownRestartWait = 30 * time.Minute
	ownRestartPoll = time.Second
)

// handOwnRestart hands a restart a role ran from its own session to a detached zmina: run here, putting the role down
// would end this very command (a claude's /exit takes its tools along; a shared Codex bridge interrupts the turn).
func (a *app) handOwnRestart(name string, own shift.Own, fresh, continueLast, clear bool) error {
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
		spawn = spawnDetached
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
func (a *app) ownRestart(name string, own shift.Own, fresh, continueLast, clear bool) error {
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
		s.AddNotes([]string{name + ": the restart it asked for from its own session failed: " + oneLine(err.Error()) +
			"; restart it from another session (zmina restart " + name + " --continue)"})

		return nil
	})

	if gone {
		return nil
	}

	return err
}

func (a *app) runOwnRestart(name string, own shift.Own, fresh, continueLast, clear bool) error {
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
func (a *app) awaitOwnTurn(name string, own shift.Own, deadline time.Time) error {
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

// queueSend queues a line for a role with the facts of its card, lets it go at once when the role can take it, and says what became
// of it: it is the delivery of `send --when-idle`, and of the owner's answer a plugin gives.
func (a *app) queueSend(s *shift.Shift, role, text string, facts shift.Facts) error {
	id, err := s.QueueTrackedFrom(role, text, facts)
	if err != nil {
		return err
	}

	// It goes now when the role can take it, else with the beat. Its own line is the last one queued: it
	// went when it is no longer waiting (a line before it takes the pass first).
	rs := s.State.Role(role)
	queued := rs.Inbox[len(rs.Inbox)-1]
	s.DeliverTo(role)
	went := !slices.Contains(rs.Inbox, queued) &&
		!slices.ContainsFunc(rs.Failed, func(f shift.Failed) bool {
			// A line that went in one post with others (a joined post) failed with them, as a part.
			return f.Line == queued || slices.ContainsFunc(f.Parts, func(p shift.Part) bool { return p.Line == queued })
		})

	var said string

	switch {
	case id != "" && went:
		said = fmt.Sprintf("delivered to %s as %s: said again until it acks", role, id)
	case id != "":
		said = fmt.Sprintf("queued for %s as %s: delivered once it is up and between turns; said again until it acks", role, id)
	case went:
		said = fmt.Sprintf("delivered to %s", role)
	default:
		said = fmt.Sprintf("queued for %s: typed the first time it is up and idle", role)
	}

	fmt.Fprintln(a.Out, said+a.startForLine(s, role, text, went))

	return nil
}

// startForLine starts the seat a line was just queued for when it is down and the crew file says reconcile: assign, and says what
// the reply adds: "" when nothing was tried. Only the owner's own line, the cockpit's and the dispatcher's start a seat (startsSeats): a line from one seat to
// another never does, which would let seats start one another in a chain. Nor does a slash command (a command to a session, not
// work), a line to the dispatcher (the ticker opens it), or one to a copy (zmina up --as starts one). A seat that was put down by
// hand, is asleep or broken, has its plan held, or is going down is not started (shift.StartBlock); the line waits as it always did.
func (a *app) startForLine(s *shift.Shift, role, text string, went bool) string {
	if !s.Crew.Reconcile.Assign || went || role == s.Crew.Dispatcher || strings.HasPrefix(strings.TrimSpace(text), "/") {
		return ""
	}

	if !startsSeats(s) {
		return ""
	}

	pane, err := s.Tmux.Probe(role)
	if err != nil || pane.State == tmux.Up {
		return ""
	}

	if base, num, isCopy := shift.SplitInstance(role); isCopy {
		return fmt.Sprintf("; %s is down: not started (a copy is started with zmina up %s --as %d)", role, base, num)
	}

	if why := s.StartForLine(role); why != "" {
		s.Log(role, "line-refused", "", "a line from "+s.By+" did not start it: "+why)

		return fmt.Sprintf("; %s is down: not started (%s)", role, why)
	}

	s.Log(role, "line-started", "", "up for a line from "+s.By+" (reconcile: assign)")

	return fmt.Sprintf("; %s is down: started it", role)
}

func (a *app) sendCommand() *cobra.Command {
	var (
		whenIdle, onPurpose bool
		taskID              string
		dialog, via         string
		ifUp, signal        bool
		from, key           string
	)

	c := &cobra.Command{
		Use:   "send <role> <text>",
		Short: "Type one line into a role's prompt and press Enter (dispatcher: this crew's dispatcher, --when-idle --signal a signal as note queued it, --key a report; <node>/<crew>, a node or another crew's name, when no role has it: that crew's dispatcher, as data with receipts, --queue for one not running; <crew>/<role> or <node>/<crew>/<role>: a role of another crew of this crew's organization, on this node or another, queued as data with an ack id; --when-idle: queued; it goes at once when the role can take it, else with the ticker; --task T-n, with --when-idle: the task it is about; --by <plugin> --dialog <id>: the owner's answer to the question a role's turn ended on, given through a plugin)",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			// This crew's dispatcher by the word: a signal as note queued it, a report as report recorded it, else a line to its key.
			if args[0] == dispatcherWord && via == "" {
				to, handled, err := a.sendDispatcher(args[1:], dispatcherLine{whenIdle: whenIdle, ifUp: ifUp, signal: signal, from: from, key: key, task: taskID})
				if handled || err != nil {
					return err
				}

				args[0] = to
			} else if signal || ifUp || from != "" || key != "" {
				return errors.New("--signal, --if-up, --from and --key are for zmina send dispatcher: a signal or a report for this crew's dispatcher")
			}

			// Another crew's dispatcher (<node>/<crew>, a node, a crew by name; never a role of this crew): one line as tell sent it.
			if via == "" {
				to, ok, err := a.sendCrew(args[0])
				switch {
				case err != nil:
					return err
				case ok && dialog != "":
					return errors.New("--dialog needs --by <plugin>: it names the question a plugin's answer is to")
				case ok && taskID != "":
					return fmt.Errorf("--task is for a line to a role; a line to %s's dispatcher carries no task card: name the task in its words", to)
				case ok:
					return a.tellLine(cmd, to, args[1:], onPurpose, "zmina send")
				}
			}

			if onPurpose {
				return fmt.Errorf("--queue is for a line to another crew's dispatcher (<node>/<crew>), and %s is none; a line for a role waits with --when-idle", args[0])
			}

			text := strings.Join(args[1:], " ")

			// The owner's words through a plugin are folded to one line whatever they hold; any other line is one.
			if via == "" && strings.ContainsAny(text, "\r\n") {
				return errors.New(`send takes one line: join the points with " · " (a long line is kept whole), or put a long text in a file and send its path`)
			}

			// A plugin's answer is the owner's own words to the question a role's turn ended on, and to that question only: both flags or none.
			switch {
			case via != "" && dialog == "":
				return errors.New("--by needs --dialog <id>: a plugin answers only the question it was told of")
			case dialog != "" && via == "":
				return errors.New("--dialog needs --by <plugin>: it names the question a plugin's answer is to")
			case via != "" && (taskID != "" || whenIdle):
				return errors.New("--by answers a question the role's turn ended on: it takes neither --when-idle nor --task")
			case via != "" && isOrgTarget(args[0]):
				return errors.New("--by answers a question a role of this crew ended its turn on, never another crew's role")
			}

			var across, inOrg *acrossLine

			err := a.WithState(func(s *shift.Shift) error {
				if via != "" {
					plug, err := a.pluginVoice(s, via)
					if err != nil {
						return err
					}

					return a.answerTurn(s, plug, dialog, args[0], text)
				}

				// A role of this crew named with its crew, or with its node and crew: the role, or its copy on that node, as below.
				if own, ok := a.ownRoleTarget(s, args[0]); ok {
					args[0] = own
				}

				// A role of another crew of this crew's organization (<crew>/<role>, or <node>/<crew>/<role>): a signed line
				// from the calling role, queued for it, with or without --when-idle.
				if isOrgTarget(args[0]) {
					x, err := a.lineOrg(s, args[0], text, taskID)
					if err != nil {
						return err
					}

					inOrg = x

					return nil
				}

				// role@node: one node's copy of a role. Another node's goes there as below; this node's is the bare name.
				role, at, aterr := s.CopyAt(args[0])
				if aterr != nil {
					return aterr
				}

				if at != "" {
					x, err := a.lineAcross(s, role, at, text, taskID)
					if err != nil {
						return err
					}

					if x == nil {
						return errors.New(s.AwayCopy(role, at))
					}

					across = x

					return nil
				}

				// A role's old name (was:) is the role.
				args[0] = s.Crew.Canonical(role)

				// A role the crew file places on another node of the crew: the line goes there, signed, from the calling
				// role, and waits for it as a queued line, with or without --when-idle (whether it is idle there is not
				// known here). Any other role placed away is not written to from here.
				if line := s.PlacedAway(args[0]); line != "" {
					x, err := a.lineAcross(s, args[0], "", text, taskID)
					if err != nil {
						return err
					}

					if x == nil {
						return errors.New(line)
					}

					across = x

					return nil
				}

				// A line sent now keeps no card when it has to be typed, so no task could be kept on it and no mark made: the
				// task goes with a queued line.
				if taskID != "" && !whenIdle {
					return errors.New("--task needs --when-idle: only a queued line keeps its task, and a line sent now has no card to keep it on")
				}

				// Nor to one whose move is open: it is going down, and a line queued for it would be left behind.
				if line := s.MovingLine(args[0]); line != "" {
					return errors.New(line)
				}

				// The task a line is about is what its sender says here, never read from its words: it is kept on the line's
				// card, and a line that crossed a newer line of its reader's on that task is delivered with a mark that says so.
				facts := shift.Facts{}

				if taskID != "" {
					t, err := s.Tasks.Get(taskID)
					if err != nil {
						return err
					}

					facts.Task = t.ID
				}

				if whenIdle {
					return a.queueSend(s, args[0], text, facts)
				}

				err := s.Send(args[0], text)

				// A line a held plan would not have: queued instead of typed, and said so.
				if queued := (*shift.SendQueued)(nil); errors.As(err, &queued) {
					fmt.Fprintln(a.Out, queued.Say(s.Crew.Location()))

					return nil
				}

				return err
			})

			// Handed over once the crew lock is let go: the same session may bring a line for this crew.
			if err == nil && across != nil {
				a.handAcross(cmd.Context(), across)
			}

			// On this node at once; to another node over the mesh, as a line to this crew's role there goes.
			if err == nil && inOrg != nil && inOrg.node == inOrg.me.Name {
				a.handOrg(inOrg)
			} else if err == nil && inOrg != nil {
				a.handAcross(cmd.Context(), inOrg)
			}

			return err
		},
	}

	c.Flags().BoolVar(&whenIdle, "when-idle", false, "queue the line: it goes at once when the role is up and can take it, else the ticker types it once the role is idle")
	c.Flags().StringVar(&taskID, "task", "", "the task the line is about (T-n, must exist; needs --when-idle): the line says so on its card, and when it was written before its reader's last line to you on that task, or before you were handed or had fetched it, it reaches the reader behind a [written …] mark")
	c.Flags().BoolVar(&onPurpose, "queue", false, "to another crew's dispatcher: queue the line even though that crew is not running")
	c.Flags().BoolVar(&signal, "signal", false, "to dispatcher with --when-idle: a signal (<source>: <text>, folded to one line, an identical one waiting is not queued twice, among the 20 signals); without it the line is one line with an S-id, said again until the dispatcher acks it")
	c.Flags().BoolVar(&ifUp, "if-up", false, "to dispatcher with --when-idle: a signal (as --signal) that queues nothing and exits 3 when the dispatcher is not up")
	c.Flags().StringVar(&from, "from", "", "to dispatcher with --when-idle: a signal (as --signal) from this source (default $ZMINA_ROLE, else hand)")
	c.Flags().StringVar(&key, "key", "", "to dispatcher: a report under this stable key from the calling role; an identical repeat counts instead of notifying again")
	c.Flags().StringVar(&via, "by", "", "a plugin giving the owner's answer to the question a role's turn ended on: its name, with ZMINA_PLUGIN=<name> set; needs --dialog")
	c.Flags().StringVar(&dialog, "dialog", "", "the id of the dialog event the plugin was told the question in (role:fingerprint:mark): refused unless the role is waiting on that very question; needs --by")

	return c
}

func (a *app) peekCommand() *cobra.Command {
	var (
		lines            int
		raw, why, asJSON bool
	)

	c := &cobra.Command{
		Use:   "peek [<node>/<crew>] <role>",
		Short: "A role's state, then the last lines of its screen without blank lines, rules and footer (--raw: as is; --why: why its status is what it is); <node>/<crew>: another crew's",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			done, args, err := a.remote(cmd, args, false)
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

				fmt.Fprintln(a.Out, screenReader{s.ScreenRules()}.compactScreen(text, lines))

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

// isRule is a line drawn rather than written: mostly box-drawing dashes, perhaps with a label in it (── name ──).
func isRule(l string) bool {
	box, other := 0, 0

	for _, r := range l {
		switch {
		case r == '─' || r == '━' || r == '═' || r == '╌' || r == '┄':
			box++
		case r != ' ':
			other++
		}
	}

	return box >= 3 && box >= 2*other
}

// compactScreen is a captured screen without what carries no words: trailing spaces, blank lines, rules, and the
// footer under the input line (path, model, mode). The input line itself stays, with a draft when there is one.
// The last n lines are kept. The footer is cut only when it is recognised as such (footerAt); anything else under
// the input box — a dialog, boxed or not, an option list, any text — keeps the whole screen: a few lines too many
// cost a few tokens, a lost dialog costs the reader the question it has to answer.
func (r screenReader) compactScreen(text string, n int) string {
	lines := strings.Split(text, "\n")
	if end := r.footerAt(lines); end >= 0 {
		lines = lines[:end]
	}

	var out []string

	for _, l := range lines {
		l = strings.TrimRight(l, " \t")
		if strings.TrimSpace(l) == "" || isRule(l) {
			continue
		}

		out = append(out, l)
	}

	if len(out) > n {
		out = out[len(out)-n:]
	}

	return strings.Join(out, "\n")
}

// footerAt is the index of the rule under Claude Code's input box when that box is the last block on the screen and
// only its own footer follows; -1 otherwise, and then nothing is cut. Read from the bottom up: blank lines, then
// footer lines (isFooterLine; the first under the rule may be the status line), then the closing rule, then the
// input line with its draft, then the opening rule. Any line that does not fit, or an input line that reads as a
// dialog's option, and it is not the input box.
func (r screenReader) footerAt(lines []string) int {
	i := len(lines) - 1
	for i >= 0 && strings.TrimSpace(lines[i]) == "" {
		i--
	}

	footer := i
	for i >= 0 && !isRule(lines[i]) {
		i--
	}

	if i < 0 {
		return -1
	}

	closing := i
	for k := closing + 1; k <= footer; k++ {
		if !r.isFooterLine(lines[k], k == closing+1) {
			return -1
		}
	}

	// The box: from the opening rule down to the closing one, the ❯ line first, then a draft's further lines.
	i = closing - 1
	for i >= 0 && !isRule(lines[i]) {
		i--
	}

	if i < 0 {
		return -1
	}

	body := lines[i+1 : closing]
	for len(body) > 0 && strings.TrimSpace(body[0]) == "" {
		body = body[1:]
	}

	if len(body) == 0 || !strings.HasPrefix(body[0], "❯") || r.isOptionLine(body[0]) {
		return -1
	}

	for _, l := range body[1:] {
		if r.isOptionLine(l) || strings.ContainsAny(l, "❯│┃") {
			return -1
		}
	}

	return closing
}

// isOptionLine is a line that reads as a dialog's option: a number and a dot or bracket, maybe behind a cursor or a box
// (claude.peek.option-line).
func (r screenReader) isOptionLine(l string) bool {
	_, ok := r.table().Test(screenrules.Claude, screenrules.FooterOption, l)

	return ok
}

// isFooterLine is a line Claude Code draws under its input box: indented, no box or cursor in it, and either one of
// its hint lines (claude.peek.hint-*) or — right under the rule — a status line (a path or a [model] in it).
func (r screenReader) isFooterLine(l string, first bool) bool {
	if strings.TrimSpace(l) == "" {
		return true
	}

	if !strings.HasPrefix(l, "  ") || strings.ContainsAny(l, "❯│┃╭╰") || r.isOptionLine(l) {
		return false
	}

	rules := r.table()

	if _, ok := rules.Test(screenrules.Claude, screenrules.FooterHint, l); ok {
		return true
	}

	if !first {
		return false
	}

	t := strings.TrimSpace(l)

	if _, ok := rules.Test(screenrules.Claude, screenrules.FooterPath, t); ok {
		return true
	}

	_, ok := rules.Test(screenrules.Claude, screenrules.FooterModel, t)

	return ok
}

func (a *app) keysCommand() *cobra.Command {
	var (
		choice        int
		dialog, voice string
	)

	c := &cobra.Command{
		Use:   "keys <role> <key...> | keys <role> --choice <n> [--dialog <id>]",
		Short: "Press named keys in a role: Enter, Escape, Up, Down, Tab, C-c, y, n, 1-9 ...; --choice n: answer the question on its screen with choice n",
		Args: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("choice") {
				if len(args) != 1 {
					return errors.New("keys <role> --choice <n>: the role and no keys")
				}

				return nil
			}

			if cmd.Flags().Changed("dialog") || cmd.Flags().Changed("by") {
				return errors.New("--dialog and --by go with --choice")
			}

			return cobra.MinimumNArgs(2)(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("choice") {
				if choice < 1 || choice > 9 {
					return errors.New("keys <role> --choice <n>: n is the number of a choice, 1 to 9")
				}

				return a.choose(args[0], choice, dialog, voice)
			}

			return a.WithState(func(s *shift.Shift) error { return s.PressKeys(args[0], args[1:]) })
		},
	}

	c.Flags().IntVar(&choice, "choice", 0, "answer the question on the role's screen with its numbered choice n, as the arrows and Enter would")
	c.Flags().StringVar(&dialog, "dialog", "", "with --choice: the question's id (role:fingerprint, as a plugin was told it): refused when the screen shows another")
	c.Flags().StringVar(&voice, "by", "", "with --choice: a plugin answering in the owner's voice: its name, with ZMINA_PLUGIN=<name> set; needs --dialog")

	return c
}

// lookTries is how many times a beat takes its look again outside the lock when the one it took went stale while the
// lock was waited for; the next time it takes one under the lock, one list-panes and the screens read side by side.
const lookTries = 3

// errLookStale is a beat that let the lock go again unused: its look was older than shift.LookFresh when it got the lock.
var errLookStale = errors.New("the tmux look went stale while the state lock was waited for")

// lookedLock gives the beat holding the lock its look: the one taken before the lock while it is fresh; errLookStale for
// another to be taken outside the lock, tries times; then one taken now, under the lock, as a last resort that is bounded
// and rare (the lock was waited for past LookFresh each time). What another command changed in between is told by the
// look's marks of the roles' state, whatever its age (shift.BeatLook.Roles).
func lookedLock(s *shift.Shift, lt *cli.LazyTmux, look *shift.BeatLook, tries int) error {
	if look != nil && look.Tmux != nil && time.Since(look.Tmux.At) <= shift.LookFresh {
		s.Looked = look

		return nil
	}

	if tries < lookTries {
		return errLookStale
	}

	if fresh, err := s.TakeLook(lt); err == nil {
		s.Looked = fresh
	}

	return nil
}

func (a *app) tickCommand() *cobra.Command {
	var deliver bool

	c := &cobra.Command{
		Use:   "tick",
		Short: "One beat of the ticker (zmina ticker runs it every minute)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) (err error) {
			// Cobra normally prints errors itself; the scheduled command folds those lines too, preserving its exit status.
			defer func() {
				if err != nil {
					cmd.SilenceErrors = true
					for _, line := range foldTickLines(filepath.Dir(a.CrewPath()), []string{"Error: " + err.Error()}) {
						fmt.Fprintln(a.Err, time.Now().Format(time.DateTime), line)
					}
				}
			}()
			if deliver {
				return a.deliverPass()
			}

			// How full the plans are, and whether the host is short of memory, read before the lock is taken: the beat judges
			// the crew's thresholds by the one and starts no role again during the other.
			snap, low, woke := a.LimitsSnapshot(time.Now()), host.MemoryLow(), host.Woke()

			// So are the crew's tmux server and the sessions it runs: the beat reads the roles' panes, screens and conversation
			// sizes from this look rather than ask under the lock (lookedLock). The lock taken again for what ran outside the
			// beat asks itself. The crew is kept for the looks taken again: the first shift built uses up a.crewOnce.
			lookCrew := a.CrewOnce
			look, tries := cli.TakeLook(lookCrew), 0
			locked := func(fn func(s *shift.Shift) error) error {
				return a.WithState(func(s *shift.Shift) error {
					if snap != nil {
						s.Limits = snap
					}

					if lt, ok := s.Tmux.(*cli.LazyTmux); ok && tries >= 0 {
						if err := lookedLock(s, lt, look, tries); err != nil {
							tries++

							return err
						}

						look, tries = nil, -1
					}

					s.MemoryLow, s.Woke = low, woke
					s.Priority = priorityFor(s.Crew)

					return fn(s)
				})
			}

			// A look that went stale while the lock was waited for is taken again outside it, and the lock taken again.
			lockedLooked := func(fn func(s *shift.Shift) error) error {
				for {
					err := locked(fn)
					if !errors.Is(err, errLookStale) {
						return err
					}

					look = cli.TakeLook(lookCrew)
				}
			}

			err = shift.RunTick(lockedLooked, runWatches, a.rang, a.printTick)
			if errors.Is(err, shift.ErrStateFuture) {
				// The state is a newer zmina's: the rest of the beat would run on an empty one.
				return err
			}

			a.meshTick()

			// A later holder record of a roaming role a peer told in the sync is taken before the beats that start roles.
			a.roamBeat()

			// The clone the crew file is in is fetched now and then, so that the next beat sees it behind its remote.
			a.sourceFetchBeat(time.Now())

			// The crew file goes on from here by itself: its commits pushed, a peer's other file fetched at once, a start the
			// commits taken ask of this node made.
			a.printTick(a.sourceShareBeat(time.Now()))

			// The shared space of the crew's organization: what waits goes to home, the copy comes from it.
			a.spaceTick()

			runs := a.crewRuns()

			// The tasks roles on other nodes asked of this node's roles are made from their records, and their ids go back.
			if runs {
				a.taskRequestBeat(time.Now())
			}

			// A move of a role to another node goes on: on the node the role leaves, and on the owner's node, which drives it.
			if runs {
				a.moveBeat()
				// A hop of a roaming role held here begins at its idle moment and goes on to its end.
				a.hopBeat()
				// What waits of a twin's stream goes to its other nodes; one that is away gets it at a later beat.
				a.twinBeat()
			}

			// The crew's own jobs run on a node that runs the crew: a crew over nodes does none on a machine whose node name cannot be
			// read, or that the file does not list. On a listed node each runs on that node's own ledger (Placement).
			if runs {
				a.budgetTick(time.Now())
				a.morningTick(time.Now())
				a.pushTick(time.Now())
				a.lessonsBeat(time.Now())
				a.pruneBeat(time.Now())
				a.learnBeat(time.Now())
				a.memoryBeat(time.Now())
				a.plainBeat(time.Now())
				a.worktreeBeat(time.Now())
				a.laterSweepBeat(time.Now())
				a.afterMergeBeat(time.Now())
				a.farCloseBeat()
				a.loopBeat(time.Now())
				a.paceBeat()
				a.ruleBeat()
				a.seatBackBeat()
				a.todoBeat(time.Now())
				a.reviewBeat()
				a.workBeat(time.Now())
				a.loginBeat(time.Now())
				a.dispatchBeat(time.Now())
			}

			a.retentionBeat(time.Now())
			a.versionBeat(time.Now())
			a.diskBeat(time.Now())
			a.goCacheBeat(time.Now())

			if runs {
				a.pluginsBeat(time.Now())
			}

			return err
		},
	}

	c.Flags().BoolVar(&deliver, "deliver", false, "only the delivery step, for the lines that wait, without waiting for the lock")
	_ = c.Flags().MarkHidden("deliver")

	return c
}

// crewRuns says whether this machine runs the crew the command is for (crew.Runs): always for a crew that declares no nodes, and a
// crew that does not read is not told off here, its beat fails as it did.
func (a *app) crewRuns() bool {
	c, err := crew.Load(a.CrewPath())

	return err != nil || c.Runs()
}

func (a *app) printTick(lines []string) {
	for _, line := range foldTickLines(filepath.Dir(a.CrewPath()), lines) {
		fmt.Fprintln(a.Out, time.Now().Format(time.DateTime), line)
	}
}

// pickRoles resolves the roles a command acts on: the named ones, or with all those matching filter.
func pickRoles(s *shift.Shift, args []string, all bool, filter func(shift.View) bool) ([]string, error) {
	if all {
		var names []string

		for _, v := range s.Views() {
			if filter(v) {
				names = append(names, v.Role)
			}
		}

		return names, nil
	}

	if len(args) == 0 {
		return nil, fmt.Errorf("name roles or pass --all (roles: %s)", strings.Join(s.Crew.Names(), ", "))
	}

	names := make([]string, 0, len(args))

	for _, n := range args {
		if _, err := s.Role(n); err != nil {
			return nil, err
		}

		// A role's old name (was:) is the role.
		names = append(names, s.Crew.Canonical(n))
	}

	return names, nil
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

func viewSince(v shift.View) string {
	if v.Since.IsZero() {
		return "-"
	}

	return time.Since(v.Since).Round(time.Minute).String()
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

// keepColumn is the KEEP column: keepColumn, and the next scheduled run or the expiry when there is one.
func keepColumn(v shift.View) string {
	out := string(v.Keep)
	if !v.NextRun.IsZero() {
		out += " · next " + v.NextRun.Format("01-02 15:04")
	}

	if v.Temp {
		out += " · " + tempMark(v)
	} else if !v.Expires.IsZero() {
		out += " · expires " + v.Expires.Format("01-02")
	}

	return out
}

// tempMark is how a temporary role is marked: temp, and until when.
func tempMark(v shift.View) string {
	return "temp, until " + v.Expires.Local().Format("01-02 15:04")
}

// tildeHome writes a path under the home directory with ~.
func tildeHome(p string) string {
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(p, home+"/") {
		return "~" + strings.TrimPrefix(p, home)
	}

	return p
}

// upSettle is how long up waits before it says a resumed role is up: long enough for claude to refuse a conversation.
var upSettle = 1500 * time.Millisecond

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

// deadWhy is the last screen line of a role whose process has ended, empty while it runs.
func deadWhy(s *shift.Shift, name string) string {
	for _, v := range s.Views() {
		if v.Role != name || v.State != shift.PresenceDead {
			continue
		}

		screen, _ := s.Tmux.Capture(name, 20)
		if l := shift.LastLine(screen); l != "" {
			return l
		}

		return "its process exited"
	}

	return ""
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
