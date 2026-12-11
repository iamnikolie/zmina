// Package loop is the crew's merge loop on one repository (the crew file's loop:), with no model: a task whose last review
// accepted exactly its head is merged into local main once make verify passed on the merge; a merge that does not build or
// pass goes back to its author. One merge at a time. It installs nothing (install is by hand after a merge), never pushes,
// tags or releases, and never touches a seat's session.
//
// The loop's own file (Record) is its journal: each step that changes something outside it is written there first, so a
// pass that died half way is finished by the next one from where it stopped.
//
// Everything outside zmina's own files goes through Env (git, make), and everything of the crew through Crew (the ledger,
// the owner, the log), so that a test runs it with fakes of both.
package loop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/task"
)

// ErrEnv is an Env's error for a command that could not run at all (make not found, a shell that did not start): it judges
// nothing of the work, and the loop waits instead of sending the task back.
var ErrEnv = errors.New("could not run")

// Failed is an Env's error for a check that failed, with Lines: what its output says failed (test failures, a panic, the
// failing packages), bounded, for the author the task goes back to.
type Failed struct {
	Err   error
	Lines string
}

func (f *Failed) Error() string { return f.Err.Error() }
func (f *Failed) Unwrap() error { return f.Err }

// gateEnv is a gate that judged nothing: the machine could not run it.
const gateEnv = "env"

// Main is the branch the loop merges into: local main, checked out in the repository's own checkout.
const Main = "main"

// Env is what the loop does outside zmina's own files.
type Env interface {
	// Git runs git in dir; out is what it printed, err set when it exited other than 0.
	Git(ctx context.Context, dir string, args ...string) (out string, err error)
	// Make runs make target in dir; out is the end of what it printed, err set when it failed or ran out of time.
	Make(ctx context.Context, dir, target string) (out string, err error) // err a *Failed when it can say what failed
	// GateDir is the directory for the gate's worktree of repo, and release, which the gate calls when it is done with it: one
	// fixed directory per repository, kept between runs so that what a build caches by its path (Go's build and test cache is
	// keyed by the package directory) stays warm, and held for the run alone. When another gate holds it, a new empty directory
	// instead, which release takes away.
	GateDir(repo string) (dir string, release func(), err error)
	// Remove takes dir away with all that is in it.
	Remove(dir string) error
	Now() time.Time
}

// Crew is what the loop asks of zmina: the ledger, the owner, the event log.
type Crew interface {
	// Tasks is every task of the ledger, closed ones too; Put records the task's loop on the task as it is now.
	Tasks() ([]task.Task, error)
	Get(id string) (task.Task, error)
	Put(t task.Task) error
	// Merge runs fn holding the ledger, so that no task changes meanwhile: with every task as it is then, and on, whether
	// the crew still runs the loop (on in the crew file, the crew not stopped). The task fn gives back is Put in the same
	// hold.
	Merge(fn func(tasks []task.Task, on bool) (*task.Task, error)) error
	// SendBack reopens t for its role with why, and hands it out.
	SendBack(t task.Task, why string) error
	// Ask puts a check on the owner's list about t, and says its id; AskOpen whether it still waits on him.
	Ask(t task.Task, title, text string) (string, error)
	AskOpen(id string) bool
	// Log writes the event log.
	Log(role, kind, id, detail string)
	// File makes a task of fixing something the gate found that is not t's own work (a flaky test, a main that fails alone), in
	// t's repository, for the role that does t's kind of work (through its lead), and says its id. Active says whether a task
	// with this title is still open, so that one thing is filed once.
	File(t task.Task, title, asked string) (string, error)
	Active(title string) (string, bool)
	// Tell queues a line for role about the task id.
	Tell(role, id, text string) error
}

// Config is the crew file's loop, as this machine runs it.
type Config struct {
	// Repo is the repository (its own checkout, on main).
	Repo string
	// Record is the loop's own file.
	Record string
	// Same says whether a task's repository is Repo; nil compares the paths as they are.
	Same func(a, b string) bool
}

// same is Same, or equal paths.
func (c Config) same(a, b string) bool {
	if c.Same != nil {
		return c.Same(a, b)
	}

	return a == b
}

// The phases of the one task in hand; none (empty) is idle.
const (
	// Failing: its gate failed; it is recorded and sent back, or the owner asked.
	Failing = "failing"
	// Merging: green; main moves to Record.Merge, unless the task changed meanwhile.
	Merging = "merging"
	// Held: the loop takes nothing until the owner closed Record.Ask.
	Held = "held"
)

