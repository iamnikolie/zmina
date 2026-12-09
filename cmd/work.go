package cmd

import (
	"errors"
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
)

// A work is an outcome the owner receives; its steps are tasks that name it, its parts works that name it as their
// parent. The commands here keep what was said of a work; what it is now is worked out from its steps (work.Derive).

func workStore(c *crew.Crew) *work.Store { return &work.Store{Dir: c.Layout().Works()} }

// nodeHere is this machine's node name, "" when it has none.
func nodeHere() string {
	n, err := mesh.Open(meshDir())
	if err != nil || n == nil {
		return ""
	}

	return n.Name
}

// workBook is the crew's works with its tasks, ready to say what each work is.
func (a *app) workBook(s *shift.Shift) (*work.Book, error) {
	works, problems, err := workStore(s.Crew).Scan()
	if err != nil {
		return nil, err
	}

	for _, p := range problems {
		fmt.Fprintln(a.err, "zmina: warning:", p)
	}

	tasks, _, err := taskStore(s.Crew).Scan()
	if err != nil {
		return nil, err
	}

	return &work.Book{Node: nodeHere(), Crew: a.crewKey(), Works: works, Tasks: tasks, Owner: ownerQuestions(s.Crew)}, nil
}

func (a *app) workCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "work",
		Short: "Works: outcomes the owner receives, each holding its steps (tasks) and its parts (other works)",
	}

	c.AddCommand(a.workNewCommand(), a.workLsCommand(), a.workShowCommand(), a.workAddCommand(), a.workPartCommand(),
		a.workSetCommand(), a.workWaitCommand(), a.workCloseCommand("done", work.Done), a.workCloseCommand("drop", work.Dropped),
		a.workReopenCommand(), a.workBackfillCommand(), a.workOutCommand(), a.workAdoptCommand(), a.workOwnerlessCommand())

	return c
}

func (a *app) workNewCommand() *cobra.Command {
	var (
		w                 work.Work
		asIs              bool
		asJSON            bool
		step, asked, plan string
	)

	c := &cobra.Command{
		Use:   "new --title <what changes> --why <why> --done-when <check>",
		Short: "File a work: what changes for the owner (--title), why (--why), and a check that says it is done (--done-when)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			w.Title, w.Why, w.DoneWhen = strings.TrimSpace(w.Title), strings.TrimSpace(w.Why), strings.TrimSpace(w.DoneWhen)
			if w.Budget < 0 {
				return errors.New("--budget: a positive number of dollars")
			}

			if !work.ValidReview(w.Review) {
				return errors.New("--review: off, or 1 to 5 rounds")
			}

			if err := work.Check(w, asIs); err != nil {
				cmd.SilenceUsage = true

				return err
			}

			switch {
			case step != "" && plan != "":
				return errors.New("--step or --plan, not both")
			case step != "" && strings.TrimSpace(asked) == "":
				return errors.New("--step needs --asked: what the role is asked to do")
			case step == "" && plan == "" && asked != "":
				return errors.New("--asked goes with --step")
			}

			return a.withState(func(s *shift.Shift) error {
				if err := a.checkParents(s, "", w.Parents); err != nil {
					return err
				}

				w.By = s.By
				if w.Lang == "" {
					w.Lang = s.Crew.OwnerLang
				}

				made, err := workStore(s.Crew).Add(w, s.Now())
				if err != nil {
					return err
				}

				s.Log("", "work", made.ID, "new: "+made.Title)

				first := ""

				if role, text := firstStep(made, step, asked, plan); role != "" {
					t, err := a.workStep(s, made, role, text)
					if err != nil {
						return fmt.Errorf("%s is filed, its first step is not: %w", made.ID, err)
					}

					first = t.ID + " · " + t.Role
				}

				if asJSON {
					return a.printJSON(made)
				}

				fmt.Fprintf(a.out, "%s · %s\n", made.ID, made.Title)

				if first != "" {
					fmt.Fprintln(a.out, first)
				}

				return nil
			})
		},
	}

	c.Flags().StringVar(&w.Title, "title", "", "what changes for the owner, in a short plain sentence in his language")
	c.Flags().StringVar(&w.Why, "why", "", "why it is wanted, and who asked")
	c.Flags().StringVar(&w.DoneWhen, "done-when", "", "a check anyone can run that says it is done")
	c.Flags().StringArrayVar(&w.Parents, "parent", nil, "a work this one is a part of: W-<n>, <crew>/W-<n> or <node>/<crew>/W-<n> (repeatable)")
	c.Flags().StringVar(&w.Project, "project", "", "the product or project it is for")
	c.Flags().Float64Var(&w.Budget, "budget", 0, "what it may cost, API-equivalent dollars, before it goes to the owner")
	c.Flags().StringVar(&w.Review, "review", "", "how its steps are reviewed: off, or at most 1-5 rounds (default: the crew file's auto_review)")
	c.Flags().StringVar(&w.Lang, "lang", "", "the language the owner reads it in (default: the crew file's owner_lang)")
	c.Flags().BoolVar(&asIs, "as-is", false, "keep a title that names the doing or an id (the owner's own words)")
	c.Flags().StringVar(&step, "step", "", "the role of its first step, asked with --asked")
	c.Flags().StringVar(&asked, "asked", "", "what the first step's role is asked to do")
	c.Flags().StringVar(&plan, "plan", "", "a broad work: its first step is this role's plan, the outcomes it needs filed as its parts for the owner to trim")
	c.Flags().BoolVar(&asJSON, "json", false, "JSON output")

	return c
}

