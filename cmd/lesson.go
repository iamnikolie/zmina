package cmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/limits"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

// Lessons: roles file the rules they learned; a daily triage (lessons: on in the crew file) sorts them into one
// draft merge request on the crew's agentic-os, which only the owner's merge applies.

const (
	// lessonsCheckEvery is how often an open lessons merge request is looked at on the remote.
	lessonsCheckEvery = time.Hour
	// lessonsRecheck is how often the forge is asked again about an MR the owner marked done while it cannot be reached.
	lessonsRecheck = 5 * time.Minute
	// lessonsRunStale is how long a run may hold the record before it is taken as gone.
	lessonsRunStale = time.Hour
)

// lessonSeat, when set, is the seat a run uses in place of Claude Code under the crew's namespace (tests set it).
var lessonSeat func(model string) lesson.Seat

func lessonDir(c *crew.Crew) string { return filepath.Join(c.StateDir(), "lessons") }

func lessonStore(c *crew.Crew) *lesson.Store {
	return &lesson.Store{Dir: filepath.Join(lessonDir(c), "items")}
}

func (a *app) lessonCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "lesson",
		Short: "Lessons the roles learned: add one, list them; a daily triage offers them as one draft MR (lessons: on)",
	}

	c.AddCommand(a.lessonAddCommand(), a.lessonLsCommand(), a.lessonShowCommand(), a.lessonDropCommand(),
		a.lessonTriageCommand(), a.lessonPruneCommand())

	return c
}

func (a *app) lessonAddCommand() *cobra.Command {
	var (
		why, applies, inFile, taskID, file, role string
	)

	c := &cobra.Command{
		Use:   "add [<rule>]",
		Short: "File a lesson (--why, --applies every|role|task|unsure) or --file in the ### rule / Why: / Applies to: format",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var items []lesson.Lesson

			switch {
			case file != "":
				raw, err := readInput(file)
				if err != nil {
					return err
				}

				if items, err = lesson.ParseMarkdown(string(raw)); err != nil {
					return err
				}
			case len(args) == 1:
				ap, err := lesson.ParseApplies(applies)
				if err != nil {
					return err
				}

				if strings.TrimSpace(why) == "" {
					return errors.New("a lesson needs --why")
				}

				items = []lesson.Lesson{{Rule: args[0], Why: why, Applies: ap, InFile: inFile}}
			default:
				return errors.New("give the rule, or --file")
			}

			if taskID != "" {
				taskID = task.Normalize(taskID)
			}

			return a.withState(func(s *shift.Shift) error {
				if role == "" {
					role = s.By
				}

				added, again, err := addLessons(s, items, role, taskID)
				for _, l := range added {
					fmt.Fprintln(a.out, l.ID)

					if again[l.ID] {
						fmt.Fprintf(a.err, "zmina: %s: you filed this rule already (%s); nothing new is filed\n", l.ID, l.State)
					}
				}

				return err
			})
		},
	}

	c.Flags().StringVar(&why, "why", "", "why it holds (what went wrong without it)")
	c.Flags().StringVar(&applies, "applies", "unsure", "every (every seat), role (this role), task (one task) or unsure")
	c.Flags().StringVar(&inFile, "in-file", "", "the instruction file that says it already, if one does")
	c.Flags().StringVar(&taskID, "task", "", "the task it came from")
	c.Flags().StringVar(&file, "file", "", "lessons in the markdown format (- for stdin)")
	c.Flags().StringVar(&role, "from", "", "the role that learned it (default $ZMINA_ROLE, else hand)")

	return c
}

func readInput(file string) ([]byte, error) {
	if file == "-" {
		return readAllStdin()
	}

	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("lessons: %w", err)
	}

	return raw, nil
}

func readAllStdin() ([]byte, error) {
	var b strings.Builder

	buf := make([]byte, 32<<10)

	for {
		n, err := os.Stdin.Read(buf)
		b.Write(buf[:n])

		if err != nil {
			break
		}
	}

	return []byte(b.String()), nil
}

// addLessons scans and stores lessons. One that carries a secret or a customer's data is refused whole — the scan
// names the rule and the line, never the text — and nothing of it is kept. The rest are stored.
// addLessons files lessons the scan lets through; the same rule the role filed already is that lesson again (again
// names it), not a new one.
func addLessons(s *shift.Shift, items []lesson.Lesson, role, taskID string) (added []lesson.Lesson, again map[string]bool,
	err error,
) {
	deny, err := lessonDeny(s.Crew)
	if err != nil {
		return nil, nil, err
	}

	var refused []string

	again = map[string]bool{}

	// What the role filed already, read once: the same rule again is the lesson it is, not a new one.
	all, _ := lessonStore(s.Crew).All()

	for i, l := range items {
		text := l.Rule + "\n" + l.Why + "\n" + l.InFile
		if f := lesson.Scan(text, deny); len(f) > 0 {
			refused = append(refused, fmt.Sprintf("item %d of the input refused: it carries %s (line %d)", i+1, f[0].Rule, f[0].Line))
			s.Log(role, "lesson-reject", taskID, f[0].Rule)

			continue
		}

		l.Role, l.Task = role, taskID

		if had, ok := lesson.Filed(all, role, l.Rule); ok {
			s.Log(role, "lesson-dup", taskID, had.ID+": "+had.Rule)
			added, again[had.ID] = append(added, had), true

			continue
		}

		got, err := lessonStore(s.Crew).Add(l, s.Now())
		if err != nil {
			return added, again, err
		}

		s.Log(role, "lesson-add", taskID, got.ID+": "+got.Rule)
		added = append(added, got)
		all = append(all, got)
	}

	if len(refused) > 0 {
		return added, again, errors.New(strings.Join(refused, "; ") + "; no secret or customer data goes into a lesson")
	}

	return added, again, nil
}