// Record is the loop's own file: since when it runs, and the task in hand with each step done of it.
type Record struct {
	// Since is when the loop first ran: it takes only what a review accepted after.
	Since time.Time `json:"since"`
	// At is when a pass last wrote it.
	At    time.Time `json:"at,omitzero"`
	Phase string    `json:"phase,omitempty"`
	Task  string    `json:"task,omitempty"`
	Role  string    `json:"role,omitempty"`
	// Head is the task's head the gate merged; Base main before the merge, Merge the merge main moves to.
	Head  string `json:"head,omitempty"`
	Base  string `json:"base,omitempty"`
	Merge string `json:"merge,omitempty"`
	// Gate, Why and Fails are a failed gate's; Detail what its check said failed, for the author.
	Gate   string `json:"gate,omitempty"`
	Why    string `json:"why,omitempty"`
	Detail string `json:"detail,omitempty"`
	Fails  int    `json:"fails,omitempty"`
	// The failed gate's steps.
	Recorded bool `json:"recorded,omitempty"`
	SentBack bool `json:"sent_back,omitempty"`
	// Hold is why the loop holds, AskTitle and AskText the owner's ask about it, Ask its id once made.
	Hold     string `json:"hold,omitempty"`
	AskTitle string `json:"ask_title,omitempty"`
	AskText  string `json:"ask_text,omitempty"`
	Ask      string `json:"ask,omitempty"`
	// Waits is what the loop last waited for (main checkout not clean, ...), said once.
	Waits string `json:"waits,omitempty"`
	// Flaky are the tests of this gate that failed its first run and passed the second on the same merge, FlakyDetail what the
	// first run said failed: a fix of them is filed once the task is merged.
	Flaky       []string `json:"flaky,omitempty"`
	FlakyDetail string   `json:"flaky_detail,omitempty"`
	// MainGreen is a main the loop knows passes make verify: one it moved to after a green gate, or one it checked alone.
	MainGreen string `json:"main_green,omitempty"`
	// LastRed and LastRedTests are the task and the failing tests of the last gate that stayed red on its second run.
	LastRed      string   `json:"last_red,omitempty"`
	LastRedTests []string `json:"last_red_tests,omitempty"`
	// MainRed is a main that failed make verify alone, MainRedWhy what failed, Fix the task filed to mend it: while main is
	// there, the loop gates Fix only, and sends nothing back.
	MainRed    string `json:"main_red,omitempty"`
	MainRedWhy string `json:"main_red_why,omitempty"`
	Fix        string `json:"fix,omitempty"`
	// Told is each task whose branch was told it conflicts with main, and the main it was told of: told once per main.
	Told map[string]string `json:"told,omitempty"`
}

// ReadRecord is the projection for read-only displays and delivery checks.
// On damaged input it uses no cutoff, so a review cannot silently be skipped.
// Writers and the ticker must check the error from LoadRecord instead.
func ReadRecord(path string) Record {
	r, _ := LoadRecord(path)
	return r
}

// LoadRecord distinguishes first use from a journal whose outstanding work
// cannot be recovered. An invalid journal is never reset or partially applied.
func LoadRecord(path string) (Record, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		// A dangling link is an existing journal entry, not a first run.
		if _, statErr := os.Lstat(path); errors.Is(statErr, os.ErrNotExist) {
			return Record{}, nil
		}
	}
	var r Record
	if err == nil {
		err = json.Unmarshal(raw, &r)
	}
	if err == nil {
		err = r.validate()
	}
	if err != nil {
		return Record{}, fmt.Errorf("loop journal %s: %w (paused, check main and the ledger and restore the journal before resuming)", path, err)
	}
	return r, nil
}

func (r Record) validate() error {
	if r.Since.IsZero() {
		return errors.New("missing start time")
	}
	switch r.Phase {
	case "":
		if r.Task != "" || r.Role != "" || r.Head != "" || r.Base != "" || r.Merge != "" || r.Gate != "" || r.Recorded ||
			r.SentBack || r.Ask != "" || r.Hold != "" || r.Fails != 0 || r.AskTitle != "" || r.AskText != "" {
			return errors.New("unfinished work without a phase")
		}
		return nil
	case Failing, Merging, Held:
	default:
		return fmt.Errorf("unknown phase %q", r.Phase)
	}
	if r.Task == "" || r.Head == "" || r.Base == "" {
		return fmt.Errorf("incomplete %s task, head or base", r.Phase)
	}
	if r.Phase == Merging {
		if r.Merge == "" || r.Gate != "" || r.Ask != "" || r.Recorded || r.SentBack {
			return errors.New("missing merge or conflicting gate state")
		}
		return nil
	}
	if r.Merge != "" || (r.Gate != task.GateRed && r.Gate != task.GateConflict) || r.Fails < 1 {
		return errors.New("invalid failed gate")
	}
	if r.Phase == Held && (r.Hold == "" || (r.Ask == "" && (r.AskTitle == "" || r.AskText == ""))) {
		return errors.New("incomplete owner hold")
	}
	return nil
}

// idle is the record with nothing in hand.
func (r Record) idle() Record {
	return Record{Since: r.Since, Waits: r.Waits, MainGreen: r.MainGreen, LastRed: r.LastRed, LastRedTests: r.LastRedTests,
		MainRed: r.MainRed, MainRedWhy: r.MainRedWhy, Fix: r.Fix, Told: r.Told}
}

// kept is a new record of the task in hand, with what the loop keeps across tasks.
func (r Record) kept(n Record) Record {
	i := r.idle()
	n.Since, n.MainGreen, n.LastRed, n.LastRedTests = i.Since, i.MainGreen, i.LastRed, i.LastRedTests
	n.MainRed, n.MainRedWhy, n.Fix, n.Told = i.MainRed, i.MainRedWhy, i.Fix, i.Told

	return n
}

// Loop runs passes of the loop.
type Loop struct {
	Config
	Env  Env
	Crew Crew
}

// save writes the record: a step outside it is taken only once it is written.
func (l *Loop) save(rec *Record) error {
	rec.At = l.Env.Now()

	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}

	return fsx.WriteFile(l.Record, append(raw, '\n'), 0o600)
}

// Pass is one pass: it takes the task in hand on from the step it is at (a merge decided, a failed gate not yet sent back,
// ...), else the next accepted task through the gate and the merge. It says what it did, a line each, for the ticker's log.
func (l *Loop) Pass(ctx context.Context) ([]string, error) {
	rec, err := LoadRecord(l.Record)
	if err != nil {
		return nil, err
	}

	if rec.Since.IsZero() {
		rec.Since = l.Env.Now()

		return nil, l.save(&rec)
	}

	var out []string

	for range 8 {
		before := rec.Phase

		lines, err := l.step(ctx, &rec)
		out = append(out, lines...)

		// A phase that ended (idle again) ends the pass: the next one a minute later takes the next task.
		if err != nil || rec.Phase == before || rec.Phase == "" || ctx.Err() != nil {
			return out, err
		}
	}

	return out, nil
}

