// Package cleanup is the daily pass that clears what the work leaves on a machine outside the tasks' worktrees
// (cleanup in the crew file): things named after a task that has been closed for a while, and the crew's own daily
// commands. It decides by the ledger alone and removes only through the commands the crew file gives.
package cleanup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/task"
)

// Every is how often the ticker runs a pass, and how long it waits with a block it sees for the first time.
const Every = 24 * time.Hour

// Timeout is the most one pass may take; what it did not reach waits for the next one. MaxRemoved is the most
// leftovers one pass removes, MaxNames the most names it reads from one list.
var (
	Timeout    = 30 * time.Minute
	MaxRemoved = 100
	MaxNames   = 5000
	// WaitDelay is how long a command that has exited is waited for when something it started still holds its output.
	WaitDelay = 5 * time.Second
)

// MaxOutput bounds what of a command's output is kept: a list's names, or the line that says why a command failed.
var MaxOutput = 1 << 20

// Stamp is cleanup.json next to the crew file: the block the ticker has seen and since when, when the last pass
// began and ended, what it removed and what went wrong. It is its own small file, not a field of the state, so the
// pass needs no state lock.
type Stamp struct {
	// At is when the last pass began; with Waiting, when the ticker first saw the block and no pass has run on it.
	At time.Time `json:"at"`
	// Block names the cleanup block the stamp is of (BlockOf). The ticker acts on a block only a day after it first
	// saw it, so a block just written, or changed, can be tried with --dry-run before anything is removed.
	Block   string `json:"block,omitempty"`
	Waiting bool   `json:"waiting,omitempty"`
	// Ended is when the pass that began at At was over; zero while it runs, and for one that was killed.
	Ended    time.Time      `json:"ended,omitzero"`
	Removed  map[string]int `json:"removed,omitempty"`
	Daily    int            `json:"daily,omitempty"`
	Problems []string       `json:"problems,omitempty"`
}

// StampPath is where the stamp of the crew in dir is.
func StampPath(dir string) string { return filepath.Join(dir, "cleanup.json") }

// ReadStamp reads the stamp; none yet is the zero stamp.
func ReadStamp(dir string) Stamp {
	var st Stamp
	if raw, err := os.ReadFile(StampPath(dir)); err == nil {
		_ = json.Unmarshal(raw, &st)
	}

	return st
}

// BlockOf names a cleanup block by what it says: two blocks that would do the same have the same name.
func BlockOf(c *crew.Cleanup) string {
	raw, err := json.Marshal(c)
	if err != nil {
		return ""
	}

	sum := sha256.Sum256(raw)

	return hex.EncodeToString(sum[:8])
}

// Due reports whether the ticker's pass on block is due: the stamp is of that block, and a day has gone since the
// pass before began, or since the block was first seen. A stamp of a pass dated after now (the clock went back) is
// due too; a block still waiting for its first pass is not, whatever the clock did: Stale says it is seen anew.
func (st Stamp) Due(block string, now time.Time) bool {
	if block == "" || st.Block != block || st.At.IsZero() {
		return false
	}

	if st.At.After(now) {
		return !st.Waiting
	}

	return now.Sub(st.At) >= Every
}

// Stale says the stamp does not count for block: it is of another block, or of none, or it waits for a first pass
// since a time that is yet to come. The ticker then sees the block as new (Seen).
func (st Stamp) Stale(block string, now time.Time) bool {
	return st.Block != block || st.At.IsZero() || st.Waiting && st.At.After(now)
}

// Seen is the ticker's first sight of a block: nothing runs, and the day it waits before its first pass begins now.
func Seen(dir, block string, now time.Time) error {
	return writeStamp(dir, Stamp{At: now, Block: block, Waiting: true})
}

// Forget drops the stamp of a crew whose cleanup is off: a block put back later is seen as new, and waits its day.
func Forget(dir string) {
	if err := os.Remove(StampPath(dir)); err == nil {
		_ = os.Chtimes(lockPath(dir), never, never)
	}
}

// never is the time of a lock file no pass has marked.
var never = time.Unix(0, 0)

func lockPath(dir string) string { return filepath.Join(dir, "cleanup.lock") }

