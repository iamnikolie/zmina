package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/turn"
	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/claim"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/review"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// MarksAsked is how many of what is only claimed a review task's text lists.
const MarksAsked = 12

// TaskWorld is what is so for a task's record: git in the task's repo for commits, the task's worktree for relative paths.
type TaskWorld struct {
	t        task.Task
	head     string
	headErr  error
	headRead bool
	// Lstat and Readlink look at one path without following a link at its end (os.Lstat, os.Readlink); a test counts the looks.
	Lstat    func(string) (fs.FileInfo, error)
	Readlink func(string) (string, error)
}

func NewTaskWorld(t task.Task) *TaskWorld {
	return &TaskWorld{t: t, Lstat: os.Lstat, Readlink: os.Readlink}
}

// repo is the repository to ask git in: the task's repo, else its worktree.
func (w *TaskWorld) repo() string {
	if w.t.Repo != "" {
		return w.t.Repo
	}

	return w.t.Worktree
}

func (w *TaskWorld) Commit(name string) (string, error) {
	repo := w.repo()
	if repo == "" {
		return "", errors.New("the task has no repo to look in")
	}

	return worktree.RevParse(repo, name)
}

func (w *TaskWorld) Where(id string) (string, bool, bool, error) {
	branch := w.t.Branch
	if branch == "" {
		return "", false, false, nil
	}

	if !w.headRead {
		w.headRead = true
		w.head, w.headErr = worktree.Branch(w.repo(), branch)

		if w.headErr == nil && w.head == "" {
			w.headErr = fmt.Errorf("the branch %s is gone", branch)
		}
	}

	if w.headErr != nil {
		return branch, false, false, w.headErr
	}

	on, err := worktree.IsAncestor(w.repo(), id, w.head)
	if err != nil || !on {
		return branch, false, false, err
	}

	before := false
	if worktree.IsSHA(w.t.Fork) {
		before, _ = worktree.IsAncestor(w.repo(), id, w.t.Fork)
	}

	return branch, true, before, nil
}

func (w *TaskWorld) Exists(p string) (bool, error) {
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return false, err
		}

		p = filepath.Join(home, rest)
	}

	if !filepath.IsAbs(p) {
		base := w.t.Worktree
		if base == "" {
			base = w.t.Repo
		}

		if base == "" {
			return false, errors.New("the task has no worktree to look in")
		}

		if ok, err := w.walk(base); err != nil || !ok {
			if err != nil && strings.Contains(err.Error(), GuardedWords) {
				return false, err
			}

			return false, fmt.Errorf("its worktree %s is gone", base)
		}

		p = filepath.Join(base, p)
	}

	return w.walk(p)
}

// walk says whether the absolute path p is there, one component at a time: each is checked against the guarded places before
// it is looked at (Lstat, never following it), and a symbolic link is read and its target walked in its place. So a link that
// points into a guarded place, at any component, is refused before anything there is touched.
func (w *TaskWorld) walk(p string) (bool, error) {
	for hops := 0; ; {
		p = filepath.Clean(p)
		if err := NotGuarded(p); err != nil {
			return false, err
		}

		at := string(filepath.Separator)
		rest := strings.Split(strings.TrimPrefix(p, at), string(filepath.Separator))
		relinked := false

		for i, part := range rest {
			if part == "" {
				continue
			}

			next := filepath.Join(at, part)
			if err := NotGuarded(next); err != nil {
				return false, err
			}

			fi, err := w.Lstat(next)

			switch {
			case errors.Is(err, fs.ErrNotExist):
				return false, nil
			case err != nil:
				return false, err
			}

			if fi.Mode()&fs.ModeSymlink == 0 {
				at = next
				continue
			}

			if hops++; hops > 40 {
				return false, fmt.Errorf("too many links in %s", p)
			}

			target, err := w.Readlink(next)
			if err != nil {
				return false, err
			}

			if !filepath.IsAbs(target) {
				target = filepath.Join(at, target)
			}

			p, relinked = filepath.Join(append([]string{target}, rest[i+1:]...)...), true

			break
		}

		if !relinked {
			return true, nil
		}
	}
}