// step takes the task in hand one phase on, or the next one in when there is none.
func (l *Loop) step(ctx context.Context, rec *Record) ([]string, error) {
	switch rec.Phase {
	case Failing:
		return l.failing(rec)
	case Merging:
		return l.merging(ctx, rec)
	case Held:
		return l.held(rec)
	}

	return l.next(ctx, rec)
}

// candidate is a task the loop may take, at the head its review accepted.
type candidate struct {
	t      task.Task
	head   string
	closed time.Time
}

// Due reports whether a pass has anything to look at in tasks without running git: a task in hand, or a done task of the
// repository whose review accepted a head the loop has not taken. The ticker spawns a pass only then.
func Due(rec Record, tasks []task.Task, repo string, now time.Time, same func(a, b string) bool) bool {
	switch {
	case rec.Since.IsZero():
		return true
	case rec.Phase != "":
		return true
	}

	for _, t := range tasks {
		if t.State != task.Done || t.Worktree == "" || !same(t.Repo, repo) {
			continue
		}

		if rev, ok := lastReview(t.ID, tasks); ok && accepted(rev, rec.Since) && !t.Loop.Took(rev.Review.Head) {
			return true
		}
	}

	return false
}

// AcceptedHead returns the head accepted by the latest review since the
// loop started, including a reject whose findings verification dismissed.
func AcceptedHead(id string, tasks []task.Task, since time.Time) string {
	if rev, ok := lastReview(id, tasks); ok && accepted(rev, since) {
		return rev.Review.Head
	}
	return ""
}

// lastReview is the review of id in the highest round.
func lastReview(id string, tasks []task.Task) (task.Task, bool) {
	var (
		last  task.Task
		found bool
	)

	for _, t := range tasks {
		if r := t.Review; r != nil && r.Of == id && (!found || r.Round > last.Review.Round) {
			last, found = t, true
		}
	}

	return last, found
}

// accepted reports whether the review is closed as done with accept (or a reject its verify passed, task.Review.Passes), at a
// known head, after since.
func accepted(rev task.Task, since time.Time) bool {
	r := rev.Review

	return rev.State == task.Done && r.Passes() && r.Head != "" && closedAt(rev).After(since)
}

func closedAt(t task.Task) time.Time {
	if t.Closed != nil && !t.Closed.At.IsZero() {
		return t.Closed.At
	}

	return t.Updated
}

// takes says why the loop does not take t at head now, empty when it does: t is done, of the repository, its last review
// (after since) accepted exactly head, and its worktree is still at head.
func (l *Loop) takes(ctx context.Context, t task.Task, tasks []task.Task, head string, since time.Time) string {
	switch {
	case t.State != task.Done:
		return "it is " + string(t.State) + ", no longer done"
	case t.Worktree == "" || !l.same(t.Repo, l.Repo):
		return "it is no task of " + l.Repo + " with a worktree"
	}

	rev, ok := lastReview(t.ID, tasks)
	if !ok || !accepted(rev, since) || rev.Review.Head != head {
		return "its last review does not accept " + short(head)
	}

	cur, err := l.Env.Git(ctx, t.Worktree, "rev-parse", "--verify", "HEAD")
	if cur = strings.TrimSpace(cur); err != nil || cur != head {
		return "its worktree is no longer at " + short(head)
	}

	return ""
}

// candidates are the tasks the loop may take, in the order they were closed: done, of the repository, with a worktree whose
// head is the one their last review accepted (after Since), not taken at that head, and not in main already.
func (l *Loop) candidates(ctx context.Context, rec Record) ([]candidate, error) {
	tasks, err := l.Crew.Tasks()
	if err != nil {
		return nil, err
	}

	var out []candidate

	for _, t := range tasks {
		if t.State != task.Done || t.Worktree == "" || !l.same(t.Repo, l.Repo) {
			continue
		}

		rev, ok := lastReview(t.ID, tasks)
		if !ok || !accepted(rev, rec.Since) || t.Loop.Took(rev.Review.Head) {
			continue
		}

		head := rev.Review.Head
		if l.takes(ctx, t, tasks, head, rec.Since) != "" {
			continue
		}

		if _, err := l.Env.Git(ctx, l.Repo, "merge-base", "--is-ancestor", head, Main); err == nil {
			continue
		}

		out = append(out, candidate{t: t, head: head, closed: closedAt(t)})
	}

	slices.SortStableFunc(out, func(a, b candidate) int {
		if c := a.closed.Compare(b.closed); c != 0 {
			return c
		}

		return strings.Compare(a.t.ID, b.t.ID)
	})

	return out, nil
}