// lessonDeny is the crew's own words no lesson may carry (lessons.deny). A deny file named but unreadable is an
// error: lessons are refused rather than let through unchecked.
func lessonDeny(c *crew.Crew) ([]string, error) {
	if c.Lessons.Deny == "" {
		return nil, nil
	}

	raw, err := os.ReadFile(c.Lessons.Deny)
	if err != nil {
		return nil, fmt.Errorf("lessons.deny %s cannot be read (%w): no lesson is taken or offered unchecked", c.Lessons.Deny, err)
	}

	var out []string

	for _, line := range strings.Split(string(raw), "\n") {
		if w := strings.TrimSpace(line); w != "" && !strings.HasPrefix(w, "#") {
			out = append(out, w)
		}
	}

	return out, nil
}

// lessonsFromCheckpoint stores the lessons a checkpoint or result carries in a section named lessons, in the
// markdown format; empty, none or unknown means none. A bad section is said, the checkpoint is saved anyway.
func lessonsFromCheckpoint(s *shift.Shift, values map[string]string, role, taskID string) error {
	text := strings.TrimSpace(values["lessons"])
	switch strings.ToLower(text) {
	case "", "none", "unknown", "no", "-":
		return nil
	}

	items, err := lesson.ParseMarkdown(text)
	if err != nil {
		return fmt.Errorf("the lessons section: %w", err)
	}

	_, _, err = addLessons(s, items, role, taskID)

	return err
}

func (a *app) lessonLsCommand() *cobra.Command {
	var all bool

	c := &cobra.Command{
		Use:   "ls",
		Short: "The lessons waiting (--all: every one), the open lessons MR and the last run",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.readState(func(s *shift.Shift) error {
				items, err := lessonStore(s.Crew).All()
				if err != nil {
					return err
				}

				for _, l := range items {
					if all || l.State == lesson.New {
						fmt.Fprintf(a.out, "%-6s %-7s %-10s %-12s %s\n", l.ID, l.State, l.Role, l.Applies, l.Rule)
					}
				}

				if line := lessonsLine(s.Crew); line != "" {
					fmt.Fprintln(a.out, line)
				}

				return nil
			})
		},
	}

	c.Flags().BoolVar(&all, "all", false, "every lesson, also those in an MR, merged or dropped")

	return c
}

func (a *app) lessonShowCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "show <id>",
		Short: "One lesson whole",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.readState(func(s *shift.Shift) error {
				l, err := lessonStore(s.Crew).Get(args[0])
				if err != nil {
					return err
				}

				fmt.Fprintf(a.out, "%s · %s · from %s %s · %s\nrule: %s\nwhy: %s\napplies to: %s\n", l.ID, l.State, l.Role,
					l.Task, l.At.Local().Format(time.DateTime), l.Rule, l.Why, l.Applies)

				for _, kv := range [][2]string{{"in a file already", l.InFile}, {"verdict", l.Verdict},
					{"reason", l.Reason}, {"mr", l.MR}} {
					if kv[1] != "" {
						fmt.Fprintf(a.out, "%s: %s\n", kv[0], kv[1])
					}
				}

				return nil
			})
		},
	}
}

func (a *app) lessonDropCommand() *cobra.Command {
	var reason string

	c := &cobra.Command{
		Use:   "drop <id...>",
		Short: "Drop lessons still waiting (--reason)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.withState(func(s *shift.Shift) error {
				for _, id := range args {
					l, err := lessonStore(s.Crew).Get(id)
					if err != nil {
						return err
					}

					if l.State != lesson.New {
						return fmt.Errorf("%s is %s, not waiting", l.ID, l.State)
					}

					l.State, l.Reason, l.Updated = lesson.Dropped, or(reason, "dropped by "+s.By), s.Now()
					if err := lessonStore(s.Crew).Put(l); err != nil {
						return err
					}

					s.Log(s.By, "lesson-drop", l.Task, l.ID+": "+l.Reason)
				}

				return nil
			})
		},
	}

	c.Flags().StringVar(&reason, "reason", "", "why")

	return c
}

func or(v, fallback string) string {
	if v == "" {
		return fallback
	}

	return v
}

// lessonsLine is what ls says of the lessons: how many wait, the open MR, the last run's trouble. Empty when the
// crew has none and lessons are off.
func lessonsLine(c *crew.Crew) string {
	items, _ := lessonStore(c).All()

	waiting := 0

	for _, l := range items {
		if l.State == lesson.New {
			waiting++
		}
	}

	st, _ := lesson.LoadState(lessonDir(c))

	if !c.Lessons.On && waiting == 0 && st.Open == nil {
		return ""
	}

	parts := []string{fmt.Sprintf("lessons: %d waiting", waiting)}

	switch {
	case st.Open != nil && st.Open.URL != "":
		parts = append(parts, "MR open "+st.Open.URL)
	case st.Open != nil:
		parts = append(parts, "branch "+st.Open.Branch+" open")
	}

	parts = append(parts, pruneLine(c)...)

	if !c.Lessons.On {
		parts = append(parts, "triage off (lessons: on in the crew file)")
	} else if st.Held != "" {
		parts = append(parts, "held after a refused push: zmina lesson triage tries again")
	} else if st.LastError != "" {
		parts = append(parts, "last run failed: "+st.LastError)
	}

	return strings.Join(parts, " · ")
}