// checkParents checks the parents a work names: each reads, a local one exists and is not the work itself, and none
// makes the work a part of itself.
func (a *app) checkParents(s *shift.Shift, self string, parents []string) error {
	node, key := nodeHere(), a.crewKey()

	for _, p := range parents {
		r, err := work.ParseRef(p)
		if err != nil {
			return err
		}

		if !r.Local(node, key) {
			continue
		}

		if r.ID == self {
			return fmt.Errorf("%s cannot be a part of itself", self)
		}

		if _, err := workStore(s.Crew).Get(r.ID); err != nil {
			return err
		}

		if self != "" && a.isPartOf(s, r.ID, self, map[string]bool{}) {
			return fmt.Errorf("%s is already a part of %s: it cannot be its parent too", r.ID, self)
		}
	}

	return nil
}

// isPartOf reports whether work id is a part of root, at any depth, among this crew's works.
func (a *app) isPartOf(s *shift.Shift, id, root string, seen map[string]bool) bool {
	if seen[id] {
		return false
	}

	seen[id] = true

	w, err := workStore(s.Crew).Get(id)
	if err != nil {
		return false
	}

	node, key := nodeHere(), a.crewKey()

	for _, p := range w.Parents {
		r, err := work.ParseRef(p)
		if err != nil || !r.Local(node, key) {
			continue
		}

		if r.ID == root || a.isPartOf(s, r.ID, root, seen) {
			return true
		}
	}

	return false
}

// workRow is one line of work ls --json: the work with what it is now.
type workRow struct {
	work.Work

	Status work.Status `json:"status"`
	Top    bool        `json:"top"`
}

func (a *app) workLsCommand() *cobra.Command {
	var all, top, asJSON bool

	c := &cobra.Command{
		Use:   "ls [<node>/<crew>]",
		Short: "Open works and what each is now (--all: closed too; --top: only works that are no part of another here)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			done, args, err := a.remote(cmd, args, false)
			if done || err != nil {
				return err
			}

			if len(args) != 0 {
				return fmt.Errorf("unknown argument %q: work ls takes only a <node>/<crew> address", args[0])
			}

			return a.readState(func(s *shift.Shift) error {
				b, err := a.workBook(s)
				if err != nil {
					return err
				}

				rows := []workRow{}

				for _, w := range b.Works {
					st := b.Status(w.ID, s.Now())
					if !all && !st.State.Open() || top && !b.Top(w) {
						continue
					}

					rows = append(rows, workRow{Work: w, Status: st, Top: b.Top(w)})
				}

				if asJSON {
					return a.printJSON(rows)
				}

				if len(rows) == 0 {
					fmt.Fprintln(a.out, "no works")

					return nil
				}

				tw := tabwriter.NewWriter(a.out, 0, 0, 2, ' ', 0)
				fmt.Fprintln(tw, "ID\tSTATE\tSTEPS\tPARTS\tAGE\tWORK\tNOW")

				for _, r := range rows {
					fmt.Fprintf(tw, "%s\t%s\t%d/%d\t%d/%d\t%s\t%s\t%s\n", r.ID, r.Status.State, r.Status.StepsDone, r.Status.Steps,
						r.Status.PartsDone, r.Status.Parts, age(s.Now().Sub(r.Created)), clip(r.Title, 60), clip(r.Status.Now, 70))
				}

				return tw.Flush()
			})
		},
	}

	c.Flags().BoolVar(&all, "all", false, "also done and dropped works")
	c.Flags().BoolVar(&top, "top", false, "only works that are no part of another work of this crew")
	c.Flags().BoolVar(&asJSON, "json", false, "JSON output")

	return c
}