// next takes the first candidate through the gate: red or conflicting, it is failing; green, it is merging.
func (l *Loop) next(ctx context.Context, rec *Record) ([]string, error) {
	cands, err := l.candidates(ctx, *rec)
	if err != nil || len(cands) == 0 {
		return nil, err
	}

	base, why := l.mainReady(ctx)
	if why != "" {
		return l.waits(rec, cands[0].t, why)
	}

	// Main failed make verify alone: only the task filed to mend it is gated, and nothing is sent back, until main moves.
	if rec.MainRed != "" && rec.MainRed != base {
		l.Crew.Log("", "loop-main-moved", rec.Fix, "main moved from "+short(rec.MainRed)+" to "+short(base)+": the loop gates again")
		rec.MainRed, rec.MainRedWhy, rec.Fix = "", "", ""
	}

	c := cands[0]

	if rec.MainRed != "" {
		i := slices.IndexFunc(cands, func(c candidate) bool { return c.t.ID == rec.Fix })
		if i < 0 {
			return l.waits(rec, c.t, "main fails make verify alone at "+short(base)+" ("+rec.MainRedWhy+"); waits for "+rec.Fix)
		}

		c = cands[i]
	}

	g, flaky := l.gate(ctx, c, base)

	switch {
	case ctx.Err() != nil:
		// Cut short (the ticker was told to end): no verdict on the work; the next pass gates it again.
		return []string{fmt.Sprintf("loop %s: the gate was cut short; it is gated again", c.t.ID)}, nil
	case g.Gate == gateEnv:
		return l.waits(rec, c.t, g.Why)
	}

	t := c.t

	if g.Gate == task.GateRed && rec.MainRed == "" {
		if lines, red, err := l.mainAlone(ctx, rec, t, base, g); red || err != nil {
			return lines, err
		}
	}

	if g.Gate != task.GateGreen {
		fails := 1
		if t.Loop != nil && t.Loop.Gate != "" && t.Loop.Gate != task.GateGreen {
			fails = t.Loop.Fails + 1
		}

		*rec = rec.kept(Record{Phase: Failing, Task: t.ID, Role: t.Role, Head: c.head, Base: base, Gate: g.Gate, Why: g.Why,
			Detail: g.Detail, Fails: fails})

		return nil, l.save(rec)
	}

	*rec = rec.kept(Record{Phase: Merging, Task: t.ID, Role: t.Role, Head: c.head, Base: base, Merge: g.Merge})
	if flaky != nil {
		rec.Flaky, rec.FlakyDetail = flaky.tests, flaky.detail
	}

	return nil, l.save(rec)
}

// flake is a gate's first run that failed when its second, on the same merge, passed.
type flake struct {
	tests  []string
	detail string
}

// gate runs the gate of c on base: green with no make verify when the merge is the very tree the crew's own check passed on
// when the task was closed; a red run is run once more on the same merge, and a second run that passes is green, with the
// first run's failures as the flake to file.
func (l *Loop) gate(ctx context.Context, c candidate, base string) (GateRun, *flake) {
	check := l.check(c.t)
	msg := MergeMessage(c.t)

	g := GateWith(ctx, l.Env, l.Repo, base, c.head, msg, check)
	if g.Gate != task.GateRed || ctx.Err() != nil {
		return g, nil
	}

	again := GateWith(ctx, l.Env, l.Repo, base, c.head, msg, check)
	switch again.Gate {
	case task.GateGreen:
		return again, &flake{tests: FailingTests(g.Detail), detail: g.Detail}
	case task.GateRed:
		return again, nil
	}

	return g, nil
}

// check is the gate's make verify, which does not run when the merge it is given is the tree the crew's own check passed on
// when t was closed (the author merged main in, and main has not moved since): that tree was checked already.
func (l *Loop) check(t task.Task) Check {
	verify := Verify(l.Env)

	var cr *donecheck.Result
	if t.Closed != nil {
		cr = t.Closed.Check
	}

	if cr == nil || !cr.Passed() || cr.Kind != "" || cr.Source != donecheck.FromCrew || cr.Commit == "" {
		return verify
	}

	return Check{Name: verify.Name, Run: func(ctx context.Context, dir string) (string, error) {
		merged, err1 := l.Env.Git(ctx, dir, "rev-parse", "--verify", "HEAD^{tree}")
		checked, err2 := l.Env.Git(ctx, dir, "rev-parse", "--verify", cr.Commit+"^{tree}")

		if err1 == nil && err2 == nil && strings.TrimSpace(merged) != "" && strings.TrimSpace(merged) == strings.TrimSpace(checked) {
			return "the merge is the tree the crew's check passed on at " + short(cr.Commit) + "; not run again", nil
		}

		return verify.Run(ctx, dir)
	}}
}

// mainAlone looks, after a gate that stayed red, whether main fails make verify alone: when the loop does not know main as
// green, or when the same tests failed the last red gate of another task. Main red, it files one fix, sends t back to no one,
// and holds the merges of everything else (red true). Main green, it is known so and the red is t's.
func (l *Loop) mainAlone(ctx context.Context, rec *Record, t task.Task, base string, g GateRun) ([]string, bool, error) {
	tests := FailingTests(g.Detail)
	suspect := rec.MainGreen != base || (rec.LastRed != "" && rec.LastRed != t.ID && overlap(tests, rec.LastRedTests))

	rec.LastRed, rec.LastRedTests = t.ID, tests

	if !suspect {
		return nil, false, nil
	}

	m := GateWith(ctx, l.Env, l.Repo, base, base, "main alone", Verify(l.Env))

	switch {
	case ctx.Err() != nil, m.Gate == gateEnv:
		return nil, false, nil
	case m.Gate == task.GateGreen:
		rec.MainGreen = base

		return nil, false, nil
	}

	why := "make verify fails on main alone"
	if failed := FailingTests(m.Detail); len(failed) > 0 {
		why += ": " + strings.Join(failed, ", ")
	}

	title := "Main fails make verify on this machine"
	if failed := FailingTests(m.Detail); len(failed) > 0 {
		title += ": " + strings.Join(failed, ", ")
	}

	fix, ok := l.Crew.Active(title)
	if !ok {
		asked := fmt.Sprintf("The merge loop gated %s (%s) red, and main %s alone fails make verify too, so the red is not that "+
			"task's: %s. The loop merges nothing else and sends nothing back until main moves. Make main pass make verify on this "+
			"machine (fix the tests, or move a test that waits on real time or runs a real external program behind the slow "+
			"build tag), and close this task; the loop gates it first.", t.ID, t.Headline(), short(base), why)
		if m.Detail != "" {
			asked += "\n\nWhat failed:\n" + m.Detail
		}

		id, err := l.Crew.File(t, title, asked)
		if err != nil {
			return nil, false, err
		}

		fix = id
	}

	rec.MainRed, rec.MainRedWhy, rec.Fix = base, why, fix
	rec.LastRed, rec.LastRedTests = "", nil
	l.Crew.Log(t.Role, "loop-main-red", t.ID, why+"; "+fix+" filed to mend it; "+t.ID+" waits, not sent back")

	return []string{fmt.Sprintf("loop %s: main %s fails alone (%s); %s mends it", t.ID, short(base), why, fix)}, true, l.save(rec)
}