func (a *app) lessonTriageCommand() *cobra.Command {
	var dry, scheduled bool

	c := &cobra.Command{
		Use:   "triage",
		Short: "Sort the waiting lessons now and open the draft MR (the ticker does it daily); --dry-run prints the plan",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.lessonTriage(cmd.Context(), dry, scheduled)
		},
	}

	c.Flags().BoolVar(&dry, "dry-run", false, "run the seat and print its plan; no branch is pushed, nothing changes")
	c.Flags().BoolVar(&scheduled, "scheduled", false, "started by the ticker")
	_ = c.Flags().MarkHidden("scheduled")

	return c
}

// lessonRun is what the lock-held start of a run hands to the part that runs outside it.
type lessonRun struct {
	cfg     lesson.Config
	lessons []lesson.Lesson
	model   string
	budget  float64
	dir     string
	crew    *crew.Crew
}

// lessonTriage runs one triage: the start under the lock (is one due, which lessons, mark it running), the seat and
// the git work outside it, then the record under the lock again.
func (a *app) lessonTriage(ctx context.Context, dry, scheduled bool) error {
	var run lessonRun

	err := a.withState(func(s *shift.Shift) error {
		r, err := lessonStart(s, dry, scheduled)
		run = r

		return err
	})
	if err != nil || run.crew == nil {
		return err
	}

	if ctx == nil {
		ctx = context.Background()
	}

	seat := lesson.ClaudeSeatIn(crew.ExpandHome(run.crew.Namespace), run.model)
	if lessonSeat != nil {
		seat = lessonSeat(run.model)
	}

	res, terr := lesson.Triage(ctx, run.cfg, run.lessons, seat)

	if dry {
		a.printPlan(res)

		// The dry run's branch is only the plan's scaffolding: one left behind is said, and the run goes on.
		if _, err := lesson.Git(run.cfg.Repo, "branch", "-D", res.Branch); err != nil && res.Branch != "" {
			fmt.Fprintf(a.err, "zmina: warning: the dry run's branch %s was not deleted: %v\n", res.Branch, err)
		}

		return a.withState(func(s *shift.Shift) error { return lessonFinish(s, run, res, terr, true) })
	}

	if terr == nil && len(res.Applied) > 0 {
		title := fmt.Sprintf("Lessons %s: %d rules from the %s crew", run.cfg.Now.Format("2006-01-02"), len(res.Applied),
			run.crew.Name)
		desc := fmt.Sprintf("%d lessons as one commit each (its message: the rule, why, from whom). %d dropped, %d "+
			"questions: zmina todo on the crew's cockpit. Drafted by zmina; it never merges.",
			len(res.Applied), len(res.Dropped), len(res.Questions))

		terr = lesson.Push(run.cfg, &res, title, desc)
		if terr == nil && res.MRURL != "" && run.cfg.Onto == nil {
			res.Draft, res.DraftVia = lesson.ReadDraft(res.MRURL)
		}
	}

	err = a.withState(func(s *shift.Shift) error { return lessonFinish(s, run, res, terr, false) })
	if terr != nil {
		return terr
	}

	a.printPlan(res)

	return err
}

// lessonStart decides under the lock whether a run goes, and marks it running.
func lessonStart(s *shift.Shift, dry, scheduled bool) (lessonRun, error) {
	c := s.Crew
	dir := lessonDir(c)

	if !c.Lessons.On && !dry {
		return lessonRun{}, errors.New("lessons are off for this crew: lessons: on in its crew file turns the daily triage on")
	}

	st, err := lesson.LoadState(dir)
	if err != nil {
		return lessonRun{}, err
	}

	if !st.Running.IsZero() && s.Now().Sub(st.Running) < lessonsRunStale {
		return lessonRun{}, quiet(scheduled, "a lessons run is already going since "+st.Running.Local().Format(time.TimeOnly))
	}

	// The weekly prune pass works in the same repository: one at a time.
	if pst, _ := lesson.LoadPruneState(dir); !pst.Running.IsZero() && s.Now().Sub(pst.Running) < lessonsRunStale {
		return lessonRun{}, quiet(scheduled, "a prune pass is going since "+pst.Running.Local().Format(time.TimeOnly))
	}

	// The open MR takes the new lessons, unless the owner marked its todo done: then it is closing, and they wait for the next.
	var onto *lesson.Open

	if st.Open != nil && !dry {
		if !openTodo(c, st.Open) {
			return lessonRun{}, quiet(scheduled, "the lessons MR "+or(st.Open.URL, st.Open.Branch)+" is closing: new lessons wait for the next")
		}

		onto = st.Open
	}

	if st.Held != "" && scheduled {
		return lessonRun{}, quiet(scheduled, "held after a refused push ("+st.Held+"): zmina lesson triage tries again")
	}

	items, err := lessonStore(c).All()
	if err != nil {
		return lessonRun{}, err
	}

	var fresh []lesson.Lesson

	for _, l := range items {
		if l.State == lesson.New {
			fresh = append(fresh, l)
		}
	}

	if len(fresh) == 0 {
		return lessonRun{}, quiet(scheduled, "no lessons wait")
	}

	repo, branch, err := lessonsRepoOf(c)
	if err != nil {
		return lessonRun{}, err
	}

	// The week's runs stay within week_budget: this run may spend what is left of it, up to its own budget.
	spent := lessonsWeekSpend(c, s.Now())
	budget := min(c.Lessons.RunBudget(), c.Lessons.RunWeekBudget()-spent)

	if budget < 0.5 {
		s.Log("ticker", "triage-skipped", "", fmt.Sprintf("week budget spent: $%.2f of $%.2f", spent, c.Lessons.RunWeekBudget()))

		return lessonRun{}, quiet(scheduled, fmt.Sprintf("this week's lessons budget is spent ($%.2f of $%.2f)", spent,
			c.Lessons.RunWeekBudget()))
	}

	deny, err := lessonDeny(c)
	if err != nil {
		s.Log("ticker", "triage-failed", "", err.Error())

		return lessonRun{}, err
	}

	st.Running = s.Now()
	if err := lesson.SaveState(dir, st); err != nil {
		return lessonRun{}, err
	}

	s.Log("ticker", "triage", "", fmt.Sprintf("%d lessons, %s on %s", len(fresh), c.Lessons.RunModel(), filepath.Base(repo)))

	return lessonRun{
		cfg: lesson.Config{Repo: repo, Branch: branch, Agents: c.Agents, Roles: c.Names(), Targets: lessonTargets(c, repo),
			Work: filepath.Join(dir, "work"),
			Deny: deny, Budget: budget, Now: s.Now(), Onto: onto},
		lessons: fresh, model: c.Lessons.RunModel(), budget: budget, dir: dir, crew: c,
	}, nil
}