// workView is work show --json: the work, what it is now, its steps, its parts, and the branches and worktrees its steps made.
type workView struct {
	Work     work.Work    `json:"work"`
	Status   work.Status  `json:"status"`
	Steps    []task.Task  `json:"steps"`
	Parts    []workRow    `json:"parts"`
	Branches []workBranch `json:"branches"`
}

func (a *app) workShowCommand() *cobra.Command {
	var asJSON bool

	c := &cobra.Command{
		Use:   "show [<node>/<crew>] <id>",
		Short: "One work: what changes, why, the done check, what it is now, its steps and its parts",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			done, args, err := a.remote(cmd, args, false)
			if done || err != nil {
				return err
			}

			if len(args) != 1 {
				return errors.New("work show takes one id")
			}

			return a.readState(func(s *shift.Shift) error {
				b, err := a.workBook(s)
				if err != nil {
					return err
				}

				w, ok := b.Get(args[0])
				if !ok {
					return fmt.Errorf("no work %s", work.Normalize(args[0]))
				}

				v := workView{Work: w, Status: b.Status(w.ID, s.Now()), Steps: b.Steps(w.ID), Parts: []workRow{}}
				for _, p := range b.Parts(w.ID) {
					v.Parts = append(v.Parts, workRow{Work: p, Status: b.Status(p.ID, s.Now())})
				}

				if v.Steps == nil {
					v.Steps = []task.Task{}
				}

				v.Branches = workBranches(v.Steps, b.Tasks)

				if asJSON {
					return a.printJSON(v)
				}

				a.printWork(s, v)

				return nil
			})
		},
	}

	c.Flags().BoolVar(&asJSON, "json", false, "JSON output")

	return c
}

func (a *app) printWork(s *shift.Shift, v workView) {
	w, st := v.Work, v.Status

	fmt.Fprintf(a.out, "%s · %s · %s\n", w.ID, st.State, w.Title)
	fmt.Fprintf(a.out, "why:       %s\n", w.Why)
	fmt.Fprintf(a.out, "done when: %s\n", w.DoneWhen)
	fmt.Fprintf(a.out, "now:       %s\n", st.Now)

	if st.State == work.Waiting {
		fmt.Fprintf(a.out, "waits on:  %s %s\n", st.WaitsOn, st.WaitsWhat)
	}

	if len(w.Parents) > 0 {
		fmt.Fprintf(a.out, "part of:   %s\n", strings.Join(w.Parents, ", "))
	}

	if w.Budget > 0 {
		fmt.Fprintf(a.out, "budget:    $%.2f\n", w.Budget)
	}

	fmt.Fprintf(a.out, "since:     %s (%s)\n", at(s, st.Started), age(s.Now().Sub(st.Started)))

	if w.Closed != nil {
		fmt.Fprintf(a.out, "closed:    %s by %s at %s\n", w.Closed.State, w.Closed.By, at(s, w.Closed.At))
	}

	if len(w.Out) > 0 {
		fmt.Fprintln(a.out, "\nwent out")

		for _, o := range w.Out {
			fmt.Fprintf(a.out, "  %s  %s to %s (yes: %s)\n", at(s, o.At), o.What, o.To, o.Yes)
		}
	}

	if len(w.Trees) > 0 {
		fmt.Fprintln(a.out, "\nbranches (on its close)")

		for _, t := range w.Trees {
			why := ""
			if t.Why != "" {
				why = ": " + t.Why
			}

			fmt.Fprintf(a.out, "  %s  %s %s%s\n", t.Task, t.Branch, t.State, why)
		}
	}

	if len(w.Adopted) > 0 {
		fmt.Fprintln(a.out, "\nowns")

		for _, o := range w.Adopted {
			what := looseItem{Branch: o.Branch, Worktree: o.Worktree}.name()
			from := o.How
			if o.From != "" {
				from += ": " + o.From
			}

			fmt.Fprintf(a.out, "  %s in %s (%s)\n", what, o.Repo, from)
		}
	}

	if len(v.Parts) > 0 {
		fmt.Fprintf(a.out, "\nparts (%d/%d done)\n", st.PartsDone, st.Parts)

		for _, p := range v.Parts {
			fmt.Fprintf(a.out, "  %s  %-8s %s — %s\n", p.ID, p.Status.State, clip(p.Title, 60), clip(p.Status.Now, 60))
		}
	}

	fmt.Fprintf(a.out, "\nsteps (%d/%d done)\n", st.StepsDone, st.Steps)

	if len(v.Steps) == 0 {
		fmt.Fprintln(a.out, "  none yet: zmina task new <role> --work "+w.ID+" <asked>")
	}

	for _, t := range v.Steps {
		fmt.Fprintf(a.out, "  %s  %-10s %-8s %s\n", t.ID, t.Role, t.Status(), clip(t.Headline(), 70))
	}

	if len(v.Branches) > 0 {
		fmt.Fprintln(a.out, "\nbranches")

		for _, b := range v.Branches {
			fmt.Fprintf(a.out, "  %s  %-8s %s\n", b.Task, b.State, branchLine(b))
		}
	}
}