// Began is when the last pass began by the mark on the lock file, zero when none did. The stamp says the same when it
// can be written; the mark is a change of the file's times only, which a full disk still takes, so a pass whose stamp
// could not be written is not started again every minute.
func Began(dir string) time.Time {
	fi, err := os.Stat(lockPath(dir))
	if err != nil || !fi.ModTime().After(never) {
		return time.Time{}
	}

	return fi.ModTime()
}

// BeganLately says a pass began less than a day before now, by the lock file's mark.
func BeganLately(dir string, now time.Time) bool {
	at := Began(dir)

	return !at.IsZero() && !at.After(now) && now.Sub(at) < Every
}

func writeStamp(dir string, st Stamp) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}

	return fsx.WriteFile(StampPath(dir), append(raw, '\n'), 0o600)
}

// ErrBusy is a pass that finds another one running.
var ErrBusy = errors.New("another cleanup pass is running")

// lock takes cleanup.lock without waiting; the pass holds it for its whole run, so a pass that outlasts a day, or a
// hand run beside the ticker's, never removes the same thing twice.
func lock(dir string) (func(), error) {
	// A lock file made now carries no pass's mark (Began).
	if f, err := os.OpenFile(lockPath(dir), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600); err == nil {
		_ = f.Close()
		_ = os.Chtimes(lockPath(dir), never, never)
	}

	f, err := os.OpenFile(lockPath(dir), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()

		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrBusy
		}

		return nil, err
	}

	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}

// Run is one pass. With dry nothing is run but the lists, and each name is a line: what would go and what stays and
// why. Otherwise what went is counted, logged (one event for each leftover removed, under its task, and one for the
// pass) and written into the stamp. The lines it returns are for whoever started it: all of them for a dry or hand
// run, the summary and the problems for the ticker's. A pass by the ticker (hand false) runs only when it is due,
// checked again under the lock. ctx ends the pass early: the command it is in is killed and nothing more is started.
func Run(ctx context.Context, c *crew.Crew, now time.Time, by string, hand, dry bool) ([]string, error) {
	dir := c.StateDir()
	block := BlockOf(c.Cleanup)

	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()

	p := &pass{ctx: ctx, c: c, dir: dir, now: now, by: by, dry: dry, removed: map[string]int{}}

	if !dry {
		unlock, err := lock(dir)
		if err != nil {
			return nil, err
		}
		defer unlock()

		if !hand && (!ReadStamp(dir).Due(block, now) || BeganLately(dir, now)) {
			return nil, nil
		}

		// Marked and stamped before the work: a pass that dies half way is not started again every minute. A stamp
		// that cannot be written (a full disk) does not stop the pass, which may be what makes room for it; the mark
		// on the lock file then keeps the next beats from starting it over.
		_ = os.Chtimes(lockPath(dir), now, now)

		if err := writeStamp(dir, Stamp{At: now, Block: block}); err != nil {
			p.problem("%v", err)
		}
	}

	p.run()

	summary := p.summary()

	var lines []string

	switch {
	case dry || hand:
		lines = append(lines, p.said...)
		lines = append(lines, summary)
	case p.count() > 0 || p.daily > 0 || len(p.problems) > 0:
		lines = append(lines, summary)
	}

	lines = append(lines, p.problems...)

	if !dry {
		_ = writeStamp(dir, Stamp{At: now, Block: block, Ended: time.Now(), Removed: p.removed, Daily: p.daily,
			Problems: capLines(p.problems, 20)})
		p.log(events.Event{Event: "cleanup", Detail: summary})
	}

	return lines, nil
}

type pass struct {
	ctx context.Context
	c   *crew.Crew
	dir string
	now time.Time
	by  string
	dry bool

	store    *task.Store
	tasks    map[string]task.Task
	held     map[string]string // a closed task that a task not long closed still needs: by which one
	removed  map[string]int    // by kind
	would    int               // a dry run's count of what would go
	daily    int               // daily commands that ran and exited 0
	said     []string          // one line a name, for a dry or hand run
	problems []string
}

func (p *pass) count() int {
	n := 0
	for _, k := range p.removed {
		n += k
	}

	return n
}