// JudgeRecord marks what a record of the task says, as it is now.
func JudgeRecord(t task.Task, d record.Document) []claim.Mark {
	return claim.Judge(claim.Input{Values: d.Values, Order: SectionNames(d.Shape), Criteria: t.Criteria, Result: d.Kind == "result"},
		NewTaskWorld(t))
}

func SectionNames(shape crew.HandoffShape) []string {
	names := make([]string, 0, len(shape.Sections))
	for _, s := range shape.Sections {
		names = append(names, s.Name)
	}

	return names
}

// CheckOf is the done check the task was closed on, for claim.Overlay; nil when none ran.
func CheckOf(t task.Task) *claim.Check {
	if t.Closed == nil || t.Closed.Check == nil {
		return nil
	}

	c := t.Closed.Check

	// A check that found nothing to check exited 0 too, and backs nothing.
	return &claim.Check{Run: c.Run, Commit: c.Commit, Passed: c.Passed() && !c.Nothing(), Nothing: c.Nothing()}
}

// ReviewMarks is what a review task's text says of the author's result: zmina marks it now (git, the file system and the check
// the task was closed on) and lists what it did not see itself, so that the reviewer starts from it.
func ReviewMarks(stateDir string, of task.Task, crewCmd string) string {
	if of.Result == nil {
		return ""
	}

	d, err := record.Load(stateDir, "result", RecordTask(of, "result", of.Result.Revision), of.Result.Revision)
	if err != nil {
		return ""
	}

	marks := claim.Sorted(claim.Overlay(JudgeRecord(of, d), of.Criteria, CheckOf(of), true))
	if len(marks) == 0 {
		return "zmina found no fact in it to check (a commit, a path, a test run, a criterion): all of it is the author's word.\n"
	}

	var open []claim.Mark

	for _, m := range marks {
		if m.Open() {
			open = append(open, m)
		}
	}

	var b strings.Builder

	fmt.Fprintf(&b, "zmina's marks on that result (git, the file system and the task's done check, no model): %s.", claim.Tally(marks))

	if len(open) == 0 {
		b.WriteString(" Every fact of it zmina can check held; the rest of what it says is the author's word.\n")

		return b.String()
	}

	b.WriteString(" Start from what zmina did not see itself:\n")

	for i, m := range open {
		if i == MarksAsked {
			fmt.Fprintf(&b, "- … %d more: %s task show %s --full\n", len(open)-i, crewCmd, of.ID)
			break
		}

		fmt.Fprintf(&b, "- %s\n", txt.Clip(donecheck.Line(m.Line()), 240))
	}

	return b.String()
}

// ReviewAskedFor builds the text of the review of root in a round once the review has its id. The review before it is named when
// it rejected the work: this one is told to check its notes. cp, when set, is the review copy the review reads instead of the
// work's worktree (auto_review's plant). depth is the review's (auto_review's sample): a deep one asks for a deep check.
func ReviewAskedFor(s *shift.Shift, root task.Task, byID map[string]task.Task, round, rounds int, depth string, cp review.Copy) func(id string) string {
	prev, _ := review.Made(byID, root.ID, round-1)
	if prev.Review == nil || prev.Review.Verdict != task.VerdictReject {
		prev = task.Task{}
	}

	crewCmd, verify, held := review.Zmina(s), s.Crew.AutoReviewVerify(), review.HeldBeforeOf(byID, root.ID, round)

	return func(id string) string {
		return review.Asked(review.Text{ID: id, Of: root, Round: round, Rounds: rounds, Prev: prev, Crew: crewCmd, Verify: verify, Held: held,
			Marks: ReviewMarks(s.Crew.StateDir(), root, crewCmd), Copy: cp, Deep: depth == task.DepthDeep})
	}
}