func (a *app) workAddCommand() *cobra.Command {
	var remove bool

	c := &cobra.Command{
		Use:   "add <work> <task>...",
		Short: "Make tasks steps of a work (--remove: no longer)",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref, err := work.ParseRef(args[0])
			if err != nil {
				return err
			}

			return a.withState(func(s *shift.Shift) error {
				if ref.Local(nodeHere(), a.crewKey()) {
					if _, err := workStore(s.Crew).Get(ref.ID); err != nil {
						return err
					}
				}

				name := ref.String()
				store := taskStore(s.Crew)

				for _, id := range args[1:] {
					t, err := store.Get(id)
					if err != nil {
						return err
					}

					has := false

					var keep []string

					for _, r := range t.Works {
						if work.SameRef(r, name) {
							has = true

							continue
						}

						keep = append(keep, r)
					}

					switch {
					case remove && !has, !remove && has:
						continue
					case remove:
						t.Works = keep
					default:
						t.Works = append(t.Works, name)
					}

					t.Updated = s.Now()
					if err := store.Put(t); err != nil {
						return err
					}

					verb := "step of "
					if remove {
						verb = "no step of "
					}

					s.Log(t.Role, "work", t.ID, verb+name)
					fmt.Fprintf(a.out, "%s · %s%s\n", t.ID, verb, name)
				}

				return nil
			})
		},
	}

	c.Flags().BoolVar(&remove, "remove", false, "take the tasks out of the work")

	return c
}

func (a *app) workPartCommand() *cobra.Command {
	var remove bool

	c := &cobra.Command{
		Use:   "part <work> <parent>",
		Short: "Make a work a part of another (W-<n>, <crew>/W-<n> or <node>/<crew>/W-<n>); --remove: no longer",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if _, err := work.ParseRef(args[1]); err != nil {
				return err
			}

			return a.withState(func(s *shift.Shift) error {
				store := workStore(s.Crew)

				w, err := store.Get(args[0])
				if err != nil {
					return err
				}

				parent := args[1]

				if remove {
					var keep []string

					for _, p := range w.Parents {
						if !work.SameRef(p, parent) {
							keep = append(keep, p)
						}
					}

					w.Parents = keep
				} else {
					if w.Has(parent) {
						fmt.Fprintf(a.out, "%s is a part of %s already\n", w.ID, parent)

						return nil
					}

					if err := a.checkParents(s, w.ID, []string{parent}); err != nil {
						return err
					}

					w.Parents = append(w.Parents, parent)
				}

				w.Updated = s.Now()
				if err := store.Put(w); err != nil {
					return err
				}

				verb := "part of "
				if remove {
					verb = "no part of "
				}

				s.Log("", "work", w.ID, verb+parent)
				fmt.Fprintf(a.out, "%s · %s%s\n", w.ID, verb, parent)

				return nil
			})
		},
	}

	c.Flags().BoolVar(&remove, "remove", false, "take the work out of that parent")

	return c
}