func (p *pass) say(format string, args ...any) { p.said = append(p.said, fmt.Sprintf(format, args...)) }

func (p *pass) problem(format string, args ...any) {
	p.problems = append(p.problems, "cleanup: "+fmt.Sprintf(format, args...))
}

func (p *pass) log(e events.Event) {
	e.TS, e.By = p.now, p.by
	_ = (&events.Log{Path: p.c.Layout().Events()}).Add(e)
}

func (p *pass) run() {
	cl := p.c.Cleanup

	if len(cl.Leftovers) > 0 && p.readTasks() {
		for _, kind := range cl.Kinds() {
			if p.ctx.Err() != nil {
				break
			}

			p.leftovers(kind, cl.Leftovers[kind])
		}
	}

	for i, cmd := range cl.Daily {
		if p.ctx.Err() != nil {
			break
		}

		if p.dry {
			p.say("daily %d: would run %s", i+1, show(cmd))

			continue
		}

		if _, err := p.exec(cmd.ExecLine(), nil); err != nil {
			p.problem("daily command %d (%s): %v", i+1, short(cmd), err)

			continue
		}

		p.daily++
		p.say("daily %d: ran %s", i+1, show(cmd))
	}

	switch {
	case errors.Is(p.ctx.Err(), context.DeadlineExceeded):
		p.problem("stopped at its %s deadline, the rest waits for the next pass", Timeout)
	case p.ctx.Err() != nil:
		p.problem("stopped by a signal, the rest waits for the next pass")
	}
}

// readTasks reads the ledger. A task file that does not read may be the task a name belongs to, and open: while
// there is one, nothing named after a task goes.
func (p *pass) readTasks() bool {
	p.store = &task.Store{Dir: p.c.Layout().Tasks(), Rename: p.c.Canonical}

	tasks, unreadable, err := p.store.ScanFiles()
	if err != nil {
		p.problem("tasks: %v; nothing named after a task is removed", err)

		return false
	}

	if len(unreadable) > 0 {
		p.problem("%d task file%s cannot be read (zmina doctor names them); nothing named after a task is removed "+
			"until that is mended", len(unreadable), plural(len(unreadable)))

		return false
	}

	p.tasks = make(map[string]task.Task, len(tasks))
	p.held = map[string]string{}

	for _, t := range tasks {
		p.tasks[t.ID] = t

		if p.longClosed(t) {
			continue
		}

		// A task that is open, waiting, parked or closed lately may still need what another one left: the task whose
		// work it goes on with (it carries that one's checkpoint or result), the task it reviews (a reject opens that
		// one again), the task whose review's findings it verifies.
		for _, kind := range []string{"result", "checkpoint"} {
			for _, id := range t.RecordSources(kind) {
				p.hold(id, t.ID)
			}
		}

		if t.Review != nil {
			p.hold(t.Review.Of, t.ID)
		}

		if t.Verify != nil {
			p.hold(t.Verify.Task, t.ID)
		}
	}

	return true
}

func (p *pass) hold(id, by string) {
	if id != "" && id != by {
		p.held[id] = by
	}
}

func closed(t task.Task) bool { return t.State == task.Done || t.State == task.Dropped }

// longClosed says t was closed the cleanup's span ago or longer.
func (p *pass) longClosed(t task.Task) bool {
	at := closedAt(t)

	return closed(t) && !at.IsZero() && !at.After(p.now) && p.now.Sub(at) >= p.c.Cleanup.AfterD()
}

// reviewDue says t was closed as done with a review that is yet to be made (auto_review): a reject opens it again.
func (p *pass) reviewDue(t task.Task) bool {
	return p.c.AutoReviewRounds() > 0 && t.State == task.Done && t.Closed != nil && t.Closed.Review != nil &&
		t.Closed.Review.Task == ""
}