// ContinueReview makes the task a parked review becomes a review again (later take): the same round of the same task, its text
// built afresh for the new task, and, once it is made, the closing of the task it is of names it (review.Link), so that the loop
// follows it and its verdict is acted on. It does so only while the task is waiting on that review and the seat is not the author's;
// any other is taken as the plain task it then is. It returns the task it is a review of. A review of a whole branch is taken up as
// the same review of the branch and returns no task.
func ContinueReview(s *shift.Shift, n *ledger.NewTask, it later.Item, role string) (task.Task, bool) {
	if it.From == "" {
		return task.Task{}, false
	}

	from, err := s.Tasks.Get(it.From)
	if err != nil || from.Review == nil {
		return task.Task{}, false
	}

	// A review of a branch is taken up as the same review, auto_review or not: of the head it was filed at, which its close
	// compares with the branch's. It is of no task: nothing follows it.
	if BranchReviewOf(from) {
		n.Review = &task.Review{Branch: from.Review.Branch, Head: from.Review.Head, Round: from.Review.Round}
		n.Title = from.Title

		if n.Repo == "" {
			n.Repo, n.Project = from.Repo, from.Project
		}

		return task.Task{}, false
	}

	rounds := s.Crew.AutoReviewRounds()
	if rounds == 0 {
		return task.Task{}, false
	}

	root, err := s.Tasks.Get(from.Review.Of)
	if err != nil || root.State != task.Done || root.Closed == nil || root.Closed.Review == nil || root.Closed.Review.Task != from.ID ||
		route.Base(role) == route.Base(root.Role) {
		return task.Task{}, false
	}

	all, err := s.Tasks.All()
	if err != nil {
		return task.Task{}, false
	}

	byID := make(map[string]task.Task, len(all))
	for _, t := range all {
		byID[t.ID] = t
	}

	// The review taken up again keeps the depth the sample gave it, and so its rounds.
	n.Review = &task.Review{Of: root.ID, Round: from.Review.Round, Depth: from.Review.Depth}
	n.Title = review.Title(root)
	n.AskedFor = ReviewAskedFor(s, root, byID, from.Review.Round, review.SampledRounds(byID, root, rounds), from.Review.Depth, review.Copy{})

	if n.Repo == "" {
		n.Repo, n.Project = from.Repo, from.Project
	}

	return root, true
}

// MacGuarded are the places macOS asks the owner's leave to read (TCC), under the home directory and absolute. A record that
// names a path there is marked unchecked, never looked at: every look by a zmina build (ad-hoc signed, so a grant does not
// outlive the next build) would ask the owner again, and the cockpit marks records over and over.
var MacGuarded = []string{"~/Documents", "~/Desktop", "~/Downloads", "~/Pictures", "~/Movies", "~/Music",
	"~/Library/Mobile Documents", "~/Library/CloudStorage", "/Volumes"}

// GuardedWords end the refusal of a guarded place.
const GuardedWords = "zmina does not look there"

// NotGuarded is nil unless p, cleaned, is in a place of macGuarded on macOS: then it says that zmina does not look there.
func NotGuarded(p string) error {
	if runtime.GOOS != "darwin" {
		return nil
	}

	home, _ := os.UserHomeDir()
	if where := GuardedPlace(p, home); where != "" {
		return fmt.Errorf("it is under %s, which macOS asks the owner's leave to read: %s", where, GuardedWords)
	}

	return nil
}

// GuardedPlace is the place of macGuarded that p is in, with home as ~, "" when it is in none. Letter case does not count: a
// macOS volume is case-insensitive as a rule, so ~/documents is ~/Documents there.
func GuardedPlace(p, home string) string {
	p = strings.ToLower(filepath.Clean(p))

	for _, g := range MacGuarded {
		dir := g
		if rest, ok := strings.CutPrefix(g, "~/"); ok {
			if home == "" {
				continue
			}

			dir = filepath.Join(home, rest)
		}

		dir = strings.ToLower(dir)
		if p == dir || strings.HasPrefix(p, dir+string(filepath.Separator)) {
			return g
		}
	}

	return ""
}

// PollClock is the time a command that waits tells and spends: the real one when nil, a fake in the tests.
type PollClock struct {
	NowFunc   func() time.Time
	SleepFunc func(time.Duration)
}

// Now is the clock's time.
func (c *PollClock) Now() time.Time {
	if c == nil || c.NowFunc == nil {
		return time.Now()
	}

	return c.NowFunc()
}

