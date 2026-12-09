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
	"slices"
	"strings"
	"time"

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
	// TempDir is a new empty directory for the gate's worktree; Remove takes it away.
	TempDir() (string, error)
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
}

// ReadRecord reads the loop's file; the zero record when it is missing or does not read.
func ReadRecord(path string) Record {
	var r Record

	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &r)
	}

	return r
}

// idle is the record with nothing in hand.
func (r Record) idle() Record { return Record{Since: r.Since, Waits: r.Waits} }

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
	rec := ReadRecord(l.Record)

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

	c := cands[0]

	base, why := l.mainReady(ctx)
	if why != "" {
		return l.waits(rec, c.t, why)
	}

	g := Gate(ctx, l.Env, l.Repo, base, c.head, MergeMessage(c.t))

	switch {
	case ctx.Err() != nil:
		// Cut short (the ticker was told to end): no verdict on the work; the next pass gates it again.
		return []string{fmt.Sprintf("loop %s: the gate was cut short; it is gated again", c.t.ID)}, nil
	case g.Gate == gateEnv:
		return l.waits(rec, c.t, g.Why)
	}

	t := c.t

	if g.Gate != task.GateGreen {
		fails := 1
		if t.Loop != nil && t.Loop.Gate != "" && t.Loop.Gate != task.GateGreen {
			fails = t.Loop.Fails + 1
		}

		*rec = Record{Since: rec.Since, Phase: Failing, Task: t.ID, Role: t.Role, Head: c.head, Base: base, Gate: g.Gate, Why: g.Why,
			Detail: g.Detail, Fails: fails}

		return nil, l.save(rec)
	}

	*rec = Record{Since: rec.Since, Phase: Merging, Task: t.ID, Role: t.Role, Head: c.head, Base: base, Merge: g.Merge}

	return nil, l.save(rec)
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

// Gate is the loop's gate: the merge of head into base, message its message, built in a worktree of repo's own in a new temporary
// directory, then make verify there. The worktree is taken away after; the merge commit stays in the repository's objects,
// unreferenced, for a diff of it.
func Gate(ctx context.Context, env Env, repo, base, head, message string) GateRun {
	return GateWith(ctx, env, repo, base, head, message, Verify(env))
}

// GateWith is the gate with check in place of make verify, as a rule that judges a merge runs it: the crew's own check.
func GateWith(ctx context.Context, env Env, repo, base, head, message string, check Check) GateRun {
	dir, err := env.TempDir()
	if err != nil {
		return GateRun{Gate: gateEnv, Why: "no directory for the gate: " + err.Error()}
	}

	defer func() { _ = env.Remove(dir) }()

	if out, err := env.Git(ctx, repo, "worktree", "add", "--detach", dir, base); err != nil {
		return GateRun{Gate: gateEnv, Why: "git worktree add for the gate: " + lastLine(out)}
	}

	defer func() {
		_, _ = env.Git(context.WithoutCancel(ctx), repo, "worktree", "remove", "--force", dir)
	}()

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

	// Merged and recorded: that is all of it. Install is by hand.
	*rec = rec.idle()
	rec.Waits = ""

	return lines, l.save(rec)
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
