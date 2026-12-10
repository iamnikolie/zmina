package lesson

import (
	"cmp"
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

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/shift"
)

// Lessons of a crew: roles file the rules they learned; a daily triage (lessons: on in the crew file) sorts them into one
// draft merge request on the crew's agentic-os, which only the owner's merge applies. This file is the crew's side of it:
// filing a lesson, the start of a run under the state lock and its record, the beat's checks and doctor's. The command,
// the seat and the git work outside the lock stay in cmd.

const (
	// CheckEvery is how often an open lessons merge request is looked at on the remote.
	CheckEvery = time.Hour
	// Recheck is how often the forge is asked again about an MR the owner marked done while it cannot be reached.
	Recheck = 5 * time.Minute
	// RunStale is how long a run may hold the record before it is taken as gone.
	RunStale = time.Hour
)

// AddLessons scans and stores lessons. One that carries a secret or a customer's data is refused whole — the scan
// names the rule and the line, never the text — and nothing of it is kept. The rest are stored.
// AddLessons files lessons the scan lets through; the same rule the role filed already is that lesson again (again
// names it), not a new one.
func AddLessons(s *shift.Shift, items []Lesson, role, taskID string) (added []Lesson, again map[string]bool,
	err error,
) {
	deny, err := Deny(s.Crew)
	if err != nil {
		return nil, nil, err
	}

	var refused []string

	again = map[string]bool{}

	// What the role filed already, read once: the same rule again is the lesson it is, not a new one.
	all, _ := lessonStore(s.Crew).All()

	for i, l := range items {
		text := l.Rule + "\n" + l.Why + "\n" + l.InFile
		if f := Scan(text, deny); len(f) > 0 {
			refused = append(refused, fmt.Sprintf("item %d of the input refused: it carries %s (line %d)", i+1, f[0].Rule, f[0].Line))
			s.Log(role, "lesson-reject", taskID, f[0].Rule)

			continue
		}

		l.Role, l.Task = role, taskID

		if had, ok := Filed(all, role, l.Rule); ok {
			s.Log(role, "lesson-dup", taskID, had.ID+": "+had.Rule)
			added, again[had.ID] = append(added, had), true

			// The same mistake again while the rule zmina merged is on probation: it did not hold.
			if had.Relapsed || had.OnProbation(s.Now(), s.Crew.Lessons.ProbationD()) {
				l.ID = "filed again"
				if err := lessonRelapse(s, had.ID, l, "the same role filed the same rule"); err != nil {
					return added, again, err
				}
			}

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

// Deny is the crew's own words no lesson may carry (lessons.deny). A deny file named but unreadable is an
// error: lessons are refused rather than let through unchecked.
func Deny(c *crew.Crew) ([]string, error) {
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

// FromCheckpoint stores the lessons a checkpoint or result carries in a section named lessons, in the
// markdown format; empty, none or unknown means none. A bad section is said, the checkpoint is saved anyway.
func FromCheckpoint(s *shift.Shift, values map[string]string, role, taskID string) error {
	text := strings.TrimSpace(values["lessons"])
	switch strings.ToLower(text) {
	case "", "none", "unknown", "no", "-":
		return nil
	}

	items, err := ParseMarkdown(text)
	if err != nil {
		return fmt.Errorf("the lessons section: %w", err)
	}

	_, _, err = AddLessons(s, items, role, taskID)

	return err
}

// Line is what ls says of the lessons: how many wait, the open MR, the last run's trouble. Empty when the
// crew has none and lessons are off.
func Line(c *crew.Crew) string {
	items, _ := lessonStore(c).All()

	waiting := 0

	for _, l := range items {
		if l.State == New {
			waiting++
		}
	}

	st, _ := LoadState(lessonDir(c))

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

	if c.Lessons.On && c.Lessons.AutoMerge() && st.AutoHeld != "" {
		parts = append(parts, "auto merge held after a refused push: zmina lesson triage tries again")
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

// Repo is the crew's instruction repository: lessons.repo, else the git toplevel of its agents dir.
func Repo(c *crew.Crew) (string, error) {
	if c.Lessons.Repo != "" {
		return c.Lessons.Repo, nil
	}

	return FindRepo(c.Agents)
}

// Run is what the lock-held start of a run hands to the part that runs outside it.
type Run struct {
	Cfg     Config
	Lessons []Lesson
	Model   string
	Budget  float64
	Dir     string
	Crew    *crew.Crew
	// Catchup is the command that brings the roles' checkout up to what landed, when zmina could not.
	Catchup string
}

// Start decides under the lock whether a run goes, and marks it running.
func Start(s *shift.Shift, dry, scheduled bool) (Run, error) {
	c := s.Crew
	dir := lessonDir(c)

	if !c.Lessons.On && !dry {
		return Run{}, errors.New("lessons are off for this crew: lessons: on in its crew file turns the daily triage on")
	}

	st, err := LoadState(dir)
	if err != nil {
		return Run{}, err
	}

	if !st.Running.IsZero() && s.Now().Sub(st.Running) < RunStale {
		return Run{}, quiet(scheduled, "a lessons run is already going since "+st.Running.Local().Format(time.TimeOnly))
	}

	// The weekly prune pass works in the same repository: one at a time.
	if pst, _ := LoadPruneState(dir); !pst.Running.IsZero() && s.Now().Sub(pst.Running) < RunStale {
		return Run{}, quiet(scheduled, "a prune pass is going since "+pst.Running.Local().Format(time.TimeOnly))
	}

	// The open MR takes the new lessons, unless the owner marked its todo done: then it is closing, and they wait for the next.
	var onto *Open

	if st.Open != nil && !dry {
		if !OpenTodo(c, st.Open) {
			return Run{}, quiet(scheduled, "the lessons MR "+or(st.Open.URL, st.Open.Branch)+" is closing: new lessons wait for the next")
		}

		onto = st.Open
	}

	if st.Held != "" && scheduled {
		return Run{}, quiet(scheduled, "held after a refused push ("+st.Held+"): zmina lesson triage tries again")
	}

	items, err := lessonStore(c).All()
	if err != nil {
		return Run{}, err
	}

	var fresh []Lesson

	for _, l := range items {
		if l.State == New {
			fresh = append(fresh, l)
		}
	}

	if len(fresh) == 0 {
		return Run{}, quiet(scheduled, "no lessons wait")
	}

	repo, branch, err := RepoOf(c)
	if err != nil {
		return Run{}, err
	}

	// The week's runs stay within week_budget: this run may spend what is left of it, up to its own budget.
	spent := lessonsWeekSpend(c, s.Now())
	budget := min(c.Lessons.RunBudget(), c.Lessons.RunWeekBudget()-spent)

	if budget < 0.5 {
		s.Log("ticker", "triage-skipped", "", fmt.Sprintf("week budget spent: $%.2f of $%.2f", spent, c.Lessons.RunWeekBudget()))

		if scheduled {
			// The week is spent: the day's run is skipped once, not started again at every beat.
			st.LastRun = s.Now()
			if err := SaveState(dir, st); err != nil {
				return Run{}, err
			}
		}

		return Run{}, quiet(scheduled, fmt.Sprintf("this week's lessons budget is spent ($%.2f of $%.2f)", spent,
			c.Lessons.RunWeekBudget()))
	}

	deny, err := Deny(c)
	if err != nil {
		s.Log("ticker", "triage-failed", "", err.Error())

		return Run{}, err
	}

	// lessons.merge: auto lands what needs nothing of the owner; after a refused push only a run by hand tries again.
	auto := c.Lessons.AutoMerge() && (st.AutoHeld == "" || !scheduled)

	var landed, reverted, trial []Lesson

	for _, l := range items {
		switch {
		case l.State == Merged && l.Commit != "":
			landed = append(landed, l)

			if l.Relapsed || l.OnProbation(s.Now(), c.Lessons.ProbationD()) {
				trial = append(trial, l)
			}
		case l.State == Reverted:
			reverted = append(reverted, l)
		}
	}

	st.Running = s.Now()
	if err := SaveState(dir, st); err != nil {
		return Run{}, err
	}

	s.Log("ticker", "triage", "", fmt.Sprintf("%d lessons, %s on %s", len(fresh), c.Lessons.RunModel(), filepath.Base(repo)))

	return Run{
		Cfg: Config{Repo: repo, Branch: branch, Agents: c.Agents, Roles: c.Names(), Targets: Targets(c, repo),
			Work: filepath.Join(dir, "work"),
			Deny: deny, Budget: budget, Now: s.Now(), Onto: onto, Auto: auto, Landed: landed, Reverted: reverted,
			Probation: trial},
		Lessons: fresh, Model: c.Lessons.RunModel(), Budget: budget, Dir: dir, Crew: c,
	}, nil
}

// RepoOf is the crew's instruction repository and the branch its MRs go into: the lessons block's, else the git
// toplevel of the agents dir and its origin's default branch.
func RepoOf(c *crew.Crew) (repo, branch string, err error) {
	repo = c.Lessons.Repo
	if repo == "" {
		if repo, err = FindRepo(c.Agents); err != nil {
			return "", "", err
		}
	}

	branch = c.Lessons.Branch
	if branch == "" {
		branch = DefaultBranch(repo, "origin")
	}

	return repo, branch, nil
}

// Targets is the instruction file, relative to the repository, of each role that has no AGENT.md (or AGENTS.md) in
// the agents dir: the crew file's lessons.targets, else the repository's AGENTS.md, else its CLAUDE.md. A role with its own
// file is not in it.
func Targets(c *crew.Crew, repo string) map[string]string {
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

	evs, _ := (&events.Log{Path: c.Layout().Events()}).Read(events.Filter{Since: monday})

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

// Finish records a run under the lock: the lessons' states, the open MR, the owner's todo, the cost.
func Finish(s *shift.Shift, run Run, res Result, runErr error, dry bool) error {
	st, err := LoadState(run.Dir)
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

		// What landed before the MR's push failed is on the target all the same: it is recorded, and the owner told.
		if !dry {
			var problems Problems

			lessonsLanded(s, run, res, &st, &problems)

			if perr := problems.Report(s); perr != nil {
				return shift.Partial(errors.Join(perr, SaveState(run.Dir, st)))
			}
		}

		return SaveState(run.Dir, st)
	}

	if !dry && res.Pushed {
		st.Held = ""
	}

	if dry {
		return SaveState(run.Dir, st)
	}

	store := lessonStore(s.Crew)
	mr := or(res.MRURL, res.Branch)

	var (
		ids      []string
		problems Problems
	)

	// A lesson that cannot be read or written stays as it was: the run goes on (its MR is pushed, its state must be
	// recorded), and the failure is told when the record is made.
	mark := func(id string, state State, verdict, reason string) {
		l, err := store.Get(id)
		if err != nil {
			problems.Add("lesson "+id, err)

			return
		}

		l.State, l.Verdict, l.Reason, l.Updated = state, verdict, reason, s.Now()
		if state == InMR {
			l.MR = mr
		}

		if err := store.Put(l); err != nil {
			problems.Add("lesson "+id, err)
		}
	}

	var applied []string

	for _, ap := range res.Applied {
		mark(ap.ID, InMR, "applied", ap.File)
		ids = append(ids, ap.ID)
		applied = append(applied, ap.ID)
	}

	for _, d := range res.Dropped {
		mark(d.ID, Dropped, d.Verdict, d.Reason)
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

	for _, l := range run.Lessons {
		q := questionFor(res.Questions, l.ID)

		switch {
		case q == "":
		case !isFresh[q]:
			mark(l.ID, Dropped, "question", "asked before: "+q)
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
				mark(id, Dropped, "question", q)

				continue
			}

			mark(id, InMR, "question", q)
			riding = append(riding, id)
		}

		return riding
	}

	// askQuestions hands the questions to the dispatcher, not to the owner: they are hygiene, which never reaches him
	// by itself. The dispatcher answers what it can and puts to him, as an ask of its own, only what only he can answer.
	// It returns the lessons that ride with the MR; none when the note could not be queued.
	askQuestions := func(text string) []string {
		if _, err := s.Note("ticker", QuestionsNote(text), false); err != nil {
			problems.Add("the dispatcher's note with the questions", err)

			return nil
		}

		s.Log("ticker", "lessons-asked", "", "the dispatcher")

		return asked()
	}

	text := TodoText(res, run, 0)

	folded := res.Pushed && run.Cfg.Onto != nil && st.Open != nil && st.Open.Branch == res.Branch
	if res.Pushed && run.Cfg.Onto != nil && !folded {
		// The MR it was added to was settled meanwhile: the branch is pushed again, and has no MR.
		res.PushNote = "the MR these were added to was closed meanwhile: open a merge request from the branch by hand"
		text = TodoText(res, run, 0)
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
			ask.Text = WithWaiting(ask.Text, 0) + "\nAdded " + s.Now().In(s.Crew.Location()).Format("Mon 2 Jan") + ":" +
				lessonLines(res, run)
			ask.Updated = s.Now()

			if err := askStore(s.Crew).Put(ask); err != nil {
				problems.Add("todo "+ask.ID, err)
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
			problems.Add("the owner's todo for the MR", err)

			ask.ID = ""
		} else {
			ids = append(ids, asked()...)
		}

		st.Open = &Open{Branch: res.Branch, Target: run.Cfg.Branch, URL: res.MRURL, Base: res.Base, Tip: res.Tip,
			IDs: ids, Applied: applied, Todo: ask.ID, Opened: s.Now()}
		s.Log("ticker", "lessons-mr", "", strings.TrimSpace(or(res.MRURL, res.Branch)+" "+ask.ID))
		s.Log("ticker", "lessons-draft", "", DraftLine(res, run.Cfg.Remote))
	case len(res.Questions) > 0:
		askQuestions(text)
	}

	lessonsLanded(s, run, res, &st, &problems)

	if perr := problems.Report(s); perr != nil {
		st.LastError = perr.Error()

		// What was saved is kept (the notes, the event) and the command fails with what was not.
		return shift.Partial(errors.Join(perr, SaveState(run.Dir, st)))
	}

	return SaveState(run.Dir, st)
}

// LandedTitle is the title of the owner's look at what zmina merged itself.
const LandedTitle = "Lessons merged by zmina"

// lessonsLanded records what lessons.merge: auto did: the lessons that landed are merged, each with its commit; those
// a revert on the target took back are reverted; a refused push holds the next scheduled runs' landing unless the
// target only moved meanwhile. The owner gets one look: each lesson, its file and the command that takes it back.
func lessonsLanded(s *shift.Shift, run Run, res Result, st *RunState, problems *Problems) {
	store := lessonStore(s.Crew)

	put := func(id string, change func(*Lesson)) {
		l, err := store.Get(id)
		if err != nil {
			problems.Add("lesson "+id, err)

			return
		}

		change(&l)
		l.Updated = s.Now()

		if err := store.Put(l); err != nil {
			problems.Add("lesson "+id, err)
		}
	}

	for _, r := range res.Reverted {
		put(r.ID, func(l *Lesson) { l.State, l.Reason = Reverted, "reverted by "+shortSHA(r.Commit) })
		s.Log("ticker", "lesson-reverted", "", r.ID+" by "+shortSHA(r.Commit))
	}

	for _, r := range res.Relapses {
		again, err := store.Get(r.ID)
		if err != nil {
			problems.Add("lesson "+r.ID, err)

			continue
		}

		if err := lessonRelapse(s, r.Of, again, "the lessons run found it says the same"); err != nil {
			problems.Add("the relapse of "+r.Of, err)
		}
	}

	switch {
	case res.AutoPushed:
		st.AutoHeld = ""
	case res.AutoRefused != "":
		s.Log("ticker", "lessons-auto-refused", "", res.AutoRefused)

		if !res.AutoRace {
			st.AutoHeld = res.AutoRefused
			s.Log("ticker", "lessons-auto-held", "", "scheduled runs send every lesson to the draft MR until zmina lesson triage by hand lands one")
		}
	}

	if !res.AutoPushed || len(res.Merged) == 0 {
		return
	}

	for _, m := range res.Merged {
		put(m.ID, func(l *Lesson) {
			l.State, l.Verdict, l.Reason, l.Commit, l.MR, l.Landed = Merged, "applied", m.File, m.Commit, "", s.Now()
		})
	}

	st.Catchup = run.Catchup

	ask, err := askStore(s.Crew).Add(asks.Ask{Kind: asks.Check, Class: asks.Look, Title: LandedTitle,
		Text: lessonsLandedText(res, run), Role: "ticker", By: "ticker"}, s.Now())
	if err != nil {
		problems.Add("the owner's look at the merged lessons", err)
	}

	s.Log("ticker", "lessons-landed", "", strings.TrimSpace(fmt.Sprintf("%d onto %s at %s %s", len(res.Merged),
		run.Cfg.Branch, shortSHA(res.MergedTip), ask.ID)))
}

// lessonRelapse is a rule zmina landed that did not hold: the same mistake was filed again (again) while it was on
// probation. The rule is marked relapsed — never landed by zmina again — and the owner gets one look with both texts;
// a rule that relapsed before only adds an event.
func lessonRelapse(s *shift.Shift, of string, again Lesson, how string) error {
	store := lessonStore(s.Crew)

	orig, err := store.Get(of)
	if err != nil {
		return err
	}

	s.Log(or(again.Role, "ticker"), "lesson-relapse", again.Task, fmt.Sprintf("%s again as %s: %s", orig.ID, again.ID, how))

	if orig.Relapsed {
		return nil
	}

	orig.Relapsed, orig.Updated = true, s.Now()
	if err := store.Put(orig); err != nil {
		return err
	}

	_, err = askStore(s.Crew).Add(asks.Ask{Kind: asks.Check, Class: asks.Look, Title: "Lesson did not hold: " + orig.ID,
		Text: lessonRelapseText(s.Crew, orig, again, how), Role: "ticker", By: "ticker", Task: again.Task}, s.Now())

	return err
}

// lessonRelapseText is the owner's look at a rule that did not hold: both texts, and what he may do.
func lessonRelapseText(c *crew.Crew, orig, again Lesson, how string) string {
	from := func(l Lesson) string {
		return strings.TrimSuffix(strings.TrimPrefix(strings.Join([]string{l.Role, l.Task}, ", "), ", "), ", ")
	}

	return fmt.Sprintf("zmina merged %s itself on %s (commit %s, %s); within its probation (%s) the same mistake was filed "+
		"again (%s), so the rule did not hold. zmina will not merge it, or a lesson saying it again, by itself."+
		"\nMerged: %s Why: %s (from %s)\nAgain: %s Why: %s (from %s, %s)"+
		"\nKeep it, make the rule stronger in the file by hand, or take it back: zmina lesson revert %s",
		orig.ID, orig.Landed.In(c.Location()).Format("Mon 2 Jan"), shortSHA(orig.Commit), orig.Reason,
		c.Lessons.ProbationD(), how, orig.Rule, orig.Why, from(orig), again.Rule, again.Why, from(again), again.ID, orig.ID)
}

// lessonsLandedText is the owner's look at what landed: each lesson, its file, its commit and the command that takes
// it back, and the command for the roles' checkout when zmina could not bring it up.
func lessonsLandedText(res Result, run Run) string {
	var b strings.Builder

	fmt.Fprintf(&b, "zmina merged %d lessons onto %s of %s itself (lessons.merge: auto), one commit each: both readings "+
		"passed them, they widen nothing and no question names them. Look them over; to take one back, run its "+
		"command (it reverts that commit on %s, and the rule is not filed or merged again).", len(res.Merged),
		run.Cfg.Branch, filepath.Base(run.Cfg.Repo), run.Cfg.Branch)

	rule := map[string]string{}
	for _, l := range run.Lessons {
		rule[l.ID] = l.Rule
	}

	for _, m := range res.Merged {
		fmt.Fprintf(&b, "\n- %s -> %s: %s (commit %s). Revert: zmina lesson revert %s", m.ID, m.File, rule[m.ID],
			shortSHA(m.Commit), m.ID)
	}

	if run.Catchup != "" {
		b.WriteString("\nThe checkout the roles read is ahead, dirty or on another branch, so zmina left it alone. Bring it " +
			"up with: " + run.Catchup)
	}

	return b.String()
}

// QuestionsTitle is the title of the owner's todo with the lessons run's questions, as earlier builds made it;
// the beat moves such a todo to the dispatcher (staleLessonQuestions).
const QuestionsTitle = "Lessons: questions"

// QuestionsMoved is the answer of such a todo zmina closed because the questions are the dispatcher's now.
const QuestionsMoved = "lesson questions go to the dispatcher now, not to the owner; zmina moved it"

// QuestionsNote is the dispatcher's note with a lessons run's questions.
func QuestionsNote(text string) string {
	return QuestionsTitle + " (not put to the owner: answer what you can; what only he can answer, ask him with " +
		"zmina todo add). " + text
}

// Problems collects what a record of lessons could not read or write. Such a failure must not stop the record
// (the state of an MR that was pushed has to be saved all the same), and must not go unseen: Report makes it an event
// of the log and a note for the dispatcher, and an error for the caller.
type Problems struct{ errs []error }

// Add records a failure of what.
func (p *Problems) Add(what string, err error) {
	p.errs = append(p.errs, fmt.Errorf("%s: %w", what, err))
}

// Report logs and notes the problems, and returns them as one error; nil when there are none.
func (p *Problems) Report(s *shift.Shift) error {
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

// DraftLine says what the push left on the forge: the MR read back as a draft or not, or the pushed ref when
// nothing on this node could read the MR.
func DraftLine(res Result, remote string) string {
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

// TodoText is the owner's todo for a run: the MR, the lessons in it, what was dropped, the questions, and how
// many new lessons wait for it.
func TodoText(res Result, run Run, waiting int) string {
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
			"merges); mark this done if you close it instead.", kind, or(res.MRURL, res.Branch), filepath.Base(run.Cfg.Repo),
			len(res.Applied))

		if res.PushNote != "" {
			b.WriteString(" " + res.PushNote + ".")
		}
	} else if res.AutoPushed {
		fmt.Fprintf(&b, "The lessons run merged %d lessons itself (their look is on the owner's list) and has questions.",
			len(res.Merged))
	} else {
		b.WriteString("The lessons run committed nothing; it has questions for you.")
	}

	switch {
	case res.Pushed && res.AutoPushed:
		fmt.Fprintf(&b, " %d other lessons needed nothing of you and are merged already (%s).", len(res.Merged),
			LandedTitle)
	case res.AutoRefused != "" && len(res.Kept) > 0:
		fmt.Fprintf(&b, " lessons.merge: auto: the push onto %s was refused (%s); %d lessons that would have landed wait "+
			"for the next run.", run.Cfg.Branch, res.AutoRefused, len(res.Kept))
	case res.AutoRefused != "":
		fmt.Fprintf(&b, " lessons.merge: auto: the push onto %s was refused (%s); what would have landed is in this MR.",
			run.Cfg.Branch, res.AutoRefused)
	}

	b.WriteString(lessonLines(res, run))

	if waiting > 0 {
		fmt.Fprintf(&b, "\n%d new lessons wait for this MR.", waiting)
	}

	return b.String()
}

// lessonLines is a run's lessons for the owner's todo, a line each: what was committed and to which file, what was
// dropped and why, the questions.
func lessonLines(res Result, run Run) string {
	var b strings.Builder

	rule := map[string]string{}
	for _, l := range run.Lessons {
		rule[l.ID] = l.Rule
	}

	for _, ap := range res.Applied {
		fmt.Fprintf(&b, "\n- %s -> %s: %s", ap.ID, ap.File, rule[ap.ID])
	}

	for _, d := range res.Dropped {
		fmt.Fprintf(&b, "\n- %s dropped (%s): %s", d.ID, d.Verdict, d.Reason)
	}

	for _, g := range res.Gated {
		fmt.Fprintf(&b, "\n- not merged by zmina, %s", g)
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

// OpenTodo reports whether the open MR's todo still waits on the owner; an MR whose todo could not be written has none,
// and waits all the same.
func OpenTodo(c *crew.Crew, open *Open) bool {
	if open.Todo == "" {
		return true
	}

	ask, err := askStore(c).Get(open.Todo)

	return err == nil && ask.Open()
}

// Due reports whether the day's run should start: on, past its time today, not run today, lessons waiting,
// no run going. An MR that is open takes the run's commits (Config.Onto).
func Due(c *crew.Crew, st RunState, waiting int, now time.Time) bool {
	if !c.Lessons.On || waiting == 0 || st.Held != "" {
		return false
	}

	if !st.Running.IsZero() && now.Sub(st.Running) < RunStale {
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

// SameOpenMR reports whether two reads of the open MR are of the same commits and lessons.
func SameOpenMR(a, b Open) bool {
	return a.Branch == b.Branch && a.Target == b.Target && a.Base == b.Base && a.Tip == b.Tip && a.Todo == b.Todo &&
		slices.Equal(a.IDs, b.IDs) && slices.Equal(a.Applied, b.Applied)
}

// WithWaiting rewrites the todo's last line about waiting lessons.
func WithWaiting(text string, n int) string {
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && strings.HasSuffix(lines[len(lines)-1], "new lessons wait for this MR.") {
		lines = lines[:len(lines)-1]
	}

	if n > 0 {
		lines = append(lines, fmt.Sprintf("%d new lessons wait for this MR.", n))
	}

	return strings.Join(lines, "\n")
}

// Spawn starts `zmina lesson <sub> --scheduled` for the crew in a process of its own, its output in the lessons
// dir's run.log.
func Spawn(c *crew.Crew, sub string) {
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

// Doctor checks a crew with lessons on: its agentic-os found, a default branch, a push that would go (a dry
// run over the node's own credentials), claude on PATH, the last run. Each is a level and a line.
func Doctor(c *crew.Crew) [][2]string {
	if !c.Lessons.On {
		return nil
	}

	repo := c.Lessons.Repo
	if repo == "" {
		r, err := FindRepo(c.Agents)
		if err != nil {
			return [][2]string{{"fail", err.Error() + "; set lessons.repo or turn lessons off"}}
		}

		repo = r
	}

	branch := c.Lessons.Branch
	if branch == "" {
		branch = DefaultBranch(repo, "origin")
	}

	into := "MRs into " + branch
	if c.Lessons.AutoMerge() {
		into = "merged onto " + branch + " by zmina when they need nothing of the owner, the rest MRs"
	}

	out := [][2]string{{"ok", fmt.Sprintf("on · %s, %s · %s, $%.0f a run, $%.0f a week", repo, into,
		c.Lessons.RunModel(), c.Lessons.RunBudget(), c.Lessons.RunWeekBudget())}}

	if _, err := Git(repo, "push", "--dry-run", "--no-verify", "origin",
		"HEAD:refs/heads/"+BranchPrefix+"doctor-probe"); err != nil {
		out = append(out, [2]string{"fail", "a push to origin would not go: " + err.Error()})
	}

	if _, err := exec.LookPath("claude"); err != nil {
		out = append(out, [2]string{"fail", "claude is not on PATH: the sorting seat cannot run"})
	}

	if _, err := Deny(c); err != nil {
		out = append(out, [2]string{"fail", err.Error()})
	}

	if ahead, err := Git(repo, "rev-list", "--count", "origin/"+branch+"..HEAD"); err == nil && ahead != "0" {
		out = append(out, [2]string{"warn", fmt.Sprintf("the checkout is %s commits ahead of origin/%s: the roles read "+
			"rules a lessons MR does not see, and a merged MR is not pulled in by itself", ahead, branch)})
	}

	if st, err := LoadState(lessonDir(c)); err == nil && st.LastError != "" {
		out = append(out, [2]string{"warn", "the last run failed: " + st.LastError})
	}

	if st, err := LoadState(lessonDir(c)); err == nil && st.AutoHeld != "" && c.Lessons.AutoMerge() {
		out = append(out, [2]string{"warn", "lessons.merge: auto is held: the push onto " + branch + " was refused (" +
			st.AutoHeld + "); every lesson goes to the draft MR until zmina lesson triage by hand lands one"})
	}

	return append(out, PruneDoctor(c)...)
}

// lessonDir is where a crew keeps its lessons: items/, state.json and the run's work.
func lessonDir(c *crew.Crew) string { return filepath.Join(c.StateDir(), "lessons") }

func lessonStore(c *crew.Crew) *Store {
	return &Store{Dir: filepath.Join(lessonDir(c), "items")}
}

// askStore, or, quiet, shortSHA, clip and fileExists are the tiny helpers of package cmd that the code above calls,
// copied: cmd keeps its own, which other commands use.
func askStore(c *crew.Crew) *asks.Store {
	return &asks.Store{Dir: c.Layout().Asks(), Rename: c.Canonical}
}

func or(v, fallback string) string {
	if v == "" {
		return fallback
	}

	return v
}

// quiet is a reason a run does not go: an error by hand, nothing for the ticker.
func quiet(scheduled bool, why string) error {
	if scheduled {
		return nil
	}

	return errors.New(why)
}

func shortSHA(s string) string {
	if len(s) > 7 {
		return s[:7]
	}

	return s
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}

	return string(r[:n-1]) + "…"
}

func fileExists(path string) bool {
	_, err := os.Stat(path)

	return err == nil
}