// Sleep waits d on the clock.
func (c *PollClock) Sleep(d time.Duration) {
	if c == nil || c.SleepFunc == nil {
		time.Sleep(d)

		return
	}

	c.SleepFunc(d)
}

// Wait waits d on the clock, or until ctx is done: the fake clock of a test spends no time, and answers ctx.Err() after.
func (c *PollClock) Wait(ctx context.Context, d time.Duration) error {
	if c != nil && c.SleepFunc != nil {
		c.SleepFunc(d)

		return ctx.Err()
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// CheckTurnSayEvery is how often closing a task says again that its check still waits for the machine's turn.
var CheckTurnSayEvery = 5 * time.Minute

// CheckTurn takes the machine's test turn for a check that asks for it (done_check turn: true) before the check runs, in
// order of arrival, for up to its wait; the check's own timeout starts after it. The turn is passed down to the check in
// ZMINA_TEST_TURN (l.Env), so a make test or make verify inside it does not wait for itself. A wait that runs out is an
// *ledger.EnvFault: the check did not run, and the task stays open. release gives the turn back; it is never nil.
//
// This zmina holds the turn for the whole check and the check gets no descriptor of it: a lock a check's child inherited
// would stay held by anything the check left running (a test's tmux server that outlived its test), and every later
// run would wait for it. A zmina killed while its check runs frees the turn, and the check runs on without it.
func (a *App) CheckTurn(ctx context.Context, l *ledger.Ledger, plan *ledger.CheckPlan, crewPath string) (release func(), err error) {
	release = func() {}

	if !plan.Spec.Turn {
		return release, nil
	}

	// A zmina run where the turn is held already (by whoever runs it) does not wait for itself.
	if held := os.Getenv(turn.EnvTurn); held != "" && turn.Held(held) {
		return release, nil
	}

	m, err := turn.FromEnv(os.Getenv)
	if err != nil {
		return release, fmt.Errorf("%s: %w", plan.Task.ID, err)
	}

	wait, start := plan.Spec.WaitLimit(), time.Now()

	var said time.Time

	who := turn.Who{Crew: crewPath, Task: plan.Task.ID, Dir: plan.Task.Worktree, Cmd: donecheck.Line(plan.Spec.Run)}

	t, err := m.Take(ctx, who, wait, func(st turn.Status) {
		if !said.IsZero() && time.Since(said) < CheckTurnSayEvery {
			return
		}

		fmt.Fprintf(a.Err, "zmina: %s: waiting for the machine's test turn, %d ahead, %s of %s: %s\n", plan.Task.ID, st.Ahead,
			donecheck.Span(time.Since(start).Round(time.Second)), donecheck.Span(wait), st)

		said = time.Now()
	})

	switch {
	case errors.Is(err, turn.ErrNoTurn):
		return release, l.NoTurn(plan, time.Since(start), err.Error())
	case ctx.Err() != nil:
		return release, fmt.Errorf("%s: %w: it was stopped while it waited for the machine's test turn, before it ran: the task "+
			"is not closed; run it again", plan.Task.ID, ledger.ErrCheckInterrupted)
	case err != nil:
		return release, fmt.Errorf("%s: the machine's test turn: %w", plan.Task.ID, err)
	}

	if !said.IsZero() {
		fmt.Fprintf(a.Err, "zmina: %s: got the machine's test turn after %s\n", plan.Task.ID,
			donecheck.Span(time.Since(start).Round(time.Second)))
	}

	env := l.Env
	if env == nil {
		env = os.Environ()
	}

	l.Env = turn.Env(env, t.Path)

	return func() { _ = t.Release() }, nil
}

// TaskChange is the flags of set, done and drop.
type TaskChange struct {
	Note, Role, On      string
	Title, Project, URL string
	// Refs and Unrefs are --ref and --unref: Refs added to the task, Refs taken from it (set only).
	Refs, Unrefs []string
	Budget       string
	// Class is --class: the task's class, - its default (set only).
	Class string
	// Handoff is the packet --handoff names: the hand-out the caller reports for.
	Handoff string
	Force   bool
	// Verdict is --verdict: what a review task is closed with (done only).
	Verdict string
	// NoReview is --no-review: the dispatcher closes a role's worktree task with no review (done only).
	NoReview bool
	// Findings is --findings read: the verifier's verdicts a verify task is closed with (done only).
	Findings []byte
	// Criteria is the values of --criteria; SetCriteria the list they make when the flag was given (set only).
	Criteria    []string
	SetCriteria *[]string
	// Check is the check --check gave, ClearCheck says --check - (set only).
	Check      *donecheck.Spec
	ClearCheck bool
}

func (o *TaskChange) Flags(c *cobra.Command, withRole bool) {
	HandoffFlag(c, &o.Handoff)
	c.Flags().StringVar(&o.Note, "note", "", "a note on the task")
	c.Flags().BoolVar(&o.Force, "force", false, "close it although its worktree has uncommitted changes, or (done) "+
		"it has criteria and no result, or (the owner and the dispatcher) its check was not run or failed: it is then "+
		"recorded as unchecked")

	if withRole {
		c.Flags().StringVar(&o.Role, "role", "", "hand the task to another role")
		c.Flags().StringVar(&o.Title, "title", "", "the work in one short plain sentence (- clears it)")
		c.Flags().StringVar(&o.Project, "project", "", "the project or product it is for (- clears it)")
		c.Flags().StringVar(&o.URL, "url", "", "the live thing to look at (- clears it)")
		c.Flags().StringArrayVar(&o.Refs, "ref", nil, "add the key of a thing the work is about, one word; repeatable (one "+
			"held already changes nothing)")
		c.Flags().StringArrayVar(&o.Unrefs, "unref", nil, "take a ref away; repeatable")
		c.Flags().StringVar(&o.Budget, "budget", "", "what the task may cost, API-equivalent dollars (- clears it)")
		c.Flags().StringVar(&o.Class, "class", "", "what the work is worth against its plan's pace: urgent, normal or "+
			"background (- its default)")
		c.Flags().StringArrayVar(&o.Criteria, "criteria", nil, "what must be true for the task to count as finished, "+
			"one line, the flag repeated for each; it replaces the list (an empty value alone clears it)")
		c.Flags().StringVar(&o.On, "on", "", "with waiting: a task ([[node/]crew/]T-n), a role or a person "+
			"(- the owner again); it stays off the owner's todo")
	}
}

// AfterDrop is what a drop does to the seat a task was handed to (shift.TaskDropped): its packet that still waits is taken out,
// a seat that has it is told once. was is the task before the change, t after it; any other change does nothing. What could
// not be told is a warning: the drop stands.
func (a *App) AfterDrop(s *shift.Shift, was, t task.Task) {
	told, err := s.TaskDropped(was, t)
	if err != nil {
		fmt.Fprintln(a.Err, "zmina: warning:", err)
	}

	if told != "" {
		fmt.Fprintf(a.Err, "zmina: %s is told %s is dropped, to stop work on it\n", told, t.ID)
	}
}

// TaskAnswer is what a closed task answers: the sections of its result that say something, each named and whole, else the note it
// was closed with; "" when it has neither. A result that does not read is err, and the note answers in its place.
func TaskAnswer(stateDir string, t task.Task) (answer string, err error) {
	if t.Result != nil && t.Result.Revision != "" {
		d, lerr := record.Load(stateDir, "result", RecordTask(t, "result", t.Result.Revision), t.Result.Revision)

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

// RecordShape is the shape a record is held to: the role's handoff shape without its lessons section. A shape names
// that section to ask the role for lessons; what it writes there is filed as lessons and leaves the record, so the
// record has no such section to carry, and a role with nothing learned may leave it out.
func RecordShape(shape crew.HandoffShape) crew.HandoffShape {
	out := crew.HandoffShape{Sections: make([]crew.Section, 0, len(shape.Sections))}

	for _, sec := range shape.Sections {
		if sec.Name != "lessons" {
			out.Sections = append(out.Sections, sec)
		}
	}

	return out
}

// TaskWaitSync is how long a wait on a task of another node (zmina task wait) leaves between two rounds of the mesh
// with that node (App.SyncNode); a variable so a test makes it short.
var TaskWaitSync = 15 * time.Second