// lessonsRepoOf is the crew's instruction repository and the branch its MRs go into: the lessons block's, else the git
// toplevel of the agents dir and its origin's default branch.
func lessonsRepoOf(c *crew.Crew) (repo, branch string, err error) {
	repo = c.Lessons.Repo
	if repo == "" {
		if repo, err = lesson.FindRepo(c.Agents); err != nil {
			return "", "", err
		}
	}

	branch = c.Lessons.Branch
	if branch == "" {
		branch = lesson.DefaultBranch(repo, "origin")
	}

	return repo, branch, nil
}

// lessonTargets is the instruction file, relative to the repository, of each role that has no AGENT.md (or AGENTS.md) in
// the agents dir: the crew file's lessons.targets, else the repository's AGENTS.md, else its CLAUDE.md. A role with its own
// file is not in it.
func lessonTargets(c *crew.Crew, repo string) map[string]string {
	fallback := "CLAUDE.md"
	if _, err := os.Stat(filepath.Join(repo, "AGENTS.md")); err == nil {
		fallback = "AGENTS.md"
	}

	out := map[string]string{}

	for _, r := range c.Names() {
		base, _, _ := strings.Cut(r, "#")
		dir := filepath.Join(crew.ExpandHome(c.Agents), base)

		if c.Agents != "" && (fileExists(filepath.Join(dir, "AGENT.md")) || fileExists(filepath.Join(dir, "AGENTS.md"))) {
			continue
		}

		out[r] = cmp.Or(c.Lessons.Targets[base], fallback)
	}

	return out
}

// lessonsWeekSpend is what the crew's lessons runs cost since Monday (the crew's clock), from the log.
func lessonsWeekSpend(c *crew.Crew, now time.Time) float64 {
	local := now.In(c.Location())
	monday := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, local.Location()).
		AddDate(0, 0, -(int(local.Weekday())+6)%7)

	evs, _ := eventLog(c).Read(events.Filter{Since: monday})

	var sum float64

	for _, e := range evs {
		if e.Event == "lessons-cost" {
			v, err := strconv.ParseFloat(strings.TrimPrefix(strings.Fields(e.Detail + " ")[0], "$"), 64)
			if err == nil {
				sum += v
			}
		}
	}

	return sum
}

// quiet is a reason a run does not go: an error by hand, nothing for the ticker.
func quiet(scheduled bool, why string) error {
	if scheduled {
		return nil
	}

	return errors.New(why)
}