// leftovers lists one kind and removes the names whose task was closed long enough ago.
func (p *pass) leftovers(kind string, l crew.TaskLeftover) {
	got, err := p.exec(l.List.ExecLine(), nil)

	switch {
	case err != nil:
		p.problem("%s: the list (%s): %v", kind, short(l.List), err)

		return
	case got.over:
		// The last name kept may be the start of a longer one, which is another task's.
		p.problem("%s: the list (%s) printed more than is read (%d bytes): nothing of this kind is removed", kind,
			short(l.List), MaxOutput)

		return
	case got.left:
		// The same: what it printed so far may end in the middle of a name.
		p.problem("%s: the list (%s) exited and left something still printing: nothing of this kind is removed", kind,
			short(l.List))

		return
	}

	names := lines(got.out)
	if len(names) > MaxNames {
		p.problem("%s: the list printed %d names, the first %d are looked at", kind, len(names), MaxNames)
		names = names[:MaxNames]
	}

	after := p.c.Cleanup.AfterD()

	for _, name := range names {
		if p.ctx.Err() != nil {
			return
		}

		n, ok := l.TaskOf(name)
		if !ok {
			continue // not a task's by its name: none of this pass's business
		}

		id := fmt.Sprintf("T-%d", n)

		t, found := p.tasks[id]

		switch at := closedAt(t); {
		case !found:
			p.say("%s %s: stays, there is no task %s here", kind, name, id)
		case !closed(t):
			p.say("%s %s: stays, %s is %s", kind, name, id, t.State)
		case at.IsZero() || at.After(p.now):
			p.say("%s %s: stays, when %s was closed is not known", kind, name, id)
		case p.now.Sub(at) < after:
			p.say("%s %s: stays, %s is %s, last changed %s ago, and it goes after %s", kind, name, id, t.State,
				age(p.now.Sub(at)), age(after))
		case p.held[id] != "":
			p.say("%s %s: stays, %s still needs what %s left", kind, name, p.held[id], id)
		case p.reviewDue(t):
			p.say("%s %s: stays, the review of %s is yet to be made", kind, name, id)
		case p.count()+p.would >= MaxRemoved:
			p.say("%s %s: waits for the next pass, one removes %d at most", kind, name, MaxRemoved)
		case p.dry:
			p.would++
			p.say("%s %s: would go, %s is %s, last changed %s ago: %s", kind, name, id, t.State, age(p.now.Sub(at)),
				strings.Join(l.RemoveLine(name), " "))
		default:
			p.remove(kind, name, t, at, l)
		}
	}
}

func (p *pass) remove(kind, name string, t task.Task, at time.Time, l crew.TaskLeftover) {
	// The ledger was read when the pass began, and a pass may take long: a task opened again since keeps its things.
	if now, err := p.store.Get(t.ID); err != nil || !closed(now) || !closedAt(now).Equal(at) {
		p.say("%s %s: stays, %s changed while the pass ran", kind, name, t.ID)

		return
	}

	env := []string{"ZMINA_TASK=" + t.ID, "ZMINA_LEFTOVER=" + name, "ZMINA_LEFTOVER_KIND=" + kind}
	if _, err := p.exec(l.RemoveLine(name), env); err != nil {
		p.problem("%s %s of %s: %v", kind, name, t.ID, err)

		return
	}

	p.removed[kind]++

	detail := fmt.Sprintf("%s %s removed: %s is %s, last changed %s ago", kind, name, t.ID, t.State, age(p.now.Sub(at)))
	p.say("%s", detail)
	p.log(events.Event{Event: "cleanup-removed", Task: t.ID, Detail: detail})
}

// closedAt is since when the task has been closed and left alone: its closure's time, or its last change when that is
// later or all there is. A closed task someone still writes to is not yet a task nobody needs.
func closedAt(t task.Task) time.Time {
	at := t.Updated
	if t.Closed != nil && t.Closed.At.After(at) {
		at = t.Closed.At
	}

	return at
}

// ran is what a command that exited 0 printed. over: it printed more than is kept. left: it exited and something it
// started still held its output when the wait for it was over; it did its work, but what it printed may not be all.
type ran struct {
	out  string
	over bool
	left bool
}

