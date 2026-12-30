// Package ledger is what can be done with tasks: record one (with its own git worktree), change it, close it, and
// collect the worktrees of closed tasks. The rules live here, not in the command line: a task with a worktree is
// written before the worktree is made, so a failure leaves a record, never an orphan; a worktree with uncommitted
// work does not close; only merged work is collected.
package ledger

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// Trees is git: worktrees and branches.
type Trees interface {
	TopLevel(dir string) (string, error)
	ResolveBase(repo, base string) (string, error)
	Add(repo, path, branch, base string) error
	// Check is nil when path is a worktree of repo git finished making, on branch; worktree.ErrNotAWorktree when git does not
	// list path among repo's worktrees.
	Check(repo, path, branch string) error
	Dirty(t worktree.Tree) (string, error)
	// Head is the commit the worktree stands at; Ahead how many commits it has beyond its base.
	Head(t worktree.Tree) (string, error)
	Ahead(t worktree.Tree) (int, error)
	// Since is how many commits the worktree has since the commit from; Created the commit its branch was made at, ""
	// when git does not say.
	Since(t worktree.Tree, from string) (int, error)
	Created(t worktree.Tree) (string, error)
	Merged(t worktree.Tree) (bool, error)
	Remove(t worktree.Tree, force bool) error
	// Preserve keeps the work a forced Remove would lose (the commits the base lacks, the uncommitted changes) in git
	// under id, and says where; nothing to keep is the zero value.
	Preserve(t worktree.Tree, id string) (worktree.Preserved, error)
	// Repair re-points the linked worktrees of repo, which has moved, at it (git worktree repair); it says what git
	// said.
	Repair(ctx context.Context, repo string) (string, error)
}

// Git is Trees over the git command.
type Git struct{}

// TopLevel is worktree.TopLevel.
func (Git) TopLevel(dir string) (string, error) { return worktree.TopLevel(dir) }

// ResolveBase is worktree.ResolveBase.
func (Git) ResolveBase(repo, base string) (string, error) { return worktree.ResolveBase(repo, base) }

// Add is worktree.Add.
func (Git) Add(repo, path, branch, base string) error {
	_, err := worktree.Add(repo, path, branch, base)

	return err
}

// Check is worktree.Check.
func (Git) Check(repo, path, branch string) error { return worktree.Check(repo, path, branch) }

// Dirty is Tree.Dirty.
func (Git) Dirty(t worktree.Tree) (string, error) { return t.Dirty() }

// Head is Tree.Head.
func (Git) Head(t worktree.Tree) (string, error) { return t.Head() }

// Ahead is Tree.Ahead.
func (Git) Ahead(t worktree.Tree) (int, error) { return t.Ahead() }

// Since is Tree.Since.
func (Git) Since(t worktree.Tree, from string) (int, error) { return t.Since(from) }

// Created is Tree.Created.
func (Git) Created(t worktree.Tree) (string, error) { return t.Created() }

// Merged is Tree.Merged.
func (Git) Merged(t worktree.Tree) (bool, error) { return t.Merged() }

// Remove is Tree.Remove.
func (Git) Remove(t worktree.Tree, force bool) error { return t.Remove(force) }

// Preserve is Tree.Preserve.
func (Git) Preserve(t worktree.Tree, id string) (worktree.Preserved, error) { return t.Preserve(id) }

// Repair is worktree.Repair.
func (Git) Repair(ctx context.Context, repo string) (string, error) {
	return worktree.Repair(ctx, repo)
}

// Ledger is one crew's tasks.
type Ledger struct {
	// CheckExecution revalidates the saved task inputs at the commit point.
	CheckExecution func(task.Task) error
	Store          *task.Store
	Trees          Trees
	// Dir is the crew's directory: repos given by name are under it.
	Dir string
	// Worktrees is where task worktrees go.
	Worktrees string
	// Crew is the crew's name, put in branch names so two crews never pick the same branch; empty for the default
	// crew.
	Crew string
	// Node is the node the ledger is kept on when the crew file declares nodes:, put in branch names so two nodes that
	// push to one remote never pick the same branch for tasks of the same number; empty: not put in.
	Node string
	Now  func() time.Time
	// Log records an event (role, event, task id, detail); nil is quiet.
	Log func(role, event, id, detail string)
	// DoneCheck is the crew file's done_check: the check a task with a worktree and no check of its own is closed
	// on; nil: none.
	DoneCheck *donecheck.Spec
	// Dispatcher is the crew's dispatcher: with the owner, the only one that sets a task's check or closes a task
	// past it.
	Dispatcher string
	// Env is the environment a check runs with (secret-looking names are dropped from it); nil: this process's.
	Env []string
	// InCheck says this process was started by a check: it acts for no one, so it sets no task's check and forces past
	// none (donecheck.InCheckEnv).
	InCheck bool
	// Later is the parked list a sweep task is closed against (ErrUnswept); nil: a sweep closes like any task.
	Later *later.Store
	// AutoReview is the crew file's auto_review in rounds: a task a role closes as done is stamped as due a review, up to
	// this many times; 0: none, as before.
	AutoReview int
	// AutoReviewVerify is auto_review's verify: a reject's findings are verified before the author's task is reopened, and
	// the worktree is kept for that (reviewPending).
	AutoReviewVerify bool
	// ReviewRounds, when set, is the rounds a task's works allow it, out of AutoReview (work.ReviewRounds): 0 makes no review.
	ReviewRounds func(t task.Task, crew int) int
	// Lead is the lead a role works under (the crew file's lead:), empty for an ordinary role: only that lead or the owner's
	// hand files the worker's tasks (RefuseFiler), only whoever filed a worker's task or the owner closes it (refuseClose), and no review is
	// made of them (the lead is their reviewer). nil: no role has a lead.
	Lead func(role string) string
	// NoTask says why a seat can hold no task (crew.Crew.TakesNoTask: a runtime: pass role), empty when it can: a task is
	// not made for it, handed to it, or reopened at it, where it would wait unaccepted. nil: every seat takes tasks.
	NoTask func(role string) string
	// Hold runs fn under the crew's state lock. A collection (GCWith) holds no lock while git reads, minutes for many
	// worktrees: it takes the lock for one task at a time, while it reads the task's record again and removes its worktree
	// or writes its record, so no task is reopened while its worktree goes. nil: fn runs as it is.
	Hold func(fn func() error) error
}