// lessonFinish records a run under the lock: the lessons' states, the open MR, the owner's todo, the cost.
func lessonFinish(s *shift.Shift, run lessonRun, res lesson.Result, runErr error, dry bool) error {
	st, err := lesson.LoadState(run.dir)
	if err != nil {
		return err
	}

	st.Running, st.LastRun, st.LastCost = time.Time{}, s.Now(), res.Cost
	st.LastError = ""

	// Every run's cost goes in the log, a failed one too: zmina usage sums it as the lessons triage.
	if res.Cost > 0 {
		s.Log("ticker", "lessons-cost", "", fmt.Sprintf("$%.2f", res.Cost))
	}

	if runErr != nil {
		st.LastError = runErr.Error()
		s.Log("ticker", "triage-failed", "", runErr.Error())
		s.AddNotes([]string{fmt.Sprintf("lessons triage failed: %v", runErr)})

		if res.PushRefused {
			st.Held = runErr.Error()
			s.Log("ticker", "triage-held", "", "the daily run waits until a run by hand: zmina lesson triage")
		}

		return lesson.SaveState(run.dir, st)
	}

	if !dry && res.Pushed {
		st.Held = ""
	}

	if dry {
		return lesson.SaveState(run.dir, st)
	}

	store := lessonStore(s.Crew)
	mr := or(res.MRURL, res.Branch)

	var (
		ids      []string
		problems lessonProblems
	)

	// A lesson that cannot be read or written stays as it was: the run goes on (its MR is pushed, its state must be
	// recorded), and the failure is told when the record is made.
	mark := func(id string, state lesson.State, verdict, reason string) {
		l, err := store.Get(id)
		if err != nil {
			problems.add("lesson "+id, err)

			return
		}

		l.State, l.Verdict, l.Reason, l.Updated = state, verdict, reason, s.Now()
		if state == lesson.InMR {
			l.MR = mr
		}

		if err := store.Put(l); err != nil {
			problems.add("lesson "+id, err)
		}
	}

	var applied []string

	for _, ap := range res.Applied {
		mark(ap.ID, lesson.InMR, "applied", ap.File)
		ids = append(ids, ap.ID)
		applied = append(applied, ap.ID)
	}

	for _, d := range res.Dropped {
		mark(d.ID, lesson.Dropped, d.Verdict, d.Reason)
	}

	// A question the owner was asked before (the same rule and words, see lesson.QuestionKey) is not asked again.
	fresh := st.Fresh(res.Questions)
	isFresh := map[string]bool{}

	for _, q := range fresh {
		isFresh[q] = true
	}

	if again := len(res.Questions) - len(fresh); again > 0 {
		s.Log("ticker", "lessons-asked-before", "", fmt.Sprintf("%d questions not asked again", again))
	}

	// A lesson the run asked the owner about is settled only once its question is on the owner's todo: then it rides
	// with the MR pushed (one of the MR's lessons, settled with it), or, with nothing pushed, is dropped as asked. One
	// asked before is dropped now. One whose todo could not be written stays new and out of the MR's lessons, so that
	// the MR's settling never settles it: the next run asks again.
	var asking []string

	for _, l := range run.lessons {
		q := questionFor(res.Questions, l.ID)

		switch {
		case q == "":
		case !isFresh[q]:
			mark(l.ID, lesson.Dropped, "question", "asked before: "+q)
		default:
			asking = append(asking, l.ID)
		}
	}

	res.Questions = fresh

	// asked records the questions as put to the owner, once their todo is written, and settles their lessons; it
	// returns those that ride with the MR, for its lessons.
	asked := func() []string {
		st.Remember(res.Questions)

		var riding []string

		for _, id := range asking {
			q := questionFor(res.Questions, id)
			if !res.Pushed {
				mark(id, lesson.Dropped, "question", q)

				continue
			}

			mark(id, lesson.InMR, "question", q)
			riding = append(riding, id)
		}

		return riding
	}

	// askQuestions hands the questions to the dispatcher, not to the owner: they are hygiene, which never reaches him
	// by itself. The dispatcher answers what it can and puts to him, as an ask of its own, only what only he can answer.
	// It returns the lessons that ride with the MR; none when the note could not be queued.
	askQuestions := func(text string) []string {
		if _, err := s.Note("ticker", lessonQuestionsNote(text), false); err != nil {
			problems.add("the dispatcher's note with the questions", err)

			return nil
		}

		s.Log("ticker", "lessons-asked", "", "the dispatcher")

		return asked()
	}

	text := lessonTodoText(res, run, 0)

	folded := res.Pushed && run.cfg.Onto != nil && st.Open != nil && st.Open.Branch == res.Branch
	if res.Pushed && run.cfg.Onto != nil && !folded {
		// The MR it was added to was settled meanwhile: the branch is pushed again, and has no MR.
		res.PushNote = "the MR these were added to was closed meanwhile: open a merge request from the branch by hand"
		text = lessonTodoText(res, run, 0)
	}

	switch {
	case folded:
		st.Open.IDs = append(st.Open.IDs, ids...)
		st.Open.Applied = append(st.Open.Applied, applied...)
		st.Open.Tip, st.Open.Waiting = res.Tip, 0

		// The MR's todo gains what was committed and dropped; its questions are a todo of their own, told as new.
		questions := res.Questions
		res.Questions = nil

		if ask, err := askStore(s.Crew).Get(st.Open.Todo); err == nil && ask.Open() {
			ask.Text = withWaiting(ask.Text, 0) + "\nAdded " + s.Now().In(s.Crew.Location()).Format("Mon 2 Jan") + ":" +
				lessonLines(res, run)
			ask.Updated = s.Now()

			if err := askStore(s.Crew).Put(ask); err != nil {
				problems.add("todo "+ask.ID, err)
			}
		}

		res.Questions = questions
		if len(questions) > 0 {
			st.Open.IDs = append(st.Open.IDs, askQuestions("The lessons run added to the MR "+or(st.Open.URL, st.Open.Branch)+
				" and has questions for you."+questionLines(questions))...)
		}

		s.Log("ticker", "lessons-folded", "", fmt.Sprintf("%d lessons into %s", len(res.Applied), or(st.Open.URL, st.Open.Branch)))
	case res.Pushed:
		// The MR is on the remote: it is recorded as open even when the owner's todo could not be written, or the
		// next day's run would open another.
		ask, err := askStore(s.Crew).Add(asks.Ask{Kind: asks.Check, Title: "Lessons MR to review",
			Text: text, Role: "ticker", By: "ticker"}, s.Now())
		if err != nil {
			// Add names the ask it failed to write: the open MR must not point at a todo that is not there.
			problems.add("the owner's todo for the MR", err)

			ask.ID = ""
		} else {
			ids = append(ids, asked()...)
		}

		st.Open = &lesson.Open{Branch: res.Branch, Target: run.cfg.Branch, URL: res.MRURL, Base: res.Base, Tip: res.Tip,
			IDs: ids, Applied: applied, Todo: ask.ID, Opened: s.Now()}
		s.Log("ticker", "lessons-mr", "", strings.TrimSpace(or(res.MRURL, res.Branch)+" "+ask.ID))
		s.Log("ticker", "lessons-draft", "", lessonDraftLine(res, run.cfg.Remote))
	case len(res.Questions) > 0:
		askQuestions(text)
	}

	if perr := problems.report(s); perr != nil {
		st.LastError = perr.Error()

		// What was saved is kept (the notes, the event) and the command fails with what was not.
		return shift.Partial(errors.Join(perr, lesson.SaveState(run.dir, st)))
	}

	return lesson.SaveState(run.dir, st)
}

// lessonQuestionsTitle is the title of the owner's todo with the lessons run's questions, as earlier builds made it;
// the beat moves such a todo to the dispatcher (staleLessonQuestions).
const lessonQuestionsTitle = "Lessons: questions"

// lessonQuestionsMoved is the answer of such a todo zmina closed because the questions are the dispatcher's now.
const lessonQuestionsMoved = "lesson questions go to the dispatcher now, not to the owner; zmina moved it"