// failTest is a failed test's line in go test's output.
var failTest = regexp.MustCompile(`(?m)^\s*--- FAIL: (\S+)`)

// FailingTests are the top-level tests a check's output names as failed, each once, in order.
func FailingTests(out string) []string {
	var names []string

	for _, m := range failTest.FindAllStringSubmatch(out, -1) {
		name, _, _ := strings.Cut(m[1], "/")
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}

	return names
}

func overlap(a, b []string) bool {
	return slices.ContainsFunc(a, func(x string) bool { return slices.Contains(b, x) })
}

// mainReady is where main is when the repository's checkout is on main and clean; else why it is not ready.
func (l *Loop) mainReady(ctx context.Context) (string, string) {
	branch, err := l.Env.Git(ctx, l.Repo, "symbolic-ref", "--short", "-q", "HEAD")
	if branch = strings.TrimSpace(branch); err != nil || branch != Main {
		return "", "the checkout " + l.Repo + " is not on " + Main
	}

	status, err := l.Env.Git(ctx, l.Repo, "status", "--porcelain")
	if err != nil {
		return "", "git status in " + l.Repo + ": " + lastLine(status)
	}

	if status = strings.TrimSpace(status); status != "" {
		return "", "the checkout " + l.Repo + " is not clean: " + firstLine(status)
	}

	base, err := l.Env.Git(ctx, l.Repo, "rev-parse", "--verify", Main)
	if err != nil {
		return "", "git rev-parse " + Main + ": " + lastLine(base)
	}

	return strings.TrimSpace(base), ""
}

// Advance moves local main in repo to merge, the commit a gate built on base, as the loop's merge does: only when the checkout is on
// main and clean, main is still at base, and it fast-forwards. It says why it did not, "" when main is at merge now. Nothing else is
// touched: no push, no install.
func Advance(ctx context.Context, env Env, repo, base, merge string) string {
	l := &Loop{Config: Config{Repo: repo}, Env: env}

	now, why := l.mainReady(ctx)

	switch {
	case why != "":
		return why
	case now != base:
		return "main moved since the gate (" + short(base) + " then, " + short(now) + " now)"
	}

	if out, err := env.Git(ctx, repo, "merge", "--ff-only", merge); err != nil {
		return "main does not fast-forward to the merge: " + lastLine(out)
	}

	return ""
}

// inMain reports whether main has the commit.
func (l *Loop) inMain(ctx context.Context, sha string) bool {
	_, err := l.Env.Git(ctx, l.Repo, "merge-base", "--is-ancestor", sha, Main)

	return err == nil
}

// waits notes once what the loop waits for.
func (l *Loop) waits(rec *Record, t task.Task, why string) ([]string, error) {
	if rec.Waits == why {
		return nil, l.save(rec)
	}

	rec.Waits = why
	l.Crew.Log(t.Role, "loop-waits", t.ID, why)

	return []string{fmt.Sprintf("loop %s: waits: %s", t.ID, why)}, l.save(rec)
}

// GateRun is what the gate came to: the merge commit it built (set whenever the merge built, green or red), the gate (green,
// red, conflict, or env when the machine could not run it and it judged nothing), and why when it is not green; Detail, of a red
// one, what its check said failed (Failed.Lines).
type GateRun struct {
	Merge, Gate, Why, Detail string
}

// GateEnv is the gate of a run that judged nothing: the machine could not run it.
const GateEnv = gateEnv

// Check is what a gate runs on its merge: Name is how a why says it, Run runs it in the merge's directory (out the end of what it
// printed; an error that wraps ErrEnv when the machine could not run it, any other when it failed). A Check with no Run builds the
// merge and checks nothing: green then says only that the merge built.
type Check struct {
	Name string
	Run  func(ctx context.Context, dir string) (out string, err error)
}

// Verify is the loop's own check: make verify.
func Verify(env Env) Check {
	return Check{Name: "make verify", Run: func(ctx context.Context, dir string) (string, error) { return env.Make(ctx, dir, "verify") }}
}

// Gate is the loop's gate: the merge of head into base, message its message, built in the repository's gate worktree (one
// directory kept for it, reset to base for each run), then make verify there. The merge commit stays in the repository's objects,
// for a diff of it, and is what the gate worktree stands at until the next run.
func Gate(ctx context.Context, env Env, repo, base, head, message string) GateRun {
	return GateWith(ctx, env, repo, base, head, message, Verify(env))
}

// GateDirName is the folder of the user's cache dir (os.UserCacheDir) that holds the gate worktrees, one for each repository:
// <cache>/zmina/gate. Not the temp dir: macOS clears what it holds that was not touched for about 3 days, and a gate that finds
// its worktree gone after an idle weekend builds cold.
const GateDirName = "zmina/gate"

// TempGateDirName is the folder of the machine's temp dir the gate worktrees were kept in, and are kept in still when there is no
// user cache dir to put them in.
const TempGateDirName = "zmina-gate"

