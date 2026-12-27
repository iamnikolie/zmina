package doctor

import (
	"context"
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
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/txt"
)

// LoginWarn is how close a Claude namespace's login expiry has to be before doctor warns, and the ticker puts it on the owner's todo.
const LoginWarn = 7 * 24 * time.Hour

// LoginSoon is how close the expiry has to be before the item is a decide: it reaches the owner at once and is told again,
// where the week before it only stood on his todo. Two days, so that the second telling comes a day before the roles stop.
const LoginSoon = 2 * 24 * time.Hour

// LoginTimeout is how long doctor waits for `claude auth status`; LoginWaitDelay is how long after that it waits
// for the output pipes a child of claude still holds.
var LoginTimeout, LoginWaitDelay = 10 * time.Second, 2 * time.Second

// Login is what `claude auth status` printed.
type Login struct {
	LoggedIn       bool      `json:"loggedIn"`
	LoginExpiresAt time.Time `json:"loginExpiresAt"`
}

// ReadLogin asks the claude binary whether the crew's namespace is logged in, and until when. An error is that it could not
// tell: its output was not the JSON it prints.
func ReadLogin(bin, namespace string) (Login, error) {
	ctx, cancel := context.WithTimeout(context.Background(), LoginTimeout)
	defer cancel()

	// The deadline holds for what claude starts too: its process group is killed, and a child that kept stdout open
	// after claude exited is waited for LoginWaitDelay at most.
	cmd := exec.CommandContext(ctx, bin, "auth", "status")
	cmd.Env = append(os.Environ(), "CLAUDE_CONFIG_DIR="+namespace)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = LoginWaitDelay

	raw, err := cmd.Output()
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // what claude left running
	}

	var st Login
	if jerr := json.Unmarshal(raw, &st); jerr != nil {
		why := "its output is not the JSON it prints"
		if err != nil {
			why = err.Error()
		}

		return Login{}, errors.New(why)
	}

	return st, nil
}

// CheckLogin asks the claude binary whether the crew's namespace is logged in: a role started in a namespace that is
// not sits on the login screen and reads nothing.
func CheckLogin(bin, namespace string, now time.Time, add func(name, level, format string, args ...any)) {
	st, err := ReadLogin(bin, namespace)
	if err != nil {
		add("login", "warn", "%s: could not tell (claude auth status: %s)", namespace, err)

		return
	}

	switch {
	case !st.LoggedIn:
		add("login", "fail", "%s is not logged in: a role starts on the login screen (CLAUDE_CONFIG_DIR=%s claude, "+
			"then /login)", namespace, namespace)
	case !st.LoginExpiresAt.IsZero() && st.LoginExpiresAt.Sub(now) < LoginWarn:
		add("login", "warn", "%s: the login expires %s", namespace, st.LoginExpiresAt.Local().Format("2006-01-02 15:04"))
	case !st.LoginExpiresAt.IsZero():
		add("login", "ok", "%s · expires %s", namespace, st.LoginExpiresAt.Local().Format("2006-01-02"))
	default:
		add("login", "ok", "%s", namespace)
	}
}

// CheckReview is the crew file's auto_review: on, with who reviews, or on and doing nothing since the routes name no reviewer.
// Nothing when it is off.
func CheckReview(c *crew.Crew, add func(name, level, format string, args ...any)) {
	if c.AutoReview.Rounds == 0 {
		return
	}

	rule, ok := c.ReviewRule()
	if !ok {
		add("review", "warn", "auto_review is on and routes has no review rule: it does nothing")

		return
	}

	var who []string

	if rule.First != "" {
		who = append(who, "first "+rule.First)
	}

	if len(rule.Again) > 0 {
		who = append(who, "again "+strings.Join(rule.Again, ", "))
	}

	verify := ""
	if c.AutoReview.Verify {
		verify = " · verify on (a reject's findings are checked by another seat of the rule before the author gets them)"
	}

	if rule.SameFamily {
		verify += " · same_family on (a separate seat of the author's model family may review)"
	}
	if p := c.AutoReview.Plant; p > 0 {
		verify += fmt.Sprintf(" · plant 1 in %d (a round-1 review reads a copy with a known defect; the catches are scored in zmina usage)", p)
	}
	if n := c.AutoReview.Sample; n > 0 {
		verify += fmt.Sprintf(" · sample 1 in %d (a trusted role's work gets one round; 1 in %d of it a deep check on the full rounds)", n, n)
	}

	add("review", "ok", "auto_review: %d %s · %s%s", c.AutoReview.Rounds, txt.Plural(c.AutoReview.Rounds, "round", "rounds"),
		strings.Join(who, ", "), verify)

	// The verifier is a seat of the rule that is neither the reviewer nor the author: a rule of one seat has none.
	seats := map[string]bool{}
	for _, name := range append([]string{rule.First}, rule.Again...) {
		if name != "" {
			seats[route.Base(name)] = true
		}
	}

	if c.AutoReview.Verify && len(seats) < 2 {
		add("review", "warn", "auto_review verify is on and the review rule names one seat: no seat verifies, every reject's findings go unverified")
	}

	// With same_family any seat of the rule but the author reviews: only a role the rule names alone waits for a reviewer.
	if rule.SameFamily {
		for _, name := range c.Names() {
			if name != c.Dispatcher && len(seats) == 1 && seats[name] {
				add("review", "warn", "the review rule names only %s: its own work waits for a reviewer", name)
			}
		}

		return
	}

	// A review goes to another model family than its author's: a role whose family is the only one the rule's seats run (or
	// that they do not run at all) has its work unreviewed, waiting.
	listed := map[string]bool{}

	for _, name := range append([]string{rule.First}, rule.Again...) {
		if r, err := c.Role(route.Base(name)); err == nil {
			listed[route.Family(r.Runtime, crew.PinnedModel(r))] = true
		}
	}

	for _, name := range c.Names() {
		r, err := c.Role(name)
		if err != nil || name == c.Dispatcher {
			continue
		}

		fam := route.Family(r.Runtime, crew.PinnedModel(r))
		if !listsOther(listed, fam) {
			add("review", "warn", "the review rule lists no seat of another family than %s: work by %s (%s) waits for a reviewer", fam,
				name, fam)

			return
		}
	}
}