// lessonQuestionsNote is the dispatcher's note with a lessons run's questions.
func lessonQuestionsNote(text string) string {
	return lessonQuestionsTitle + " (not put to the owner: answer what you can; what only he can answer, ask him with " +
		"zmina todo add). " + text
}

// lessonProblems collects what a record of lessons could not read or write. Such a failure must not stop the record
// (the state of an MR that was pushed has to be saved all the same), and must not go unseen: report makes it an event
// of the log and a note for the dispatcher, and an error for the caller.
type lessonProblems struct{ errs []error }

func (p *lessonProblems) add(what string, err error) {
	p.errs = append(p.errs, fmt.Errorf("%s: %w", what, err))
}

// report logs and notes the problems, and returns them as one error; nil when there are none.
func (p *lessonProblems) report(s *shift.Shift) error {
	if len(p.errs) == 0 {
		return nil
	}

	err := errors.Join(p.errs...)
	what := strings.ReplaceAll(err.Error(), "\n", "; ")

	s.Log("ticker", "lesson-state-failed", "", what)
	s.AddNotes([]string{clip(fmt.Sprintf("lessons: %d records could not be saved, a lesson may be offered again: %s",
		len(p.errs), what), 300)})

	return err
}

func questionFor(questions []string, id string) string {
	for _, q := range questions {
		if strings.HasPrefix(q, id+" ") {
			return q
		}
	}

	return ""
}

// lessonDraftLine says what the push left on the forge: the MR read back as a draft or not, or the pushed ref when
// nothing on this node could read the MR.
func lessonDraftLine(res lesson.Result, remote string) string {
	ref := or(remote, "origin") + " refs/heads/" + res.Branch

	switch {
	case res.MRURL == "":
		return "pushed " + ref + " (no MR url in the push reply)"
	case res.Draft == "yes":
		return "draft " + res.MRURL + " (read by " + res.DraftVia + ")"
	case res.Draft == "no":
		return "NOT A DRAFT " + res.MRURL + " (read by " + res.DraftVia + "): its title starts with Draft:, check it"
	}

	return "pushed " + ref + "; " + res.MRURL + " not read back (no glab or gl profile for its host)"
}

// lessonTodoText is the owner's todo for a run: the MR, the lessons in it, what was dropped, the questions, and how
// many new lessons wait for it.
func lessonTodoText(res lesson.Result, run lessonRun, waiting int) string {
	var b strings.Builder

	if res.Draft == "no" {
		fmt.Fprintf(&b, "NOT A DRAFT: GitLab holds %s as a ready MR (read by %s); mark it draft before anyone merges "+
			"it by mistake. ", res.MRURL, res.DraftVia)
	}

	if res.Pushed {
		kind := "Draft MR"
		if res.Draft == "no" {
			kind = "MR"
		}

		fmt.Fprintf(&b, "%s %s on %s: %d lessons, one commit each. Review and merge it in GitLab (zmina never "+
			"merges); mark this done if you close it instead.", kind, or(res.MRURL, res.Branch), filepath.Base(run.cfg.Repo),
			len(res.Applied))

		if res.PushNote != "" {
			b.WriteString(" " + res.PushNote + ".")
		}
	} else {
		b.WriteString("The lessons run committed nothing; it has questions for you.")
	}

	b.WriteString(lessonLines(res, run))

	if waiting > 0 {
		fmt.Fprintf(&b, "\n%d new lessons wait for this MR.", waiting)
	}

	return b.String()
}

// lessonLines is a run's lessons for the owner's todo, a line each: what was committed and to which file, what was
// dropped and why, the questions.
func lessonLines(res lesson.Result, run lessonRun) string {
	var b strings.Builder

	rule := map[string]string{}
	for _, l := range run.lessons {
		rule[l.ID] = l.Rule
	}

	for _, ap := range res.Applied {
		fmt.Fprintf(&b, "\n- %s -> %s: %s", ap.ID, ap.File, rule[ap.ID])
	}

	for _, d := range res.Dropped {
		fmt.Fprintf(&b, "\n- %s dropped (%s): %s", d.ID, d.Verdict, d.Reason)
	}

	b.WriteString(questionLines(res.Questions))

	return b.String()
}

// questionLines is the questions for the owner's todo, a line each.
func questionLines(questions []string) string {
	var b strings.Builder

	for _, q := range questions {
		b.WriteString("\nQuestion: " + q)
	}

	return b.String()
}

func (a *app) printPlan(res lesson.Result) {
	for _, ap := range res.Applied {
		fmt.Fprintf(a.out, "%s -> %s (%s)\n", ap.ID, ap.File, shortSHA(ap.Commit))
	}

	for _, d := range res.Dropped {
		fmt.Fprintf(a.out, "%s %s: %s\n", d.ID, d.Verdict, d.Reason)
	}

	for _, q := range res.Questions {
		fmt.Fprintln(a.out, "question:", q)
	}

	switch {
	case res.MRURL != "":
		fmt.Fprintln(a.out, "draft MR:", res.MRURL)
	case res.Pushed:
		fmt.Fprintln(a.out, "pushed", res.Branch+";", res.PushNote)
	}

	fmt.Fprintf(a.out, "cost $%.2f\n", res.Cost)
}

func shortSHA(s string) string {
	if len(s) > 7 {
		return s[:7]
	}

	return s
}