// IsGateDir reports whether path is a gate worktree (a directory of GateDirName's folder, or of TempGateDirName's, where the
// worktrees of an earlier zmina may stand yet): nothing of the crew's work. Names compare without case: macOS's volumes do not
// tell them apart.
func IsGateDir(path string) bool {
	folder := "/" + strings.ToLower(filepath.ToSlash(filepath.Dir(filepath.Clean(path))))

	return strings.HasSuffix(folder, "/"+GateDirName) || strings.HasSuffix(folder, "/"+TempGateDirName)
}

// GateWith is the gate with check in place of make verify, as a rule that judges a merge runs it: the crew's own check.
func GateWith(ctx context.Context, env Env, repo, base, head, message string, check Check) GateRun {
	dir, release, err := env.GateDir(repo)
	if err != nil {
		return GateRun{Gate: gateEnv, Why: "no directory for the gate: " + err.Error()}
	}

	defer release()

	if why := gateWorktree(ctx, env, repo, dir, base); why != "" {
		return GateRun{Gate: gateEnv, Why: why}
	}

	if out, err := env.Git(ctx, dir, "merge", "--no-ff", "-m", message, head); err != nil {
		files, _ := env.Git(ctx, dir, "diff", "--name-only", "--diff-filter=U")
		_, _ = env.Git(ctx, dir, "merge", "--abort")

		if files = strings.Join(strings.Fields(files), ", "); files != "" {
			return GateRun{Gate: task.GateConflict, Why: "the merge with main conflicts in " + files}
		}

		return GateRun{Gate: task.GateConflict, Why: "the merge with main did not build: " + lastLine(out)}
	}

	merge, err := env.Git(ctx, dir, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return GateRun{Gate: gateEnv, Why: "git rev-parse of the gate's merge: " + lastLine(merge)}
	}

	r := GateRun{Merge: strings.TrimSpace(merge), Gate: task.GateGreen}

	if check.Run == nil {
		return r
	}

	if out, err := check.Run(ctx, dir); errors.Is(err, ErrEnv) {
		r.Gate, r.Why = gateEnv, check.Name+" could not run: "+err.Error()+tailWords(out)
	} else if err != nil {
		r.Gate, r.Why = task.GateRed, check.Name+" on the merge with main failed: "+err.Error()+tailWords(out)

		if f := (*Failed)(nil); errors.As(err, &f) {
			r.Detail = strings.TrimSpace(f.Lines)
		}
	}

	return r
}

// gateWorktree makes dir a clean worktree of repo at base, "" when it is, else why it could not. The one a run before left is
// reset in place, so that what a build keeps by its directory stays warm; one that is not a worktree of repo, or does not reset
// to a clean base (a run killed half way, a stale lock), is made again.
func gateWorktree(ctx context.Context, env Env, repo, dir, base string) string {
	if worktreeOf(ctx, env, repo, dir) && resetGate(ctx, env, dir, base) {
		return ""
	}

	_ = env.Remove(dir)
	_, _ = env.Git(ctx, repo, "worktree", "prune")

	if out, err := env.Git(ctx, repo, "worktree", "add", "--detach", dir, base); err != nil {
		return "git worktree add for the gate: " + lastLine(out)
	}

	return ""
}

// worktreeOf reports whether dir is a worktree of repo that git lists, and the top of its own checkout: git run in a folder that
// is none would go on to the repository above it.
func worktreeOf(ctx context.Context, env Env, repo, dir string) bool {
	out, err := env.Git(ctx, repo, "worktree", "list", "--porcelain")
	if err != nil || !slices.Contains(strings.Split(out, "\n"), "worktree "+dir) {
		return false
	}

	top, err := env.Git(ctx, dir, "rev-parse", "--show-toplevel")

	return err == nil && strings.TrimSpace(top) == dir
}

// resetGate puts the worktree dir back to base as a new one is: a merge left half done is aborted, base checked out over
// whatever the last run changed, every untracked and ignored file taken away; false when it is not so then (git failed, a file
// is left, HEAD is elsewhere).
func resetGate(ctx context.Context, env Env, dir, base string) bool {
	_, _ = env.Git(ctx, dir, "merge", "--abort")

	for _, args := range [][]string{{"checkout", "--detach", "--force", base}, {"clean", "-ffdx"}} {
		if _, err := env.Git(ctx, dir, args...); err != nil {
			return false
		}
	}

	if left, err := env.Git(ctx, dir, "status", "--porcelain", "--ignored"); err != nil || strings.TrimSpace(left) != "" {
		return false
	}

	head, err := env.Git(ctx, dir, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return false
	}

	want, err := env.Git(ctx, dir, "rev-parse", "--verify", base+"^{commit}")

	return err == nil && strings.TrimSpace(head) != "" && strings.TrimSpace(head) == strings.TrimSpace(want)
}

// MergeMessage is the merge's message: Merge and the task's title on one line, nothing of the crew's own (its ids, its roles).
func MergeMessage(t task.Task) string {
	title := strings.Join(strings.Fields(t.Headline()), " ")
	if title == "" {
		title = "the accepted work"
	}

	return "Merge " + title
}