// NewTask is what a new task is made of.
type NewTask struct {
	// Execution is inherited only when taking a parked, enrolled task.
	Execution, TakenFrom  string
	Role, Asked, Note, By string
	// Title, Project and URL say what the work is, what it is for and where to see it.
	Title, Project, URL string
	// Refs are the keys of the things the work is about (task.Task.Refs).
	Refs []string
	// Repo is a directory under the crew's dir or a path; Worktree gives the task its own worktree of it, from Base
	// (default: the repo's current branch).
	Repo     string
	Worktree bool
	Base     string
	// Budget is what the task may cost (see task.Task.Budget).
	Budget float64
	// Class is what the task is worth against its plan's pace (task.Task.Class); empty: its default.
	Class task.Class
	// Paced, when set, records the task waiting for its plan's pace (task.Task.Paced): waiting on task.PacedOn from its making
	// (Since, when zero), never handed until its class goes again.
	Paced *task.Paced
	// Route is what the crew file's routes said for the task, kept in its record; nil when the crew has none.
	Route *task.Route
	// Criteria is what must be true for the task to count as finished (task.Task.Criteria), one line each.
	Criteria []string
	// Check is the command closing the task as done runs (task.Task.Check); only the owner and the dispatcher set
	// one, and it needs a worktree.
	Check *donecheck.Spec
	// Sweep is the parked items the task asks a verdict on (task.Task.Sweep).
	Sweep []string
	// Scout is the scout that made the task (task.Task.Scout).
	Scout *task.Scout
	// Source is the item of a source the task is made of (task.Task.Source).
	Source *task.Source
	// Review makes the task a review of another (task.Task.Review).
	Review *task.Review
	// Verify makes the task a verify of a review's findings (task.Task.Verify).
	Verify *task.Verify
	// AfterMergeOf is the task whose check after merge failed and made this one (task.Task.AfterMergeOf).
	AfterMergeOf string
	// Works are the works the task is a step of (task.Task.Works).
	Works []string
	// AskedFor, when set, builds the asked text once the task has its id, and is written with it: for a text that names its own
	// task. Asked stands for it until then, and is what a task that sets none keeps.
	AskedFor func(id string) string
}

// New records a task. With a worktree, the task is written first — with the worktree's path, branch and base — and
// the worktree made after; if git fails, the task stays, dropped, with the error in its note.
func (l *Ledger) New(n NewTask) (task.Task, error) {
	if n.Worktree && n.Repo == "" {
		return task.Task{}, errors.New("a worktree needs a repo")
	}

	if n.Budget < 0 {
		return task.Task{}, errors.New("a budget is a positive number of dollars")
	}

	if n.Class != "" {
		if _, err := task.ParseClass(string(n.Class)); err != nil {
			return task.Task{}, err
		}
	}

	if err := l.refuseNoTaker(n.Role); err != nil {
		return task.Task{}, err
	}

	if err := l.RefuseFiler(n.Role, n.By); err != nil {
		return task.Task{}, err
	}

	criteria, err := task.CleanCriteria(n.Criteria)
	if err != nil {
		return task.Task{}, err
	}

	refs, err := task.CleanRefs(n.Refs)
	if err != nil {
		return task.Task{}, err
	}

	t := task.Task{Execution: n.Execution, TakenFrom: n.TakenFrom, Role: n.Role, Asked: n.Asked, Note: n.Note, By: n.By, Title: n.Title, Project: n.Project, URL: n.URL, Refs: refs,
		Budget: n.Budget, Class: n.Class, Route: n.Route, Criteria: criteria, Sweep: n.Sweep, Scout: n.Scout, Source: n.Source, Works: n.Works,
		Review: n.Review, Verify: n.Verify, AfterMergeOf: n.AfterMergeOf}

	if n.Paced != nil {
		p := *n.Paced
		if p.Since.IsZero() {
			p.Since = l.Now()
		}

		t.State, t.On, t.Paced = task.Waiting, task.PacedOn, &p
	}

	if len(criteria) > 0 {
		t.CriteriaBy = n.By
		if n.Scout != nil {
			t.CriteriaBy = "scout " + n.Scout.Watch
		}

		// The criteria are the crew file's; what the item itself wants stays in its quoted text.
		if n.Source != nil {
			t.CriteriaBy = acceptBy + n.Source.Plugin
		}
	}

	if n.Check != nil {
		if t.Check, err = l.cleanCheck(*n.Check, n.By, n.Worktree); err != nil {
			return task.Task{}, err
		}

		t.CheckBy = n.By
	}

	if n.Repo != "" {
		repo, err := l.repo(n.Repo)
		if err != nil {
			return task.Task{}, err
		}

		t.Repo = repo

		if n.Worktree {
			if t.Base, err = l.Trees.ResolveBase(repo, n.Base); err != nil {
				return task.Task{}, err
			}
		}
	}

	var fill func(*task.Task)
	if n.AskedFor != nil {
		fill = func(t *task.Task) { t.Asked = n.AskedFor(t.ID) }
	}

	t, err = l.Store.AddFunc(t, l.Now(), fill)
	if err != nil {
		return t, err
	}

	if n.Worktree {
		if t, err = l.AddWorktree(t); err != nil {
			return t, err
		}
	}

	l.log(t.Role, "task", t.ID, "new: "+t.Asked)

	if t.Paced != nil {
		l.log(t.Role, "task-paced", t.ID, t.Paced.Why)
	}

	return t, nil
}

// AddWorktree gives a recorded task with a repo and a base its own worktree and branch: the task is written first with the
// worktree's path and branch, and the worktree made after; if git fails, the task stays, dropped, with the error in its note.
// A task that recorded its worktree already and finds something at its path (a step cut short) takes it only when git says it is
// the finished worktree on the task's branch; an empty directory git does not list (git cut short before it began) is removed
// and the worktree made; anything else there is an error, and the task stays as it is, not dropped: what is there may be work.
func (l *Ledger) AddWorktree(t task.Task) (task.Task, error) {
	if t.Repo == "" {
		return t, errors.New("a worktree needs a repo")
	}

	path, branch := filepath.Join(l.Worktrees, filepath.Base(t.Repo)+"-"+t.ID), l.branch(t.ID)

	made := false

	if t.Worktree == path && !missing(path) {
		err := l.Trees.Check(t.Repo, path, branch)

		switch {
		case err == nil:
			made = true
		case errors.Is(err, worktree.ErrNotAWorktree) && emptyDir(path):
			if rerr := os.Remove(path); rerr != nil {
				return t, fmt.Errorf("%s: an empty directory at its worktree's path does not go: %w", t.ID, rerr)
			}
		default:
			return t, fmt.Errorf("%s: %s is there and not its finished worktree, left as it is: %w", t.ID, path, err)
		}
	}

	t.Worktree, t.Branch = path, branch

	if err := l.Store.Put(t); err != nil {
		return t, err
	}

	if !made {
		if err := l.Trees.Add(t.Repo, t.Worktree, t.Branch, t.Base); err != nil {
			t.TakenFrom = "" // no worktree was made, so a failed take releases its claim
			t.State, t.Note, t.Updated = task.Dropped, "worktree not made: "+err.Error(), l.Now()
			if perr := l.Store.Put(t); perr != nil {
				return t, errors.Join(err, perr)
			}

			l.log(t.Role, "task", t.ID, "dropped: worktree not made: "+err.Error())

			return t, fmt.Errorf("%s recorded as dropped, its worktree could not be made: %w", t.ID, err)
		}
	}

	// Where the worktree started: a check that wants a commit of the task's own tells a branch merged into its base
	// from one nothing was committed on by it. Not knowing it is no failure.
	if head, err := l.Trees.Head(tree(t)); err == nil && head != "" && t.Fork == "" {
		t.Fork = head

		if err := l.Store.Put(t); err != nil {
			return t, err
		}
	}

	return t, nil
}