// lessonsBeat is the ticker's part: follow the open lessons MR (hourly) and start the day's run when one is due. The
// run goes in a process of its own, so a beat never waits for the seat.
func (a *app) lessonsBeat(now time.Time) {
	var (
		c       *crew.Crew
		st      lesson.RunState
		due     bool
		waiting int
	)

	_ = a.readState(func(s *shift.Shift) error {
		c = s.Crew
		st, _ = lesson.LoadState(lessonDir(c))
		items, _ := lessonStore(c).All()

		for _, l := range items {
			if l.State == lesson.New {
				waiting++
			}
		}

		// The day's run is a model call: none while the Claude plan is held, nor while the prune pass works the repository.
		pst, _ := lesson.LoadPruneState(lessonDir(c))
		pruning := !pst.Running.IsZero() && now.Sub(pst.Running) < lessonsRunStale
		due = lessonsDue(c, st, waiting, now) && !pruning && !s.PlanHeldFor(limits.PlanClaude, now)

		return nil
	})

	if c == nil || !c.Lessons.On {
		return
	}

	if st.Open != nil {
		a.lessonsFollow(c, st, waiting, now)

		// The day's new lessons go into the open MR rather than wait for it: once the look above left it open and its
		// todo still waits on the owner (one he marked done is closing).
		if cur, err := lesson.LoadState(lessonDir(c)); err != nil || cur.Open == nil || !openTodo(c, cur.Open) {
			return
		}
	}

	if due {
		a.spawnLessonRun(c)
	}
}

// openTodo reports whether the open MR's todo still waits on the owner; an MR whose todo could not be written has none,
// and waits all the same.
func openTodo(c *crew.Crew, open *lesson.Open) bool {
	if open.Todo == "" {
		return true
	}

	ask, err := askStore(c).Get(open.Todo)

	return err == nil && ask.Open()
}

// lessonsDue reports whether the day's run should start: on, past its time today, not run today, lessons waiting,
// no run going. An MR that is open takes the run's commits (Config.Onto).
func lessonsDue(c *crew.Crew, st lesson.RunState, waiting int, now time.Time) bool {
	if !c.Lessons.On || waiting == 0 || st.Held != "" {
		return false
	}

	if !st.Running.IsZero() && now.Sub(st.Running) < lessonsRunStale {
		return false
	}

	local := now.In(c.Location())
	h, m := c.Lessons.RunAt()
	at := time.Date(local.Year(), local.Month(), local.Day(), h, m, 0, 0, local.Location())

	if local.Before(at) {
		return false
	}

	last := st.LastRun.In(c.Location())

	return st.LastRun.IsZero() || last.Year() != local.Year() || last.YearDay() != local.YearDay()
}

// lessonFinished asks the remote whether the open MR is merged or gone; a seam for tests.
var lessonFinished = lesson.Finished

// sameOpenMR reports whether two reads of the open MR are of the same commits and lessons.
func sameOpenMR(a, b lesson.Open) bool {
	return a.Branch == b.Branch && a.Target == b.Target && a.Base == b.Base && a.Tip == b.Tip && a.Todo == b.Todo &&
		slices.Equal(a.IDs, b.IDs) && slices.Equal(a.Applied, b.Applied)
}

// lessonsFollow looks at the open MR: the owner marked its todo done, or it is merged or gone on the remote. Then
// its lessons are settled, the todo is done, and the roles' checkout is brought up to it (or the owner gets the one
// command). While it is open, its todo tells how many new lessons wait.
func (a *app) lessonsFollow(c *crew.Crew, st lesson.RunState, waiting int, now time.Time) {
	open := st.Open

	ownerDone := false
	if ask, err := askStore(c).Get(open.Todo); err == nil && !ask.Open() {
		ownerDone = true
	}

	done, merged := false, false

	// The owner's tick on the todo ends it, but whether it was merged is the forge's to say: asked then too (every
	// few minutes while the forge cannot be reached, rather than filing a merged MR as closed).
	if ownerDone && now.Sub(st.Checked) >= lessonsRecheck || now.Sub(st.Checked) >= lessonsCheckEvery {
		repo := c.Lessons.Repo
		if repo == "" {
			repo, _ = lesson.FindRepo(c.Agents)
		}

		if repo == "" {
			done = ownerDone
		} else if d, m, err := lessonFinished(repo, "origin", open.Branch, open.Target, open.Base, open.Tip, open.Applied); err == nil {
			done, merged = d || ownerDone, m
		}

		st.Checked = now
	}

	var catchupCmd string

	if done && merged {
		repo := c.Lessons.Repo
		if repo == "" {
			repo, _ = lesson.FindRepo(c.Agents)
		}

		if ok, cmdLine := lesson.Catchup(repo, "origin", open.Target); !ok {
			catchupCmd = cmdLine
		}
	}

	// A beat has nobody to return an error to: what could not be saved is an event of the log and a note for the
	// dispatcher (lessonProblems), and what stopped the record altogether a line of the beat's output.
	err := a.withState(func(s *shift.Shift) error {
		cur, err := lesson.LoadState(lessonDir(c))
		if err != nil || cur.Open == nil || cur.Open.Branch != open.Branch {
			return err
		}

		// A run folded lessons into the MR while the remote was asked: the answer is about the tip and lessons read
		// before, and would settle the new ones, unmerged, as merged. Nothing is recorded; the next beat asks again.
		if done && !sameOpenMR(*cur.Open, *open) {
			s.Log("ticker", "lessons-recheck", "", "the MR moved while it was looked at: "+or(cur.Open.URL, cur.Open.Branch))

			return nil
		}

		cur.Checked = st.Checked

		var problems lessonProblems

		if !done {
			if waiting != cur.Open.Waiting {
				if ask, err := askStore(s.Crew).Get(cur.Open.Todo); err == nil && ask.Open() {
					ask.Text = withWaiting(ask.Text, waiting)
					ask.Updated = s.Now()

					// Said once, not at every beat: the count is remembered whether or not the todo took it.
					if err := askStore(s.Crew).Put(ask); err != nil {
						problems.add("todo "+ask.ID, err)
					}
				}

				cur.Open.Waiting = waiting
			}

			return shift.Partial(errors.Join(problems.report(s), lesson.SaveState(lessonDir(c), cur)))
		}

		store := lessonStore(s.Crew)

		for _, id := range cur.Open.IDs {
			l, err := store.Get(id)
			if err != nil {
				problems.add("lesson "+id, err)

				continue
			}

			if l.State != lesson.InMR {
				continue
			}

			l.State, l.Updated = lesson.Dropped, s.Now()
			if merged && l.Verdict == "applied" {
				l.State = lesson.Merged
			} else if !merged {
				l.Reason = "the MR was closed without a merge"
			}

			if err := store.Put(l); err != nil {
				problems.add("lesson "+id, err)
			}
		}

		what := "closed"
		if merged {
			what = "merged"
		}

		if ask, err := askStore(s.Crew).Get(cur.Open.Todo); err == nil && ask.Open() {
			if _, err := askStore(s.Crew).Close(ask.ID, asks.Done, "the MR was "+what, s.Now()); err != nil {
				problems.add("todo "+ask.ID, err)
			}
		}

		if catchupCmd != "" {
			_, err := askStore(s.Crew).Add(asks.Ask{Kind: asks.Check, Title: "Pull the merged lessons",
				Text: "The lessons MR is merged, but the checkout the roles read is ahead, dirty or on another branch, " +
					"so zmina left it alone. Bring it up with: " + catchupCmd, Role: "ticker", By: "ticker"}, s.Now())
			if err != nil {
				problems.add("the todo to pull the merged lessons", err)
			}
		}

		s.Log("ticker", "lessons-"+what, "", or(cur.Open.URL, cur.Open.Branch))
		cur.Open, cur.Catchup = nil, catchupCmd

		return shift.Partial(errors.Join(problems.report(s), lesson.SaveState(lessonDir(c), cur)))
	})
	if err != nil {
		a.printTick([]string{"lessons: " + strings.ReplaceAll(err.Error(), "\n", "; ")})
	}
}