// failing records a red or conflicting gate on the task and sends it back to its author with why; the second in a row asks
// the owner instead, and the loop holds until he answered.
func (l *Loop) failing(rec *Record) ([]string, error) {
	t, err := l.Crew.Get(rec.Task)
	if err != nil {
		return nil, err
	}

	if !rec.Recorded {
		t.Loop = &task.Loop{Head: rec.Head, Gate: rec.Gate, GateAt: l.Env.Now(), Why: rec.Why, Fails: rec.Fails}
		if err := l.Crew.Put(t); err != nil {
			return nil, err
		}

		rec.Recorded = true
		if err := l.save(rec); err != nil {
			return nil, err
		}
	}

	if rec.Fails >= 2 {
		l.Crew.Log(t.Role, "loop-gate", t.ID, rec.Gate+", the second in a row: "+rec.Why+"; the owner is asked")
		text := fmt.Sprintf("The merge loop could not merge %s (%s) a second time in a row: %s. It is not sent back again, and the "+
			"loop merges nothing more until you close this: merge it by hand, reopen it for %s with what to do, or drop it.",
			t.ID, t.Headline(), rec.Why, t.Role)

		return l.hold(rec, rec.Gate+" a second time in a row: "+rec.Why, t.ID+": the loop's gate failed twice", text)
	}

	if !rec.SentBack {
		// Reopened, dropped or moved on meanwhile: it is its author's already.
		if t.State == task.Done && t.Loop.Took(rec.Head) {
			note := "The merge loop did not merge it: " + rec.Why + ". Make it merge with local main and pass make verify, then " +
				"close it again."
			if rec.Detail != "" {
				note += "\nWhat failed:\n" + rec.Detail
			}
			if err := l.Crew.SendBack(t, note); err != nil {
				return nil, err
			}
		}

		l.Crew.Log(t.Role, "loop-gate", t.ID, rec.Gate+": "+rec.Why+"; back to "+t.Role)
	}

	line := fmt.Sprintf("loop %s: %s, back to %s: %s", t.ID, rec.Gate, t.Role, rec.Why)
	*rec = rec.idle()

	return []string{line}, l.save(rec)
}

// reachedMain records on t that its work reached main with the loop's merge, unless it has a record already: the loop is a
// landing zmina makes itself, so it writes down where.
func reachedMain(t *task.Task, rec *Record, now time.Time) {
	if t.Reached == nil {
		t.Reached = &task.Reached{Into: Main, Commit: rec.Merge, Head: rec.Head, How: task.ReachedMerge, By: "loop", At: now}
	}
}

// merging moves main to the merge, once the task is still what the gate took: done, its last review accepting the head its
// worktree is at, the loop still on, main where the gate found it. All of that is looked at and main moved holding the
// ledger, and the task records the merge in the same hold.
func (l *Loop) merging(ctx context.Context, rec *Record) ([]string, error) {
	var lines []string

	if !l.inMain(ctx, rec.Merge) {
		why := ""

		err := l.Crew.Merge(func(tasks []task.Task, on bool) (*task.Task, error) {
			i := slices.IndexFunc(tasks, func(t task.Task) bool { return t.ID == rec.Task })

			switch {
			case !on:
				why = "the loop is off or the crew stopped"
			case i < 0:
				why = "the task is gone"
			default:
				why = l.takes(ctx, tasks[i], tasks, rec.Head, rec.Since)
			}

			if why != "" {
				return nil, nil
			}

			base, ready := l.mainReady(ctx)

			switch {
			case ready != "":
				why = ready
			case base != rec.Base:
				why = "main moved during the gate"
			}

			if why != "" {
				return nil, nil
			}

			if out, err := l.Env.Git(ctx, l.Repo, "merge", "--ff-only", rec.Merge); err != nil {
				why = "main does not fast-forward to the merge: " + lastLine(out)

				return nil, nil
			}

			t := tasks[i]
			now := l.Env.Now()
			t.Loop = &task.Loop{Head: rec.Head, Gate: task.GateGreen, GateAt: now, Merge: rec.Merge, Merged: now}
			reachedMain(&t, rec, now)

			return &t, nil
		})
		if err != nil {
			return nil, err
		}

		if why != "" {
			l.Crew.Log(rec.Role, "loop-not-merged", rec.Task, "green, not merged: "+why+"; gated again when it is taken")
			line := fmt.Sprintf("loop %s: green, not merged: %s", rec.Task, why)
			*rec = rec.idle()

			return []string{line}, l.save(rec)
		}

		l.Crew.Log(rec.Role, "loop-merged", rec.Task, fmt.Sprintf("main %s -> %s (make verify green)", short(rec.Base), short(rec.Merge)))
		lines = append(lines, fmt.Sprintf("loop %s: merged into main at %s", rec.Task, short(rec.Merge)))
	}

	// Main has the merge: the task records it, unless the pass that moved main did (a pass that died after the move).
	t, err := l.Crew.Get(rec.Task)
	if err != nil {
		return lines, err
	}

	if t.Loop == nil || t.Loop.Merge != rec.Merge {
		now := l.Env.Now()
		t.Loop = &task.Loop{Head: rec.Head, Gate: task.GateGreen, GateAt: now, Merge: rec.Merge, Merged: now}
		reachedMain(&t, rec, now)

		if err := l.Crew.Put(t); err != nil {
			return lines, err
		}
	}

	// Merged and recorded. A flake the gate met is filed for a fix, and the branches still out are told now if they no longer
	// merge with the main they will be gated on. Install is by hand.
	lines = append(lines, l.fileFlake(rec, t)...)

	rec.MainGreen = rec.Merge
	lines = append(lines, l.conflictsAhead(ctx, rec)...)

	*rec = rec.idle()
	rec.Waits = ""

	return lines, l.save(rec)
}