// branch is zmina/t-14 for the default crew and zmina/<crew>-t-14 for a named one; with a node (a crew file that
// declares nodes:) zmina/<node>-t-14 and zmina/<node>-<crew>-t-14.
func (l *Ledger) branch(id string) string {
	name := strings.ToLower(id)

	if l.Crew != "" {
		name = l.Crew + "-" + name
	}

	if l.Node != "" {
		name = refSafe(l.Node) + "-" + name
	}

	return "zmina/" + name
}

// refSafe is a node's name as part of a git branch: a node's name may hold dots, and git refuses a name with two in a row, one at
// its end or one ending .lock, so runs of dots become one and the ends are trimmed (a.b stays, a..b is a.b, x.lock is x).
func refSafe(name string) string {
	for strings.Contains(name, "..") {
		name = strings.ReplaceAll(name, "..", ".")
	}

	name = strings.Trim(name, ".")
	name = strings.TrimSuffix(name, ".lock")

	return strings.Trim(name, ".")
}

// repo resolves a repo given by name (a directory under the crew's dir) or by path to its top level.
func (l *Ledger) repo(repo string) (string, error) {
	p := crew.ExpandHome(repo)
	if !filepath.IsAbs(p) {
		p = filepath.Join(l.Dir, p)
	}

	return l.Trees.TopLevel(p)
}

// RepoName checks a repo another node of the crew names for a task here: a directory under this crew's dir, by its name
// there (proj, or group/proj), never a path of its own (absolute, from ~, or out through ..).
func RepoName(name string) error {
	switch {
	case strings.TrimSpace(name) == "" || strings.ContainsFunc(name, unicode.IsControl):
		return fmt.Errorf("repo %q: not a name", name)
	case filepath.IsAbs(name) || strings.HasPrefix(name, "~") || strings.HasPrefix(name, "/"):
		return fmt.Errorf("repo %q: a repository of the crew there is named by its directory under the crew's dir, never by a path", name)
	case filepath.Clean(name) != name || slices.Contains(strings.Split(filepath.ToSlash(name), "/"), ".."):
		return fmt.Errorf("repo %q: a repository of the crew there is named by its directory under the crew's dir, plainly (no .., no ./)", name)
	}

	return nil
}

// CrewRepo resolves a repo another node of the crew names for a task here (RepoName) to its top level, which must be under
// the crew's dir too: a name never reaches a repository the crew file does not hold, through a link or a parent's .git.
func (l *Ledger) CrewRepo(name string) (string, error) {
	if err := RepoName(name); err != nil {
		return "", err
	}

	top, err := l.Trees.TopLevel(filepath.Join(l.Dir, name))
	if err != nil {
		return "", err
	}

	if !under(l.Dir, top) {
		return "", fmt.Errorf("repo %q: its repository %s is not under the crew's dir %s", name, top, l.Dir)
	}

	return top, nil
}