// withWaiting rewrites the todo's last line about waiting lessons.
func withWaiting(text string, n int) string {
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && strings.HasSuffix(lines[len(lines)-1], "new lessons wait for this MR.") {
		lines = lines[:len(lines)-1]
	}

	if n > 0 {
		lines = append(lines, fmt.Sprintf("%d new lessons wait for this MR.", n))
	}

	return strings.Join(lines, "\n")
}

// spawnLessonRun starts `zmina lesson triage --scheduled` for the crew in a process of its own, its output in the
// lessons dir.
func (a *app) spawnLessonRun(c *crew.Crew) { a.spawnLessons(c, "triage") }

// spawnLessons starts `zmina lesson <sub> --scheduled` for the crew in a process of its own, its output in the lessons
// dir's run.log.
func (a *app) spawnLessons(c *crew.Crew, sub string) {
	exe, err := os.Executable()
	if err != nil {
		return
	}

	logf, err := os.OpenFile(filepath.Join(lessonDir(c), "run.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		if os.MkdirAll(lessonDir(c), 0o700) != nil {
			return
		}

		if logf, err = os.OpenFile(filepath.Join(lessonDir(c), "run.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err != nil {
			return
		}
	}

	defer func() { _ = logf.Close() }()

	cmd := exec.Command(exe, "--crew", c.Path, "lesson", sub, "--scheduled")
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	if err := cmd.Start(); err == nil {
		_ = cmd.Process.Release()
	}
}

// lessonsDoctor checks a crew with lessons on: its agentic-os found, a default branch, a push that would go (a dry
// run over the node's own credentials), claude on PATH, the last run. Each is a level and a line.
func lessonsDoctor(c *crew.Crew) [][2]string {
	if !c.Lessons.On {
		return nil
	}

	repo := c.Lessons.Repo
	if repo == "" {
		r, err := lesson.FindRepo(c.Agents)
		if err != nil {
			return [][2]string{{"fail", err.Error() + "; set lessons.repo or turn lessons off"}}
		}

		repo = r
	}

	branch := c.Lessons.Branch
	if branch == "" {
		branch = lesson.DefaultBranch(repo, "origin")
	}

	out := [][2]string{{"ok", fmt.Sprintf("on · %s, MRs into %s · %s, $%.0f a run, $%.0f a week", repo, branch,
		c.Lessons.RunModel(), c.Lessons.RunBudget(), c.Lessons.RunWeekBudget())}}

	if _, err := lesson.Git(repo, "push", "--dry-run", "--no-verify", "origin",
		"HEAD:refs/heads/"+lesson.BranchPrefix+"doctor-probe"); err != nil {
		out = append(out, [2]string{"fail", "a push to origin would not go: " + err.Error()})
	}

	if _, err := exec.LookPath("claude"); err != nil {
		out = append(out, [2]string{"fail", "claude is not on PATH: the sorting seat cannot run"})
	}

	if _, err := lessonDeny(c); err != nil {
		out = append(out, [2]string{"fail", err.Error()})
	}

	if ahead, err := lesson.Git(repo, "rev-list", "--count", "origin/"+branch+"..HEAD"); err == nil && ahead != "0" {
		out = append(out, [2]string{"warn", fmt.Sprintf("the checkout is %s commits ahead of origin/%s: the roles read "+
			"rules a lessons MR does not see, and a merged MR is not pulled in by itself", ahead, branch)})
	}

	if st, err := lesson.LoadState(lessonDir(c)); err == nil && st.LastError != "" {
		out = append(out, [2]string{"warn", "the last run failed: " + st.LastError})
	}

	return append(out, pruneDoctor(c)...)
}