// fileFlake files one fix of the tests that failed the first run of the merged task's gate and passed the second, unless a task
// of that title is still open.
func (l *Loop) fileFlake(rec *Record, t task.Task) []string {
	if len(rec.Flaky) == 0 && rec.FlakyDetail == "" {
		return nil
	}

	title := "A test flaked in the merge gate"
	if len(rec.Flaky) > 0 {
		title = "Flaky in the merge gate: " + strings.Join(rec.Flaky, ", ")
	}

	if id, ok := l.Crew.Active(title); ok {
		return []string{fmt.Sprintf("loop %s: flaky again, %s is open for it", rec.Task, id)}
	}

	asked := fmt.Sprintf("The merge gate of %s (%s) failed make verify once and passed it on a second run of the same merge, "+
		"so it was merged: the tests below flake on this machine. Make them deterministic (no waits on real time), or move a "+
		"test that waits on real time or runs a real external program behind the slow build tag.", t.ID, t.Headline())
	if rec.FlakyDetail != "" {
		asked += "\n\nWhat failed the first run:\n" + rec.FlakyDetail
	}

	id, err := l.Crew.File(t, title, asked)
	if err != nil {
		l.Crew.Log(t.Role, "loop-flaky", rec.Task, "a flake not filed: "+err.Error())

		return []string{fmt.Sprintf("loop %s: a flake not filed: %v", rec.Task, err)}
	}

	l.Crew.Log(t.Role, "loop-flaky", rec.Task, title+"; "+id+" filed to fix it")

	return []string{fmt.Sprintf("loop %s: %s; %s filed", rec.Task, title, id)}
}

// conflictsAhead tells the author of each task of the repository still out (open, waiting, or done and not in main) whose
// branch no longer merges with main, once per main: the conflict is found while the change is fresh, not when the task's
// turn at the gate comes.
func (l *Loop) conflictsAhead(ctx context.Context, rec *Record) []string {
	tasks, err := l.Crew.Tasks()
	if err != nil {
		return nil
	}

	told := map[string]string{}
	var lines []string

	for _, t := range tasks {
		if t.Worktree == "" || !l.same(t.Repo, l.Repo) || t.ID == rec.Task {
			continue
		}

		if t.State != task.Open && t.State != task.Waiting && t.State != task.Done {
			continue
		}

		head, err := l.Env.Git(ctx, t.Worktree, "rev-parse", "--verify", "HEAD")
		if head = strings.TrimSpace(head); err != nil || head == "" || l.inMain(ctx, head) {
			continue
		}

		if rec.Told[t.ID] == rec.Merge {
			told[t.ID] = rec.Merge

			continue
		}

		files := mergeConflicts(l.Env.Git(ctx, l.Repo, "merge-tree", "--write-tree", "--name-only", "--no-messages", rec.Merge, head))
		if len(files) == 0 {
			continue
		}

		told[t.ID] = rec.Merge
		text := fmt.Sprintf("[zmina %s] main moved to %s, and your branch no longer merges with it: conflicts in %s. Merge main "+
			"into the branch now (git merge -m 'Merge main' main), while the change is fresh, then go on.", t.ID, short(rec.Merge),
			strings.Join(files, ", "))

		if err := l.Crew.Tell(t.Role, t.ID, text); err != nil {
			continue
		}

		l.Crew.Log(t.Role, "loop-conflict-ahead", t.ID, "conflicts with main "+short(rec.Merge)+" in "+strings.Join(files, ", "))
		lines = append(lines, fmt.Sprintf("loop %s: told %s its branch conflicts with main in %s", t.ID, t.Role, strings.Join(files, ", ")))
	}

	rec.Told = told

	return lines
}

// mergeConflicts are the files git merge-tree --write-tree --name-only says conflict: it exits 1 and prints the tree, then the
// files. Any other answer is none.
func mergeConflicts(out string, err error) []string {
	if err == nil {
		return nil
	}

	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 2 || !isHex(strings.TrimSpace(lines[0])) {
		return nil
	}

	var files []string

	for _, f := range lines[1:] {
		if f = strings.TrimSpace(f); f != "" && !slices.Contains(files, f) {
			files = append(files, f)
		}
	}

	return files
}

func isHex(s string) bool {
	if len(s) < 7 {
		return false
	}

	for _, r := range s {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return false
		}
	}

	return true
}

// hold has the loop take nothing until the owner closed an ask about why.
func (l *Loop) hold(rec *Record, why, title, text string) ([]string, error) {
	rec.Phase, rec.Hold, rec.AskTitle, rec.AskText, rec.Ask = Held, why, title, text, ""
	if err := l.save(rec); err != nil {
		return nil, err
	}

	return l.held(rec)
}

// held makes the owner's ask once, then waits until he closed it.
func (l *Loop) held(rec *Record) ([]string, error) {
	if rec.Ask == "" {
		t, err := l.Crew.Get(rec.Task)
		if err != nil {
			return nil, err
		}

		ask, err := l.Crew.Ask(t, rec.AskTitle, rec.AskText)
		if err != nil {
			return nil, err
		}

		rec.Ask = ask
		if err := l.save(rec); err != nil {
			return nil, err
		}

		if rec.Gate != "" && t.Loop != nil {
			t.Loop.Ask = ask
			_ = l.Crew.Put(t)
		}

		l.Crew.Log(rec.Role, "loop-held", rec.Task, rec.Hold+"; "+ask+" for the owner")

		return []string{fmt.Sprintf("loop %s: holds: %s (%s)", rec.Task, rec.Hold, ask)}, nil
	}

	if l.Crew.AskOpen(rec.Ask) {
		return nil, nil
	}

	l.Crew.Log(rec.Role, "loop-released", rec.Task, rec.Ask+" is closed: the loop goes on")
	*rec = rec.idle()

	return nil, l.save(rec)
}

func short(sha string) string { return sha[:min(len(sha), 10)] }

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")

	return line
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}

	return s
}

// tailWords is the end of what a command printed, as words after a colon; empty for nothing.
func tailWords(out string) string {
	if line := lastLine(out); line != "" {
		return ": " + line
	}

	return ""
}