// under reports whether path is dir or under it, links resolved on both.
func under(dir, path string) bool {
	if d, err := filepath.EvalSymlinks(dir); err == nil {
		dir = d
	}

	if p, err := filepath.EvalSymlinks(path); err == nil {
		path = p
	}

	rel, err := filepath.Rel(dir, path)

	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// Change is what Set may change; empty fields stay.
type Change struct {
	State task.State
	// On is who a waiting task waits on, when not the owner ("-": the owner again). It goes with waiting.
	On   string
	Note string
	Role string
	// Title, Project and URL replace the task's; "-" clears one.
	Title, Project, URL string
	// Refs are added to the task's refs, Unrefs taken from them (task.Task.Refs); a ref it holds already, or one it does not
	// hold, changes nothing.
	Refs, Unrefs []string
	// Budget replaces the task's budget, in dollars; "-" or 0 clears it.
	Budget string
	// Class replaces the task's class (urgent, normal, background); "-" gives it back its default.
	Class string
	// Criteria replaces the task's criteria when not nil; an empty list clears them.
	Criteria *[]string
	// Check replaces the task's check; ClearCheck takes it away. Only the owner and the dispatcher (By) may.
	Check      *donecheck.Spec
	ClearCheck bool
	// Checked is the passed check a task with a check is closed as done on (PlanCheck, RunCheck).
	Checked *Checked
	// Force closes a task although its worktree has uncommitted changes, although it has criteria and no result, or
	// (the owner and the dispatcher) although its check was not run or did not pass.
	Force bool
	// By is who makes the change (a role, "hand"); a task it closes keeps it (Task.Closed).
	By string
	// Verdict is accept or reject: what a review task is closed as done with (see closeReview); a task that is no review takes none.
	Verdict string
	// Findings is the verifier's JSON verdicts on the findings of a verify task, what it is closed as done with (see
	// closeVerify); nil for any other close.
	Findings []byte
	// NoReview is --no-review: the dispatcher closes a role's worktree task as done with no review made of it (it was
	// reviewed already, or it is no code); without it the dispatcher's close of a role's task is reviewed as the role's.
	NoReview bool
	// Caller, when set, is held to the task's current hand-out: a change from a session that does not hold it is refused
	// as a late report (ErrLate) before anything is read or run. nil: the change is zmina's own, or is not made by a session.
	Caller *Caller
	// Far is the close its filer asked for from another node that this change applies: kept in the task (Task.FarCloses) in the
	// same write, as applied, so that a copy of the request taken again is known as taken. nil: none.
	Far *task.FarClose

	// unbound is what Current said of Caller, for the closing to keep.
	unbound bool
}

// ErrDirty is returned when a task would close over uncommitted work.
var ErrDirty = errors.New("uncommitted changes")

// ErrNoResult is returned when a task with criteria would be closed as done with no result saved.
var ErrNoResult = errors.New("has criteria and no saved result")

// ErrNoHandoff is the refusal of a step of a work closed as done with nothing handed over.
var ErrNoHandoff = errors.New("no handoff saved")

// ErrDropped is a dropped task closed as done or given a result: its work was called off, and only reopening it
// (task set open) lets it be reported as finished again.
var ErrDropped = errors.New("dropped")

// RefuseDropped refuses, with ErrDropped, what would report the work of t as finished while t is dropped: what says what
// is refused ("it is not closed as done"). The refusal names who dropped it, when and why, and how it goes on. Force does
// not pass it: a dropped task is reopened first.
func RefuseDropped(t task.Task, what string) error {
	if t.State != task.Dropped {
		return nil
	}

	at, by, why := t.Updated, "", ""
	if c := t.Closed; c != nil {
		by, why = c.By, c.Note
		if !c.At.IsZero() {
			at = c.At
		}
	}

	said := at.Local().Format("Jan 2 15:04")
	if by != "" {
		said = "by " + by + ", " + said
	}

	if why != "" {
		said += ": " + why
	}

	return fmt.Errorf("%s is %w (%s): %s, and no review is made of it; stop work on it. If it should go on, the owner "+
		"reopens it first: zmina task set %s open", t.ID, ErrDropped, said, what, t.ID)
}

// refuseOwnReopen refuses, with ErrDropped, the seat that was working a dropped task (any copy of its role) setting it active
// again: its work was called off over it, and the owner's hand, the dispatcher or whoever filed it reopens it.
func (l *Ledger) refuseOwnReopen(t task.Task, c Change) error {
	if t.State != task.Dropped || c.State == "" || !c.State.Active() || c.By == Hand || c.By == l.Dispatcher ||
		baseOf(c.By) != baseOf(t.Role) {
		return nil
	}

	who := l.Dispatcher
	if who == "" {
		who = "the dispatcher"
	}

	return fmt.Errorf("%s is %w: %s does not reopen a task it was working; the owner or %s does: zmina send %s \"<why %s "+
		"should go on>\"", t.ID, ErrDropped, c.By, who, who, t.ID)
}

// Set changes a task. Closing one (done, dropped) whose worktree has uncommitted changes is refused without Force;
// the worktree stays either way until GC. So is closing as done a task that has criteria and no saved result, and one
// that has a check and no passed run of it (see PlanCheck).
func (l *Ledger) Set(id string, c Change) (task.Task, error) {
	t, err := l.Store.Get(id)
	if err != nil {
		return t, err
	}

	if c.Caller != nil {
		st := l.Current(t, *c.Caller)
		if st.Late {
			return t, st.Err(t.ID)
		}

		c.unbound = st.Unbound
	}

	was := t.State
	before := t
	t, changes, err := l.apply(t, c, false)
	if err != nil {
		return t, err
	}

	if l.CheckExecution != nil && (was != task.Open && t.State == task.Open || was != task.Done && t.State == task.Done) {
		if err := l.CheckExecution(before); err != nil {
			return before, err
		}
	}
	if err := l.Store.Put(t); err != nil {
		return t, err
	}

	l.log(t.Role, "task", t.ID, strings.Join(changes, ", "))

	// A closed task made active again is said apart, with the state it had: a count of the shifts reads a task
	// reopened after done from it, which the task file no longer shows (its closure is cleared).
	if !was.Active() && t.State.Active() {
		l.log(t.Role, ReopenedEvent, t.ID, fmt.Sprintf("%s -> %s", was, t.State))
	}

	return t, nil
}

// ReopenedEvent is the event of a closed task made active again (Set): its detail is "<state it had> -> <state now>".
const ReopenedEvent = "task-reopened"

// ErrAlreadyDone is closing a done task as done with nothing else to say: nothing is written, logged or told.
var ErrAlreadyDone = errors.New("already done")

// ErrRefsAsAsked is a change of only the refs that finds them as asked already (every ref added held, every one taken away
// not held): nothing is written or logged, and the caller says so without failing, so a script may add a ref again.
var ErrRefsAsAsked = errors.New("refs as asked already")

// apply is what Set does to t before it writes it: t as it becomes, and what changed. A preflight does all of it but
// ask for the run of the check a close needs (PlanCheck uses one to refuse, before a check runs, what Set would refuse
// after it); it writes nothing either way. It is a run of steps, one for each group of fields a Change carries, in the
// order their checks are made; the first to refuse ends it, with t as the steps before it left it.
func (l *Ledger) apply(t task.Task, c Change, preflight bool) (task.Task, []string, error) {
	a := &applying{l: l, c: c, preflight: preflight, t: t, was: t, alreadyDone: t.State == task.Done && c.State == task.Done}

	if err := a.refuseEarly(); err != nil {
		return a.t, nil, err
	}

	if err := a.applyState(); err != nil {
		return a.t, nil, err
	}

	if err := a.applyOn(); err != nil {
		return a.t, nil, err
	}

	if err := a.applyRole(); err != nil {
		return a.t, nil, err
	}

	if err := a.refuseNoTaker(); err != nil {
		return a.t, nil, err
	}

	a.applyNote()
	a.applyLabels()

	if err := a.applyRefs(); err != nil {
		return a.t, nil, err
	}

	if err := a.applyBudget(); err != nil {
		return a.t, nil, err
	}

	if err := a.applyClass(); err != nil {
		return a.t, nil, err
	}

	if err := a.applyCriteria(); err != nil {
		return a.t, nil, err
	}

	if err := a.applyCheck(); err != nil {
		return a.t, nil, err
	}

	if err := a.refuseNoChange(); err != nil {
		return a.t, nil, err
	}

	a.applyStamps()

	if err := a.applyClosure(); err != nil {
		return a.t, nil, err
	}

	return a.t, a.changes, nil
}

// applying is one apply in progress: the task as it becomes, what changed so far, and what its steps hand each other.
type applying struct {
	l         *Ledger
	c         Change
	preflight bool

	// t is the task as the steps before left it; was is the task as it came; alreadyDone is a done task closed as done
	// again.
	t           task.Task
	was         task.Task
	alreadyDone bool
	changes     []string

	// checked, unchecked and verdicts are what closing as done found (applyState), for the closing to keep (applyClosure)
	// and for the verify task to be given (setState).
	checked   *donecheck.Result
	unchecked *task.Unchecked
	verdicts  []task.FindingVerdict
}

// refuseEarly is the refusals made before any field is read: a dropped task closed as done or opened again by its own
// seat, and a verdict or findings given to a change that does not close as done.
func (a *applying) refuseEarly() error {
	t, c := a.t, a.c

	// A dropped task is not closed as done, by anyone, Force or not: no check runs and no review is made for it.
	if c.State == task.Done {
		if err := RefuseDropped(t, "it is not closed as done"); err != nil {
			return err
		}
	}

	if err := a.l.refuseOwnReopen(t, c); err != nil {
		return err
	}

	if c.Verdict != "" && c.State != task.Done {
		return errors.New("a verdict goes with closing a review task as done")
	}

	if c.Findings != nil && c.State != task.Done {
		return errors.New("--findings goes with closing a verify task as done")
	}

	return nil
}

// applyState is the change of the state: what refuses a close, the checks a close as done runs, and the state itself.
func (a *applying) applyState() error {
	if a.c.State == "" {
		return nil
	}

	if err := a.refuseState(); err != nil {
		return err
	}

	if err := a.closeChecks(); err != nil {
		return err
	}

	a.setState()

	return nil
}

// refuseState is what refuses to close a task, or to open a closed one: the setter, a worktree with uncommitted changes,
// and a close as done with no result or no handoff.
func (a *applying) refuseState() error {
	t, c := a.t, a.c

	if err := a.l.refuseClose(t, c); err != nil {
		return err
	}

	if !c.State.Active() && t.Worktree != "" && !c.Force {
		if err := a.l.refuseDirty(t); err != nil {
			return err
		}
	}

	if c.State == task.Done && !c.Force {
		if err := refuseNoResult(t); err != nil {
			return err
		}

		if err := a.l.refuseNoHandoff(t, c); err != nil {
			return err
		}
	}

	return nil
}

// closeChecks is what a close as done runs or keeps: the check, the sweep, the review and the verification, with what
// each leaves for the closing; a task closed as done again keeps what its first close found, and runs nothing.
func (a *applying) closeChecks() error {
	var err error

	t, c := a.t, a.c

	switch {
	case a.alreadyDone && t.Closed != nil:
		// It closed once, on the check it had then: closing it again, to say more, runs nothing and keeps that.
		a.checked, a.unchecked = t.Closed.Check, t.Closed.Unchecked

		if err := sameVerdict(t, c); err != nil {
			return err
		}

		if c.Findings != nil {
			return fmt.Errorf("%s: %w: it was closed already", t.ID, ErrVerdict)
		}
	case c.State == task.Done && !a.alreadyDone:
		if a.checked, a.unchecked, err = a.l.closeCheck(t, c, a.preflight); err != nil {
			return err
		}

		// A sweep has no worktree to run a check in: its check is zmina later swept, asked here.
		var early *task.Unchecked

		if early, err = a.l.closeSweep(t, c); err != nil {
			return err
		}

		if a.unchecked == nil {
			a.unchecked = early
		}

		// A review task closes on a verdict, as a sweep on its items.
		if early, err = a.l.closeReview(t, c); err != nil {
			return err
		}

		if a.unchecked == nil {
			a.unchecked = early
		}

		// A verify task closes on a verdict for each finding.
		if a.verdicts, early, err = a.l.closeVerify(t, c); err != nil {
			return err
		}

		if a.unchecked == nil {
			a.unchecked = early
		}
	}

	return nil
}

// setState gives the task the state, with the verdicts a close as done was given, and says it in the changes.
func (a *applying) setState() {
	c := a.c

	if c.Verdict != "" && !a.alreadyDone {
		review := *a.t.Review
		review.Verdict = c.Verdict
		a.t.Review = &review
	}

	if a.verdicts != nil && !a.alreadyDone {
		v := *a.t.Verify
		v.Verdicts = a.verdicts
		a.t.Verify = &v
	}

	a.t.State = c.State

	// Done again says nothing new of the state: only what else the change carries is a change.
	if !a.alreadyDone {
		a.changes = append(a.changes, string(c.State))
	}

	if a.t.State != task.Waiting {
		a.t.On = ""
	}
}

// applyOn is the change of who a waiting task waits on, and the end of a wait for the pace that no longer holds.
func (a *applying) applyOn() error {
	c := a.c

	switch {
	case c.On == "":
		if c.State == task.Waiting {
			a.t.On = ""
		}
	case a.t.State != task.Waiting:
		return fmt.Errorf("%s: --on goes with waiting (it is %s)", a.t.ID, a.t.State)
	case c.On == "-":
		a.t.On = ""
		a.changes = append(a.changes, "on the owner")
	default:
		if err := a.l.checkWait(a.t.ID, c.On); err != nil {
			return err
		}
		a.t.On = c.On
		a.changes = append(a.changes, "on "+c.On)
	}

	// A task no longer waiting on the pace (opened, closed, or waiting on someone else) keeps no wait for it.
	if a.t.Paced != nil && !a.t.WaitsForPace() {
		a.t.Paced = nil
	}

	return nil
}

// applyRole is the change of the role the task is handed to.
func (a *applying) applyRole() error {
	c := a.c

	if c.Role != "" {
		// Handing a task to a worker of another role is filing work for it: only its lead, or the owner's hand. Moving it
		// between the copies of one role is not.
		if baseOf(a.t.Role) != baseOf(c.Role) {
			if err := a.l.RefuseFiler(c.Role, c.By); err != nil {
				return err
			}
		}

		a.t.Role = c.Role
		a.changes = append(a.changes, "role "+c.Role)
	}

	return nil
}

// refuseNoTaker refuses a change that leaves an active task with a seat that takes no task (NoTask) when the change put it
// there. An explicit role hands the task out even when the name is unchanged. An old task can still be noted, closed
// or handed on without handing it back to a seat that cannot accept it.
func (a *applying) refuseNoTaker() error {
	if !a.t.State.Active() || (a.c.Role == "" && a.was.State.Active()) {
		return nil
	}

	return a.l.refuseNoTaker(a.t.Role)
}

// ErrNoTaker is a task made for, handed to or reopened at a seat that takes no task (Ledger.NoTask).
var ErrNoTaker = errors.New("takes no task")

// noTakerError is ErrNoTaker said with its reason alone.
type noTakerError string

func (e noTakerError) Error() string { return string(e) }

func (noTakerError) Is(target error) bool { return target == ErrNoTaker }

// refuseNoTaker refuses a task for role when role takes no task (NoTask), saying why.
func (l *Ledger) refuseNoTaker(role string) error {
	if l.NoTask == nil {
		return nil
	}

	if why := l.NoTask(role); why != "" {
		return noTakerError(why)
	}

	return nil
}

// applyNote is the change of the note.
func (a *applying) applyNote() {
	c := a.c

	if c.Note != "" {
		a.t.Note = c.Note
		a.changes = append(a.changes, "note: "+c.Note)
	}
}

// applyLabels is the change of the title, the project and the URL, which a "-" clears.
func (a *applying) applyLabels() {
	c := a.c

	for _, f := range []struct {
		name, value string
		field       *string
	}{{"title", c.Title, &a.t.Title}, {"project", c.Project, &a.t.Project}, {"url", c.URL, &a.t.URL}} {
		switch f.value {
		case "":
		case "-":
			*f.field = ""
			a.changes = append(a.changes, f.name+" cleared")
		default:
			*f.field = f.value
			a.changes = append(a.changes, f.name+": "+f.value)
		}
	}
}

// applyRefs is the change of the refs: Refs added, then Unrefs taken away, each said; one already as asked changes nothing.
func (a *applying) applyRefs() error {
	c := a.c

	add, err := task.CleanRefs(c.Refs)
	if err != nil {
		return err
	}

	drop, err := task.CleanRefs(c.Unrefs)
	if err != nil {
		return err
	}

	for _, r := range add {
		if !slices.Contains(drop, r) && !slices.Contains(a.t.Refs, r) {
			a.t.Refs = append(slices.Clip(a.t.Refs), r)
			a.changes = append(a.changes, "ref: "+r)
		}
	}

	for _, r := range drop {
		if slices.Contains(add, r) {
			return fmt.Errorf("ref %q both added and taken away", r)
		}

		if i := slices.Index(a.t.Refs, r); i >= 0 {
			a.t.Refs = slices.Delete(slices.Clone(a.t.Refs), i, i+1)
			a.changes = append(a.changes, "ref removed: "+r)
		}
	}

	if len(a.t.Refs) == 0 {
		a.t.Refs = nil
	}

	return nil
}

// applyBudget is the change of the budget, in dollars; "-" or 0 clears it.
func (a *applying) applyBudget() error {
	c := a.c

	switch c.Budget {
	case "":
	case "-", "0":
		a.t.Budget = 0
		a.changes = append(a.changes, "budget cleared")
	default:
		v, err := strconv.ParseFloat(strings.TrimPrefix(c.Budget, "$"), 64)
		if err != nil || v < 0 {
			return fmt.Errorf("budget %q: a number of dollars, or - to clear it", c.Budget)
		}

		a.t.Budget = v
		a.changes = append(a.changes, fmt.Sprintf("budget $%g", v))
	}

	return nil
}

// applyClass is the change of the class; "-" gives the task its default back.
func (a *applying) applyClass() error {
	c := a.c

	switch c.Class {
	case "":
	case "-":
		if a.t.Class != "" {
			a.t.Class = ""
			a.changes = append(a.changes, "class "+string(a.t.ClassOf())+" (its default)")
		}
	default:
		class, err := task.ParseClass(c.Class)
		if err != nil {
			return err
		}

		if a.t.Class != class {
			a.t.Class = class
			a.changes = append(a.changes, "class "+string(class))
		}
	}

	return nil
}

// applyCriteria is the change of the criteria, and of who set them; an empty list clears them.
func (a *applying) applyCriteria() error {
	c := a.c

	if c.Criteria != nil {
		criteria, err := task.CleanCriteria(*c.Criteria)
		if err != nil {
			return err
		}

		a.t.Criteria, a.t.CriteriaBy = criteria, c.By

		if len(criteria) == 0 {
			a.t.CriteriaBy = ""
			a.changes = append(a.changes, "criteria cleared")
		} else {
			a.changes = append(a.changes, fmt.Sprintf("criteria: %d", len(criteria)))
		}
	}

	return nil
}

// applyCheck is the change of the task's check (setCheck), and what it said.
func (a *applying) applyCheck() error {
	said, err := a.l.setCheck(&a.t, a.c)
	if err != nil {
		return err
	}

	if said != "" {
		a.changes = append(a.changes, said)
	}

	return nil
}

// refuseNoChange refuses a change that changed nothing: closing a done task again with nothing else to say, or no field
// given at all.
func (a *applying) refuseNoChange() error {
	if len(a.changes) == 0 && a.alreadyDone {
		return ErrAlreadyDone
	}

	if len(a.changes) == 0 && (len(a.c.Refs) > 0 || len(a.c.Unrefs) > 0) {
		return ErrRefsAsAsked
	}

	if len(a.changes) == 0 {
		return errors.New("nothing to change: give a state, --note, --role, --title, --project, --url, --ref, --unref, " +
			"--budget, --criteria or --check")
	}

	return nil
}

// applyStamps is what a change that changed something leaves on the task: when it was updated, when it came to its
// state, the far close it applied, and its checkpoint kept current.
func (a *applying) applyStamps() {
	c := a.c

	a.t.Updated = a.l.Now()

	if a.t.State != a.was.State {
		a.t.StateAt = a.t.Updated
	}

	if c.Far != nil {
		far := *c.Far
		far.At, far.Outcome, far.Why = a.t.Updated, task.FarApplied, ""
		a.t.KeepFarClose(far)
	}

	if keepsCheckpoint(a.was, a.t, c) {
		a.t.CheckpointTaskUpdated = a.t.Updated
	}
}

// applyClosure is what the new state does to the task's closure: a task made active has none, and one closed by a hand
// is given one (recordClosure).
func (a *applying) applyClosure() error {
	c := a.c

	switch {
	case c.State == "":
	case c.State.Active():
		a.t.Closed = nil

		// A task reopened gets work of its own again: where its earlier work landed says nothing of that, and is looked for anew.
		if !a.was.State.Active() {
			a.t.Reached = nil
		}
	default:
		// A fault of the environment the check met is no part of a closed task, whoever closed it, or none is said to have.
		a.t.CheckEnv, a.t.CheckEnvTold = nil, nil

		if c.By != "" {
			if err := a.recordClosure(); err != nil {
				return err
			}
		}
	}

	return nil
}

// recordClosure writes the closure of a task closed by c.By: what it was closed on, who set the check that ran, and the
// review the close is due.
func (a *applying) recordClosure() error {
	var err error

	c := a.c
	was := a.t.Closed
	a.t.Closed = &task.Closure{By: c.By, At: a.t.Updated, State: c.State, Note: c.Note, Check: a.checked, Unchecked: a.unchecked,
		Unbound: c.unbound}
	if a.t.Delivery != nil {
		a.t.Closed.Gen = a.t.Delivery.Gen
	}

	// Who set the check that ran is kept with its run: the task's own setter may be changed after the close. Closing it again
	// runs nothing, and keeps who set the check the first close ran and the role it judged, as that close kept them.
	switch {
	case a.alreadyDone && was != nil:
		a.t.Closed.CheckBy, a.t.Closed.CheckRole = was.CheckBy, was.CheckRole
	case a.checked != nil && a.checked.Source == donecheck.FromTask:
		a.t.Closed.CheckBy, a.t.Closed.CheckRole = a.t.CheckBy, a.t.Role
	}

	switch {
	case a.alreadyDone && was != nil && (c.By == Hand || c.By == a.l.Dispatcher):
		// The owner or the dispatcher closing it again, to say more, takes the loop into their hands: the review it is
		// due is dropped, and nothing waits on one.
		if was.Review != nil {
			a.changes = append(a.changes, "review ended")
		}
	case a.alreadyDone && was != nil:
		// A role closing it again, to say more, keeps the review it is due.
		a.t.Closed.Review = was.Review
	case c.State == task.Done && !a.alreadyDone && !a.preflight:
		if a.t.Closed.Review, err = a.l.reviewDue(a.t, c); err != nil {
			return err
		}
	}

	return nil
}

// keepsCheckpoint reports whether a change leaves the task's checkpoint current (task.Task.CheckpointTaskUpdated moves on
// with Updated): one that was current right before it, and a change of only the task's note and its state between open
// and waiting (who it waits on with it), made by the role that holds the task. That role writes its checkpoint and then
// says where it stands; the note it just wrote is still the one a restart starts it from. Any other change voids it as
// before: another role's, the dispatcher's, the owner's hand, a new role, title, criteria or check.
func keepsCheckpoint(was, now task.Task, c Change) bool {
	if was.Checkpoint == nil || was.HandoffIncomplete || !ownRole(was, c.By) {
		return false
	}

	// Only the state, its --on and the note may change; who writes is not a change. Anything else, a field added to
	// Change later included, voids the checkpoint.
	rest := c
	rest.State, rest.On, rest.Note, rest.By, rest.Caller, rest.unbound = "", "", "", "", nil, false
	// The refs say what the work is about, not where it stands: a change of them keeps the checkpoint as a note does.
	rest.Refs, rest.Unrefs = nil, nil

	if !reflect.DeepEqual(rest, Change{}) {
		return false
	}

	if c.State != "" && c.State != task.Open && c.State != task.Waiting || now.State != task.Open && now.State != task.Waiting {
		return false
	}

	if !was.CheckpointTaskUpdated.IsZero() {
		return was.CheckpointTaskUpdated.Equal(was.Updated)
	}

	// A checkpoint saved before its time was kept with it: current when no change came after it.
	return !was.Checkpoint.At.Before(was.Updated)
}

// ownRole reports whether by is the role that holds the task: its role, or the copy of it (dev#2) its packet went to.
func ownRole(t task.Task, by string) bool {
	if by == "" || by == Hand {
		return false
	}

	if by == t.Role {
		return true
	}

	base, _, copied := strings.Cut(by, "#")

	return copied && base == t.Role && t.Delivery != nil && t.Delivery.Role == by
}

// refuseNoResult is the error that says t has criteria and no saved result, nil when it is fine to close as done.
func refuseNoResult(t task.Task) error {
	if len(t.Criteria) == 0 || t.Result != nil {
		return nil
	}

	return fmt.Errorf("%s: %w: save one with zmina task result %s --file <json> (--force closes it anyway)",
		t.ID, ErrNoResult, t.ID)
}

// refuseNoHandoff is the error that says a step of a work is closed as done by its role with nothing handed over, nil
// when it may close: a step of a work closes with its handoff (what was done, what was checked, what is left, where the
// result is: the task's result), so the work's page says what happened. The owner's hand, the dispatcher and zmina close
// without one; a review closes with its verdict and a verify with its findings, which say it.
func (l *Ledger) refuseNoHandoff(t task.Task, c Change) error {
	// A verdict or findings on a task that takes none is refused for that, further on.
	if len(t.Works) == 0 || t.Result != nil || t.Review != nil || t.Verify != nil || c.Verdict != "" || c.Findings != nil {
		return nil
	}

	by := c.By

	if by == "" || by == Hand || by == l.Dispatcher || by == "zmina" || by == "ticker" || by == "schedule" {
		return nil
	}

	return fmt.Errorf("%s: %w: it is a step of %s, and a step closes with its handoff (what was done, what was checked, what "+
		"is left, where the result is): zmina task result %s --file <json>, or task done %s --result <json> (--force closes it anyway)",
		t.ID, ErrNoHandoff, strings.Join(t.Works, ", "), t.ID, t.ID)
}

// refuseDirty is the error that says t's worktree has uncommitted changes, nil when it has none.
func (l *Ledger) refuseDirty(t task.Task) error {
	dirty, err := l.Trees.Dirty(tree(t))
	if err != nil {
		return err
	}

	if dirty != "" {
		return fmt.Errorf("%s: %w in %s:\n%s\ncommit them, or --force closes it anyway (the worktree "+
			"stays until 'zmina task gc')", t.ID, ErrDirty, t.Worktree, dirty)
	}

	return nil
}

// Collected is what GC did with one closed task's worktree.
type Collected struct {
	ID string
	// Removed is set when the worktree and branch went (or would, on a dry run); Kept says why not.
	Removed bool
	Kept    string
	// Why is the kind of Kept a count goes by (KeptDirty, KeptUnmerged, KeptBaseGone); empty for any other, a git that failed among them,
	// whose words Kept has.
	Why    KeptWhy
	Detail string
	// Preserved is where the work the removal would have lost was kept first (GCOptions.Force); Repo is the repository it
	// is kept in, Path the worktree's directory, for the words that say how to restore it. WouldPreserve is set on a dry
	// run of a forced removal: the work, if there is any, is kept first.
	Preserved     worktree.Preserved
	Repo, Path    string
	WouldPreserve bool
	// RepoGone is the repository path the task records when nothing is there any more (moved, or deleted); Kept
	// says so. Git cannot judge such a task's work, so it stays; GroupMissing makes one line of every repository.
	RepoGone string
	// NoTree is set with RepoGone when the worktree directory is gone too: nothing is left on disk.
	NoTree bool
	// Dropped is set when the task's worktree record was dropped (or would be, on a dry run): see
	// GCOptions.DropGone.
	Dropped bool
}

// KeptWhy is the kind of reason a collection kept a task's worktree.
type KeptWhy string

const (
	// KeptDirty is a worktree with uncommitted changes.
	KeptDirty KeptWhy = "uncommitted changes"
	// KeptUnmerged is a branch not merged into its base.
	KeptUnmerged KeptWhy = "not merged"
	// KeptBaseGone is a branch whose base no longer exists (a stack's lower branch, merged and swept) and that is in none of
	// the repository's main lines: nothing can say its work is merged, so it stays for a hand to judge.
	KeptBaseGone KeptWhy = "base gone"
)

// GCOptions is what a collection may do.
type GCOptions struct {
	// DryRun says what would be done and does none of it.
	DryRun bool
	// Force also removes a dropped task's unmerged branch and changes; what it would lose is kept in git first (see
	// worktree.Tree.Preserve), and a removal whose work cannot be kept is refused unless NoPreserve is set.
	Force bool
	// NoPreserve removes a forced task's work without keeping it: for work that is not wanted, or cannot be kept.
	NoPreserve bool
	// DropGone drops the worktree record (the task's worktree, branch and base) of a done or dropped task whose
	// repository and worktree directory are both gone: nothing is left to lose. A directory that still exists is
	// never touched, and the record of a task whose directory exists stays whatever its repository.
	DropGone bool
}

// GC removes the worktrees and branches of closed tasks once that loses nothing: the worktree is clean and the
// branch merged into its base. force also removes a dropped task's unmerged branch and changes. Tasks with nothing
// left are not reported.
func (l *Ledger) GC(dryRun, force bool) ([]Collected, error) {
	return l.GCWith(context.Background(), GCOptions{DryRun: dryRun, Force: force})
}

// GCContext is GC that ctx ends (a signal to the daily sweep's pass). Once ctx is done no task is begun and no removal
// started, a git call that only reads is ended, and what was collected so far comes back with ctx's error. A removal
// already under way is let finish (see worktree.Tree.Ctx). A ctx that can end also bounds each git call that only reads
// by worktree.Timeout even when a process git started holds its pipes, so one hung call costs its task, not the pass.
func (l *Ledger) GCContext(ctx context.Context, dryRun, force bool) ([]Collected, error) {
	return l.GCWith(ctx, GCOptions{DryRun: dryRun, Force: force})
}

// GCWith is GCContext with the options of a collection.
func (l *Ledger) GCWith(ctx context.Context, o GCOptions) ([]Collected, error) {
	all, err := l.Store.All()
	if err != nil {
		return nil, err
	}

	// What a task whose review is due waits on is looked up by id; with auto_review off nothing is.
	var byID map[string]task.Task

	if l.AutoReview > 0 {
		byID = make(map[string]task.Task, len(all))
		for _, t := range all {
			byID[t.ID] = t
		}
	}

	var out []Collected

	for _, t := range all {
		if err := ctx.Err(); err != nil {
			return out, err
		}

		if t.State.Active() || t.Branch == "" || l.reviewPending(t, byID) || afterMergeUnseen(t) {
			continue
		}

		each := o
		each.Force = o.Force && t.State == task.Dropped

		if c, ok := l.collect(ctx, t, each); ok {
			out = append(out, c)
		}
	}

	return out, nil
}

// afterMergeUnseen reports whether t has a check after merge that has not yet seen the merge it waits for: its branch is how the
// ticker finds the merge, so a collection leaves it until then. A dropped task's check never runs.
func afterMergeUnseen(t task.Task) bool {
	return t.State != task.Dropped && t.AfterMerge.Pending() && t.AfterMerge.Merged.IsZero()
}

// collect reports what became of one closed task's worktree. A task the deadline cut short is not reported (false):
// what git said before it was cut says nothing of the task.
func (l *Ledger) collect(ctx context.Context, t task.Task, o GCOptions) (Collected, bool) {
	dryRun, force := o.DryRun, o.Force
	tr := treeCtx(ctx, t)
	c := Collected{ID: t.ID, Detail: t.Worktree + " and branch " + t.Branch}

	kept := func(err error) (Collected, bool) {
		if ctx.Err() != nil {
			return c, false
		}

		c.Kept = err.Error()

		return c, true
	}

	// A repository that is not where the task records it (moved, deleted) is no git error per task: the answer is
	// the same for all of its tasks, and git would only say it cannot change to the directory.
	if t.Repo != "" && missing(t.Repo) {
		return l.collectMissingRepo(ctx, t, c, o)
	}

	// A base that is gone and a branch in no main line: not a failure of git, a branch no one can judge merged. It is kept (or,
	// with force, removed after its work is kept) as one that is not merged.
	var baseGone *worktree.BaseGoneError

	merged, err := l.Trees.Merged(tr)
	if errors.As(err, &baseGone) {
		merged, err = false, nil
	}

	if err != nil {
		return kept(err)
	}

	_, statErr := os.Stat(t.Worktree)
	gone := errors.Is(statErr, os.ErrNotExist)

	if gone && merged {
		// The worktree is gone and the branch merged or gone: at most a merged branch is left.
		if !dryRun {
			if ctx.Err() != nil {
				return c, false
			}

			err := l.hold(func() error {
				if !l.unchanged(t) {
					return errChanged
				}

				return l.Trees.Remove(tr, false)
			})

			switch {
			case errors.Is(err, errChanged):
				return c, false
			case err != nil:
				c.Kept = err.Error()

				return c, true
			}
		}

		return c, false
	}

	dirty, err := l.Trees.Dirty(tr)
	if err != nil {
		return kept(err)
	}

	switch {
	case dirty != "" && !force:
		c.Kept, c.Why = "uncommitted changes in "+t.Worktree, KeptDirty
	case !merged && !force && baseGone != nil:
		c.Kept, c.Why = baseGone.Error(), KeptBaseGone
	case !merged && !force:
		c.Kept, c.Why = fmt.Sprintf("branch %s is not merged into %s", t.Branch, t.Base), KeptUnmerged
	case dryRun:
		c.Removed = true
		c.WouldPreserve = force && !o.NoPreserve
	case ctx.Err() != nil:
		return c, false
	default:
		// The record is read again and the work removed under the lock, for this task alone: a task reopened or given another
		// worktree since it was judged keeps it, and one cannot be reopened while its worktree goes.
		reported := true

		err := l.hold(func() error {
			if !l.unchanged(t) {
				return errChanged
			}

			reported = l.remove(ctx, t, tr, &c, force, force && !o.NoPreserve)

			return nil
		})
		if !reported {
			return c, false
		}

		if err != nil {
			c.Kept = err.Error()
		}
	}

	return c, true
}

// remove removes one closed task's worktree and branch (force: also what is not merged or committed) and says so in c.
// A forced removal throws away what is not merged and not committed: with preserve it is kept in git first, and a removal
// whose work could not be kept does not happen. It reports false when the deadline cut it short: what git said then says
// nothing of the task.
func (l *Ledger) remove(ctx context.Context, t task.Task, tr worktree.Tree, c *Collected, force, preserve bool) bool {
	if preserve {
		saved, err := l.Trees.Preserve(tr, strings.ToLower(t.ID))
		if err != nil {
			if ctx.Err() != nil {
				return false
			}

			c.Kept = fmt.Sprintf("its work could not be kept first (%v), so nothing was removed; --no-preserve removes it anyway",
				err)

			return true
		}

		c.Preserved, c.Repo, c.Path = saved, t.Repo, t.Worktree

		if !saved.Empty() {
			l.log(t.Role, "task", t.ID, "work kept before removal: "+PreservedWords(saved))
		}
	}

	if err := l.Trees.Remove(tr, force); err != nil {
		c.Kept = err.Error()
	} else {
		c.Removed = true
		l.log(t.Role, "task", t.ID, "worktree removed: "+c.Detail)
	}

	return true
}

// errChanged is a task whose record changed while it was collected: it is left for the next collection.
var errChanged = errors.New("the task changed while it was collected; left for the next collection")

// unchanged reports whether t's record still says what the collection judged it by. A collection holds no state lock
// while git reads, so a task reopened, or given another worktree, since it was read keeps what it has. Called under Hold.
func (l *Ledger) unchanged(t task.Task) bool {
	cur, err := l.Store.Get(t.ID)

	return err == nil && sameWorktree(cur, t)
}

func sameWorktree(a, b task.Task) bool {
	return a.State == b.State && a.Repo == b.Repo && a.Worktree == b.Worktree && a.Branch == b.Branch && a.Base == b.Base
}

// hold runs fn under the state lock when the ledger has one (Hold).
func (l *Ledger) hold(fn func() error) error {
	if l.Hold == nil {
		return fn()
	}

	return l.Hold(fn)
}

// PreservedWords is where work was kept, in a few words for a log: the branches (with how many commits each holds) and the
// ref of the uncommitted changes.
func PreservedWords(p worktree.Preserved) string {
	var parts []string

	for _, b := range p.Branches {
		parts = append(parts, fmt.Sprintf("%d commit(s) on branch %s", b.Commits, b.Name))
	}

	if p.Dirty != "" {
		parts = append(parts, "uncommitted changes as "+p.Dirty)
	}

	if p.Index != "" {
		parts = append(parts, "what its index holds as "+p.Index)
	}

	return strings.Join(parts, "; ")
}

// missing reports whether nothing is at path (not: it cannot be read).
func missing(path string) bool {
	_, err := os.Stat(path)

	return errors.Is(err, os.ErrNotExist)
}

// emptyDir reports whether path is a directory with nothing in it.
func emptyDir(path string) bool {
	entries, err := os.ReadDir(path)

	return err == nil && len(entries) == 0
}

// collectMissingRepo is collect for a task whose repository is not at its recorded path. Whatever is left of its
// worktree stays: git cannot say whether its branch is merged, and a directory that exists may hold work. Only a
// done or dropped task with no worktree directory either, and only when asked (GCOptions.DropGone), loses its
// worktree record.
func (l *Ledger) collectMissingRepo(ctx context.Context, t task.Task, c Collected, o GCOptions) (Collected, bool) {
	c.RepoGone = t.Repo
	c.Kept = "repository moved or gone: " + t.Repo
	c.NoTree = missing(t.Worktree)

	if !c.NoTree || !o.DropGone || t.State == task.Parked {
		return c, true
	}

	if o.DryRun {
		c.Kept, c.RepoGone, c.NoTree, c.Dropped = "", "", false, true

		return c, true
	}

	if ctx.Err() != nil {
		return c, false
	}

	// The record is written under the lock, from what it says now: another command may have written it since it was read.
	err := l.hold(func() error {
		cur, err := l.Store.Get(t.ID)
		if err != nil {
			return err
		}

		if !sameWorktree(cur, t) {
			return errChanged
		}

		cur.Worktree, cur.Branch, cur.Base = "", "", ""

		return l.Store.Put(cur)
	})
	if err != nil {
		// The error is this task's own: it stands alone, not in its repository's line.
		c.Kept, c.RepoGone, c.NoTree = "worktree record not dropped: "+err.Error(), "", false

		return c, true
	}

	c.Kept, c.RepoGone, c.NoTree, c.Dropped = "", "", false, true
	l.log(t.Role, "task", t.ID, "worktree record dropped: "+c.Detail+" (repository "+t.Repo+" and the directory are gone)")

	return c, true
}

func tree(t task.Task) worktree.Tree {
	return worktree.Tree{Repo: t.Repo, Path: t.Worktree, Branch: t.Branch, Base: t.Base}
}

// treeCtx is tree whose reading git calls end with ctx.
func treeCtx(ctx context.Context, t task.Task) worktree.Tree {
	tr := tree(t)
	tr.Ctx = ctx

	return tr
}

func (l *Ledger) log(role, event, id, detail string) {
	if l.Log != nil {
		l.Log(role, event, id, detail)
	}
}