func (a *app) workSetCommand() *cobra.Command {
	var (
		title, why, doneWhen, now, project, review string
		budget                                     float64
		asIs                                       bool
	)

	c := &cobra.Command{
		Use:   "set <id>",
		Short: "Change what a work says: --title, --why, --done-when, --project, --budget, and the now line (--now)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.withState(func(s *shift.Shift) error {
				store := workStore(s.Crew)

				w, err := store.Get(args[0])
				if err != nil {
					return err
				}

				f := cmd.Flags()
				var changed []string

				if f.Changed("title") {
					w.Title, changed = strings.TrimSpace(title), append(changed, "title")
				}

				if f.Changed("why") {
					w.Why, changed = strings.TrimSpace(why), append(changed, "why")
				}

				if f.Changed("done-when") {
					w.DoneWhen, changed = strings.TrimSpace(doneWhen), append(changed, "done-when")
				}

				if f.Changed("project") {
					w.Project, changed = strings.TrimSpace(project), append(changed, "project")
				}

				if f.Changed("budget") {
					if budget < 0 {
						return errors.New("--budget: a positive number of dollars, 0 for none")
					}

					w.Budget, changed = budget, append(changed, "budget")
				}

				if f.Changed("now") {
					w.Now, w.NowAt, changed = strings.TrimSpace(now), s.Now(), append(changed, "now")
				}

				if f.Changed("review") {
					if review == "crew" {
						review = ""
					}

					if !work.ValidReview(review) {
						return errors.New("--review: off, 1 to 5 rounds, or crew (the crew file's)")
					}

					w.Review, changed = review, append(changed, "review")
				}

				if len(changed) == 0 {
					return errors.New("nothing to change: --title, --why, --done-when, --project, --budget, --review or --now")
				}

				if err := work.Check(w, asIs || !f.Changed("title")); err != nil {
					return err
				}

				w.Updated = s.Now()
				if err := store.Put(w); err != nil {
					return err
				}

				detail := "set " + strings.Join(changed, ", ")
				if f.Changed("now") {
					detail += ": " + w.Now
				}

				s.Log("", "work", w.ID, detail)
				fmt.Fprintf(a.out, "%s · %s\n", w.ID, detail)

				return nil
			})
		},
	}

	c.Flags().StringVar(&title, "title", "", "what changes for the owner")
	c.Flags().StringVar(&why, "why", "", "why it is wanted, and who asked")
	c.Flags().StringVar(&doneWhen, "done-when", "", "a check that says it is done")
	c.Flags().StringVar(&project, "project", "", "the product or project it is for")
	c.Flags().Float64Var(&budget, "budget", 0, "what it may cost before it goes to the owner; 0: none")
	c.Flags().StringVar(&now, "now", "", "what is happening and what comes next, one line")
	c.Flags().StringVar(&review, "review", "", "how its steps are reviewed: off, 1-5 rounds at most, or crew (the crew file's auto_review)")
	c.Flags().BoolVar(&asIs, "as-is", false, "keep a title that names the doing or an id")

	return c
}

// parseWhen reads a date (2026-12-11, 2026-12-11 15:00) or a time from now (3d, 36h).
func parseWhen(v string, now time.Time) (time.Time, error) {
	v = strings.TrimSpace(v)

	if d, ok := strings.CutSuffix(v, "d"); ok {
		var n int
		if _, err := fmt.Sscanf(d, "%d", &n); err == nil && n > 0 {
			return now.Add(time.Duration(n) * 24 * time.Hour), nil
		}
	}

	if d, err := time.ParseDuration(v); err == nil && d > 0 {
		return now.Add(d), nil
	}

	for _, layout := range []string{"2006-01-02 15:04", "2006-01-02T15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, v, now.Location()); err == nil {
			return t, nil
		}
	}

	return time.Time{}, fmt.Errorf("%q: a date (2026-12-11, 2026-12-11 15:00) or a time from now (3d, 36h)", v)
}

func (a *app) workWaitCommand() *cobra.Command {
	var what, until string

	c := &cobra.Command{
		Use:   "wait <id> owner|outside|work|date|-",
		Short: "Say what a work waits on: the owner, an answer from outside (--until: when to follow up), another work, a date; - clears it",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			on := args[1]
			if on != "-" && !contains(work.WaitOns, on) {
				return fmt.Errorf("%q: one of owner, outside, work, date, or - to clear", on)
			}

			return a.withState(func(s *shift.Shift) error {
				store := workStore(s.Crew)

				w, err := store.Get(args[0])
				if err != nil {
					return err
				}

				if !w.State.Open() {
					return fmt.Errorf("%s is %s: reopen it first", w.ID, w.State)
				}

				if on == "-" {
					w.Wait = nil
					if w.State == work.Waiting {
						w.State = work.Going
					}

					w.Updated = s.Now()
					s.Log("", "work", w.ID, "waits on nothing")
					fmt.Fprintf(a.out, "%s · waits on nothing\n", w.ID)

					return store.Put(w)
				}

				wt := &work.Wait{On: on, What: strings.TrimSpace(what), Since: s.Now()}

				switch on {
				case work.OnOutside, work.OnDate:
					if until == "" {
						return fmt.Errorf("--until: when to follow up (outside) or the date waited on (date)")
					}

					if wt.Until, err = parseWhen(until, s.Now()); err != nil {
						return err
					}

					wt.Every = wt.Until.Sub(s.Now())
				case work.OnWork:
					if _, err := work.ParseRef(wt.What); err != nil {
						return fmt.Errorf("--what: the work it waits on: %w", err)
					}
				}

				w.Wait, w.State, w.Updated = wt, work.Waiting, s.Now()
				if err := store.Put(w); err != nil {
					return err
				}

				detail := "waits on " + on
				if wt.What != "" {
					detail += ": " + wt.What
				}

				if !wt.Until.IsZero() {
					detail += ", until " + at(s, wt.Until)
				}

				s.Log("", "work", w.ID, detail)
				fmt.Fprintf(a.out, "%s · %s\n", w.ID, detail)

				return nil
			})
		},
	}

	c.Flags().StringVar(&what, "what", "", "who or what, in plain words (for work: its W-<n>)")
	c.Flags().StringVar(&until, "until", "", "a date or a time from now: when to follow up an answer from outside, or the date waited on")

	return c
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}

	return false
}