// exec runs one command of the crew file under the pass's deadline and the cleanup's own timeout, in the crew's
// directory and in a process group of its own, so a timeout ends whatever it started too. The error of a command
// that failed is its last line of stderr.
func (p *pass) exec(line, env []string) (ran, error) {
	ctx, cancel := context.WithTimeout(p.ctx, p.c.Cleanup.TimeoutD())
	defer cancel()

	cmd := exec.CommandContext(ctx, line[0], line[1:]...)
	cmd.Dir = p.dir
	cmd.Env = append(append(os.Environ(), "ZMINA_CREW="+p.c.Path), env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = WaitDelay

	stdout, stderr := &capped{max: MaxOutput}, &capped{max: MaxOutput}
	cmd.Stdout, cmd.Stderr = stdout, stderr

	err := cmd.Run()

	switch {
	case err == nil, errors.Is(err, exec.ErrWaitDelay):
		return ran{out: stdout.buf.String(), over: stdout.over, left: err != nil}, nil
	case p.ctx.Err() != nil:
		return ran{}, errors.New("stopped with the pass")
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return ran{}, fmt.Errorf("timed out after %s", p.c.Cleanup.TimeoutD())
	}

	if last := lastLine(stderr.buf.String()); last != "" {
		return ran{}, fmt.Errorf("%s (%v)", last, err)
	}

	return ran{}, err
}

// capped keeps the first max bytes written and drops the rest (over says there was a rest), so a command that prints
// without end never fills memory; it keeps accepting writes so the command is not blocked.
type capped struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (c *capped) Write(b []byte) (int, error) {
	room := c.max - c.buf.Len()
	if len(b) > room {
		c.over = true
	}

	if room > 0 {
		c.buf.Write(b[:min(room, len(b))])
	}

	return len(b), nil
}

func (p *pass) summary() string {
	var parts []string

	if n := p.count(); n > 0 {
		var kinds []string

		for _, k := range p.c.Cleanup.Kinds() {
			if p.removed[k] > 0 {
				kinds = append(kinds, fmt.Sprintf("%s %d", k, p.removed[k]))
			}
		}

		parts = append(parts, fmt.Sprintf("removed %d leftover%s of closed tasks (%s)", n, plural(n), strings.Join(kinds, ", ")))
	}

	if p.daily > 0 {
		parts = append(parts, fmt.Sprintf("ran %d daily command%s", p.daily, plural(p.daily)))
	}

	if n := len(p.problems); n > 0 {
		parts = append(parts, fmt.Sprintf("%d problem%s", n, plural(n)))
	}

	switch {
	case p.dry:
		return fmt.Sprintf("cleanup: a dry run, nothing was removed or run (%d leftover%s would go)", p.would, plural(p.would))
	case len(parts) == 0:
		return "cleanup: nothing to remove"
	}

	return "cleanup: " + strings.Join(parts, ", ")
}

// SummaryOf is a stamp said in a line, for doctor: what the last pass removed and ran.
func SummaryOf(st Stamp) string {
	n := 0
	for _, k := range st.Removed {
		n += k
	}

	return fmt.Sprintf("%d leftover%s removed, %d daily command%s ran", n, plural(n), st.Daily, plural(st.Daily))
}

func show(c crew.Command) string {
	if c.Argv != nil {
		return strings.Join(c.Argv, " ")
	}

	return strings.Join(strings.Fields(c.Shell), " ")
}

// short is the command cut for a line that says what went wrong with it.
func short(c crew.Command) string { return cut(show(c), 160) }

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}

	return s
}

// lines are the names a list printed: one a line, each once, in the list's order. A line with a space in it is one
// name, which no pattern takes: a name is never put together from a part of a line.
func lines(out string) []string {
	var names []string

	seen := map[string]bool{}

	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" && !seen[l] {
			seen[l] = true
			names = append(names, l)
		}
	}

	return names
}

func lastLine(s string) string {
	all := strings.Split(strings.TrimSpace(s), "\n")

	return cut(strings.TrimSpace(all[len(all)-1]), 200)
}

func capLines(all []string, n int) []string {
	if len(all) > n {
		return all[:n]
	}

	return all
}

func plural(n int) string {
	if n == 1 {
		return ""
	}

	return "s"
}

// age is a span the way a person reads it: 46d, 5h, 12m.
func age(d time.Duration) string {
	switch {
	case d >= 48*time.Hour:
		return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
	case d >= time.Hour:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	}

	return fmt.Sprintf("%dm", int(d/time.Minute))
}