// listsOther is whether the families listed hold one a review of fam's work may go to: any other than fam.
func listsOther(listed map[string]bool, fam string) bool {
	for f := range listed {
		if f != fam {
			return true
		}
	}

	return false
}

// CheckReconcile is the crew file's reconcile: which parts are on and what each does. Nothing when it is off. A spare crew has no
// ticker by design, and restart and orphans are the ticker's: they never act there, which is a warning.
func CheckReconcile(c *crew.Crew, add func(name, level, format string, args ...any)) {
	r := c.Reconcile
	if !r.On() {
		return
	}

	var parts []string

	if r.Assign {
		parts = append(parts, "assign (a task, or a line from the owner or the dispatcher, starts a seat that is down)")
	}

	if r.Restart {
		parts = append(parts, fmt.Sprintf("restart (a seat that holds an open task is started again; %d failed starts in a row mark it broken)", r.MaxTries()))
	}

	if mode := r.OrphanMode(); mode != crew.OrphansOff {
		text := "orphans: " + mode + " (a session no role names is reported once"
		if mode == crew.OrphansDown {
			text += ", and taken down when nothing says it is used"
		}

		parts = append(parts, text+")")
	}

	add("reconcile", "ok", "reconcile: %s", strings.Join(parts, " · "))

	if c.Spare && (r.Restart || r.OrphanMode() != crew.OrphansOff) {
		add("reconcile", "warn", "this is a spare crew (spare: true): it has no ticker by design, and restart and orphans are the ticker's, so they never act here")
	}
}

// CheckOrphans warns of each live session of the crew's tmux server that no role names, when reconcile: orphans is on: the ticker
// reports it once and, with orphans: down, takes it down when nothing says someone uses it. Nothing when it is off, or tmux does not answer
// (the tmux check says that).
func CheckOrphans(c *crew.Crew, st *shift.State, list []tmux.SessionInfo, add func(name, level, format string, args ...any)) {
	mode := c.Reconcile.OrphanMode()
	if mode == crew.OrphansOff {
		return
	}

	if st == nil {
		st = shift.NewState()
	}

	s := &shift.Shift{Crew: c, State: st}

	for _, o := range s.Orphans(list) {
		who := "started by this crew's zmina"
		if !o.Tagged {
			who = "not proven to be this crew's: left alone"
		}

		what := "reported by the ticker, once"
		if mode == crew.OrphansDown && o.Tagged {
			what = "taken down by the ticker once it is idle with nothing queued and no terminal attached"
		}

		add("orphans", "warn", "%s: a tmux session no role of the crew file names (%s; %s): zmina attach %s", o.Name, who, what, o.Name)
	}
}

// CheckWorktrees is the closed tasks' worktrees: with worktree_gc on the ticker sweeps them daily, and what is left
// is what the sweep keeps (unmerged work, changes), so it is not a warning; with it off they pile up until someone
// runs `zmina task gc`.
func CheckWorktrees(c *crew.Crew, st *shift.State, add func(name, level, format string, args ...any)) {
	n := closedWorktrees(c)

	if !c.WorktreeGCOn() {
		if n > 0 {
			add("worktrees", "warn", "%d closed tasks keep their worktree: zmina task gc --dry-run; "+
				"worktree_gc: daily in the crew file has the ticker remove the merged ones once a day", n)
		}

		return
	}

	last := "no sweep yet"
	if st != nil && !st.WorktreeGCAt.IsZero() {
		last = "last sweep " + st.WorktreeGCAt.In(c.Location()).Format("2006-01-02 15:04")
	}

	if n > 0 {
		add("worktrees", "ok", "worktree_gc: daily · %s · %d closed tasks still keep theirs (unmerged or with changes: "+
			"zmina task gc --dry-run)", last, n)

		return
	}

	add("worktrees", "ok", "worktree_gc: daily · %s", last)
}

// CrewCopies are the files beside the crew file whose name starts with its own and says bak.
func CrewCopies(path string) []string {
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return nil
	}

	base := filepath.Base(path)

	var out []string

	for _, e := range entries {
		if n := e.Name(); n != base && strings.HasPrefix(n, base+".") && strings.Contains(n, "bak") {
			out = append(out, n)
		}
	}

	return out
}

// closedWorktrees counts done, dropped or parked tasks whose worktree is still on disk.
func closedWorktrees(c *crew.Crew) int {
	all, err := (&task.Store{Dir: c.Layout().Tasks(), Rename: c.Canonical}).All()
	if err != nil {
		return 0
	}

	n := 0

	for _, t := range all {
		if t.Worktree == "" || t.State.Active() {
			continue
		}

		if st, err := os.Stat(t.Worktree); err == nil && st.IsDir() {
			n++
		}
	}

	return n
}

// ClipList is up to three items and how many more.
func ClipList(items []string) string {
	if len(items) <= 3 {
		return strings.Join(items, ", ")
	}

	return fmt.Sprintf("%s and %d more", strings.Join(items[:3], ", "), len(items)-3)
}