func (a *app) workCloseCommand(use string, st work.State) *cobra.Command {
	var note, yes string

	c := &cobra.Command{
		Use:   use + " <id> | <node>/<crew>/<id> | <node>/<crew> <id>",
		Short: map[work.State]string{work.Done: "Close a work as done: the owner has the result", work.Dropped: "Drop a work: it is not wanted any more"}[st],
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref, far, err := a.workTarget(args)
			if err != nil {
				return err
			}

			if far {
				return a.farWorkWrite(ref, use, note, yes)
			}

			closed := ""

			err = a.withState(func(s *shift.Shift) error {
				w, err := workStore(s.Crew).Get(ref.ID)
				if err != nil {
					return err
				}

				if w.State == st {
					fmt.Fprintf(a.out, "%s %s already\n", w.ID, st)

					return nil
				}

				if !w.State.Open() {
					return fmt.Errorf("%s is %s: reopen it first", w.ID, w.State)
				}

				w, err = workStore(s.Crew).Close(w.ID, st, s.By, strings.TrimSpace(note), s.Now())
				if err != nil {
					return err
				}

				s.Log("", "work", w.ID, string(st)+noteSuffix(note))
				fmt.Fprintf(a.out, "%s · %s · %s\n", w.ID, st, w.Title)

				if st == work.Done {
					closed = w.ID
				}

				return nil
			})
			if err != nil || closed == "" {
				return err
			}

			// Its branches go now, outside the lock; a pass already running, or what this one could not judge, is the beat's.
			for _, l := range a.workTrees(time.Now(), closed) {
				fmt.Fprintln(a.out, l)
			}

			return nil
		},
	}

	c.Flags().StringVar(&note, "note", "", "why, in a line")
	c.Flags().StringVar(&yes, "yes", "", "a work of another node: the ask (A-n) about it the owner said yes to, when a role runs it")

	return c
}

func noteSuffix(note string) string {
	if note = strings.TrimSpace(note); note != "" {
		return ", note: " + note
	}

	return ""
}

func (a *app) workReopenCommand() *cobra.Command {
	var yes string

	c := &cobra.Command{
		Use:   "reopen <id> | <node>/<crew>/<id> | <node>/<crew> <id>",
		Short: "Open a done or dropped work again",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref, far, err := a.workTarget(args)
			if err != nil {
				return err
			}

			if far {
				return a.farWorkWrite(ref, mesh.WorkReopen, "", yes)
			}

			return a.withState(func(s *shift.Shift) error {
				store := workStore(s.Crew)

				w, err := store.Get(ref.ID)
				if err != nil {
					return err
				}

				if w.State.Open() {
					fmt.Fprintf(a.out, "%s is %s already\n", w.ID, w.State)

					return nil
				}

				w.Reopen(s.Now())
				if err := store.Put(w); err != nil {
					return err
				}

				s.Log("", "work", w.ID, "reopened")
				fmt.Fprintf(a.out, "%s · going · %s\n", w.ID, w.Title)

				return nil
			})
		},
	}

	c.Flags().StringVar(&yes, "yes", "", "a work of another node: the ask (A-n) about it the owner said yes to, when a role runs it")

	return c
}

// taskWorks is the works a new task is a step of: those given with --work (checked; - for none), else those of the task
// its filer holds, so a step a role files while it works on a work's step is a step of that work too. It says where
// they came from when they were taken from the filer's task.
func (a *app) taskWorks(s *shift.Shift, given []string) ([]string, string, error) {
	if len(given) == 1 && given[0] == "-" {
		return nil, "", nil
	}

	node, key := nodeHere(), a.crewKey()

	if len(given) > 0 {
		var out []string

		for _, g := range given {
			r, err := work.ParseRef(g)
			if err != nil {
				return nil, "", err
			}

			if r.Local(node, key) {
				w, err := workStore(s.Crew).Get(r.ID)
				if err != nil {
					return nil, "", err
				}

				if !w.State.Open() {
					return nil, "", fmt.Errorf("%s is %s: reopen it (zmina work reopen %s) before it takes a step", w.ID, w.State, w.ID)
				}

				g = r.ID
			}

			out = append(out, g)
		}

		return out, "", nil
	}

	if s.By == "" || s.By == crew.ByHand || s.By == s.Crew.Dispatcher {
		return nil, "", nil
	}

	var held []task.Task

	for _, t := range taskStore(s.Crew).Active() {
		if t.Role == s.By && len(t.Works) > 0 {
			held = append(held, t)
		}
	}

	if len(held) != 1 {
		return nil, "", nil
	}

	return append([]string(nil), held[0].Works...), held[0].ID, nil
}

// askWork checks the work an ask is about (todo add --work), or takes it from the ask's task when that is a step of one work
// of this crew.
func (a *app) askWork(s *shift.Shift, ask *asks.Ask) error {
	if ask.Work != "" {
		// A work of another crew is taken as written: this crew cannot look it up, and its write (work done <node>/<crew>/W-n
		// --yes) names it so.
		r, err := work.ParseRef(ask.Work)
		if err != nil {
			return err
		}

		if !r.Local(nodeHere(), a.crewKey()) {
			ask.Work = r.String()

			return nil
		}

		w, err := workStore(s.Crew).Get(r.ID)
		if err != nil {
			return err
		}

		ask.Work = w.ID

		return nil
	}

	if ask.Task == "" {
		return nil
	}

	t, err := taskStore(s.Crew).Get(ask.Task)
	if err != nil || len(t.Works) != 1 {
		return nil
	}

	if r, err := work.ParseRef(t.Works[0]); err == nil && r.Local(nodeHere(), a.crewKey()) {
		ask.Work = r.ID
	}

	return nil
}

// wrapWork files the work of its own a task of no work is: its title is the task's (as the filer wrote it), why who asked
// and what, done when its criteria hold or it is done and handed over.
func (a *app) wrapWork(s *shift.Shift, n task.Task) (*work.Work, error) {
	title := strings.TrimSpace(n.Headline())
	if title == "" {
		title = n.ID
	}

	by := s.By
	if by == "" || by == crew.ByHand {
		by = "the owner"
	}

	w := work.Work{Title: clipRunes(title, work.TitleMax), Why: clipRunes("asked by "+by+": "+firstLineOf(n.Asked), 300),
		DoneWhen: "the task is done and handed over", Project: n.Project, By: s.By, Lang: s.Crew.OwnerLang}
	if len(n.Criteria) > 0 {
		w.DoneWhen = clipRunes(strings.Join(n.Criteria, "; "), 300)
	}

	if err := work.Check(w, true); err != nil {
		return nil, fmt.Errorf("the task's own work: %w", err)
	}

	made, err := workStore(s.Crew).Add(w, s.Now())
	if err != nil {
		return nil, err
	}

	s.Log("", "work", made.ID, "new, of its own task: "+made.Title)

	return &made, nil
}

// firstLineOf is the first line of text with words, trimmed.
func firstLineOf(text string) string {
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}

	return ""
}

// clipRunes cuts s to at most n runes, an ellipsis marking the cut.
func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}

	return strings.TrimSpace(string(r[:n-1])) + "…"
}

// firstStep is the role and the asked text of a new work's first step: --step with --asked, or --plan's plan step.
func firstStep(w work.Work, step, asked, plan string) (string, string) {
	if step != "" {
		return step, strings.TrimSpace(asked)
	}

	if plan == "" {
		return "", ""
	}

	return plan, fmt.Sprintf("The work %s %q is broad: first find what is wrong, or make the plan.\n\nWhy: %s\nDone when: %s\n\n"+
		"File each outcome it needs as a part of it, what changes for the owner and not the doing: zmina work new --parent %s "+
		"--title \"<what changes>\" --why \"<why>\" --done-when \"<check>\". Then put the list to the owner to trim: zmina todo add "+
		"--decide --work %s --rec \"go with the list\" \"<the parts, one a line, the first to do first>\". Close this step with your "+
		"handoff; the parts get their steps once he says.", w.ID, w.Title, w.Why, w.DoneWhen, w.ID, w.ID)
}

// workStep makes a step of work w for role, asked text, and hands it out as task new does to a role that is up.
func (a *app) workStep(s *shift.Shift, w work.Work, role, text string) (task.Task, error) {
	if _, err := s.Crew.Role(role); err != nil {
		return task.Task{}, err
	}

	t, pane, err := a.openTask(s, rolePick{role: role, asked: text}, ledger.NewTask{By: s.By, Project: w.Project,
		Works: []string{w.ID}})
	if err != nil {
		return t, err
	}

	a.assignTo(s, t, pane)

	return t, nil
}

func (a *app) workOutCommand() *cobra.Command {
	var out work.Outward

	c := &cobra.Command{
		Use:   "out <id> --what \"<what>\" --to \"<whom>\" --yes <A-n>",
		Short: "Record what went outside for a work (sent, published, paid), on the owner's yes to the ask --yes names",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out.What, out.To, out.Yes = strings.TrimSpace(out.What), strings.TrimSpace(out.To), strings.TrimSpace(out.Yes)
			if out.What == "" || out.To == "" || out.Yes == "" {
				return errors.New("--what, --to and --yes: what went out, to whom, and the ask the owner said yes to")
			}

			return a.withState(func(s *shift.Shift) error {
				store := workStore(s.Crew)

				w, err := store.Get(args[0])
				if err != nil {
					return err
				}

				ask, err := askStore(s.Crew).Get(out.Yes)
				if err != nil {
					return err
				}

				if err := outwardYes(w, ask, taskStore(s.Crew)); err != nil {
					return err
				}

				out.Yes, out.At, out.By, out.Answer = ask.ID, s.Now(), s.By, ask.Answer
				w.Out, w.Updated = append(w.Out, out), s.Now()

				if err := store.Put(w); err != nil {
					return err
				}

				s.Log("", "work-out", w.ID, fmt.Sprintf("%s to %s, on the owner's yes (%s)", out.What, out.To, ask.ID))
				fmt.Fprintf(a.out, "%s · out: %s to %s (yes: %s)\n", w.ID, out.What, out.To, ask.ID)

				return nil
			})
		},
	}

	c.Flags().StringVar(&out.What, "what", "", "what went out: the letter on the dates, version 2.4, the invoice for November")
	c.Flags().StringVar(&out.To, "to", "", "to whom or where: the client, the release page, the bank")
	c.Flags().StringVar(&out.Yes, "yes", "", "the ask (A-n) about this work the owner said yes to")

	return c
}

// outwardYes checks that ask is the owner's yes for work w to go outside: a decision about it (the work, or one of its
// steps), closed by the owner himself (his hand, the cockpit, a plugin in his voice) with yes or his words, and not
// spent on something that went out already.
func outwardYes(w work.Work, ask asks.Ask, tasks *task.Store) error {
	about := ask.Work == w.ID
	if !about && ask.Task != "" {
		if t, err := tasks.Get(ask.Task); err == nil {
			for _, r := range t.Works {
				about = about || work.SameRef(r, w.ID)
			}
		}
	}

	switch {
	case !about:
		return fmt.Errorf("%s is not about %s: ask the owner about this work (zmina todo add --decide --work %s …)", ask.ID, w.ID, w.ID)
	case ask.Open():
		return fmt.Errorf("%s is not answered yet: nothing goes out before the owner says yes", ask.ID)
	case ask.State != asks.Yes && ask.State != asks.Answered:
		return fmt.Errorf("%s was closed as %s, not a yes: nothing goes out", ask.ID, ask.State)
	case !strings.HasPrefix(ask.ClosedBy, "owner") && !strings.HasPrefix(ask.ClosedBy, "plugin "):
		return fmt.Errorf("%s was answered by %s, not by the owner: a yes to go outside is his own", ask.ID, orText(ask.ClosedBy, "zmina"))
	}

	for _, o := range w.Out {
		if o.Yes == ask.ID {
			return fmt.Errorf("%s was the yes for %q already: one yes, one thing out; ask again", ask.ID, o.What)
		}
	}

	return nil
}

// workRounds is the review rounds task t gets out of the crew file's: the fewest its works here allow.
func workRounds(c *crew.Crew, t task.Task, rounds int) int {
	if len(t.Works) == 0 {
		return rounds
	}

	var ws []work.Work

	for _, ref := range t.Works {
		if w, err := workStore(c).Get(ref); err == nil {
			ws = append(ws, w)
		}
	}

	return work.ReviewRounds(ws, rounds)
}
