package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/tmux"
)

const (
	// loginWarn is how close a Claude namespace's login expiry has to be before doctor warns.
	loginWarn = 7 * 24 * time.Hour
	// askAge is how old an open ask for the owner gets before doctor names it.
	askAge = 7 * 24 * time.Hour
	// parkedAge is how old a parked item gets before doctor counts it.
	parkedAge = 14 * 24 * time.Hour
)

// loginTimeout is how long doctor waits for `claude auth status`; loginWaitDelay is how long after that it waits
// for the output pipes a child of claude still holds.
var loginTimeout, loginWaitDelay = 10 * time.Second, 2 * time.Second

// claudeAuth is what `claude auth status` prints.
type claudeAuth struct {
	LoggedIn       bool      `json:"loggedIn"`
	LoginExpiresAt time.Time `json:"loginExpiresAt"`
}

// checkLogin asks the claude binary whether the crew's namespace is logged in: a role started in a namespace that is
// not sits on the login screen and reads nothing.
func checkLogin(bin, namespace string, now time.Time, add func(name, level, format string, args ...any)) {
	ctx, cancel := context.WithTimeout(context.Background(), loginTimeout)
	defer cancel()

	// The deadline holds for what claude starts too: its process group is killed, and a child that kept stdout open
	// after claude exited is waited for loginWaitDelay at most.
	cmd := exec.CommandContext(ctx, bin, "auth", "status")
	cmd.Env = append(os.Environ(), "CLAUDE_CONFIG_DIR="+namespace)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = loginWaitDelay

	raw, err := cmd.Output()
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // what claude left running
	}

	var st claudeAuth
	if jerr := json.Unmarshal(raw, &st); jerr != nil {
		why := "its output is not the JSON it prints"
		if err != nil {
			why = err.Error()
		}

		add("login", "warn", "%s: could not tell (claude auth status: %s)", namespace, why)

		return
	}

	switch {
	case !st.LoggedIn:
		add("login", "fail", "%s is not logged in: a role starts on the login screen (CLAUDE_CONFIG_DIR=%s claude, "+
			"then /login)", namespace, namespace)
	case !st.LoginExpiresAt.IsZero() && st.LoginExpiresAt.Sub(now) < loginWarn:
		add("login", "warn", "%s: the login expires %s", namespace, st.LoginExpiresAt.Local().Format("2006-01-02 15:04"))
	case !st.LoginExpiresAt.IsZero():
		add("login", "ok", "%s · expires %s", namespace, st.LoginExpiresAt.Local().Format("2006-01-02"))
	default:
		add("login", "ok", "%s", namespace)
	}
}

// checkHygiene names what piles up while the plumbing is fine: old questions for the owner, old parked items, copies
// of the crew file, worktrees of closed tasks. Each is one line with the command that shows it. st is the saved state
// (nil when it could not be read).
func checkHygiene(c *crew.Crew, st *shift.State, now time.Time, add func(name, level, format string, args ...any)) {
	var old []string

	for _, it := range askStore(c).Pending() {
		// A decided item waits on nobody, and the list stops showing it after a week.
		// One addressed to a role (a worker's question to its lead) is not the owner's.
		if it.Kind != asks.Decided && it.ForOwner() && now.Sub(it.Created) >= askAge {
			old = append(old, it.ID)
		}
	}

	if len(old) > 0 {
		push := ""
		if c.Notify.Empty() && !c.NotifyOff() && len(c.Plugins) == 0 {
			push = "; nothing pushes them to you: notify: or plugins: in the crew file"
		}

		add("asks", "warn", "%d open for the owner over %s (%s): zmina todo ls%s", len(old), days(askAge), clipList(old), push)
	}

	old = old[:0]

	for _, it := range laterStore(c).Parked() {
		if now.Sub(it.Created) >= parkedAge {
			old = append(old, it.ID)
		}
	}

	if len(old) > 0 {
		sweep := ""
		if c.LaterSweep == nil {
			sweep = "; later_sweep: {role: " + c.Dispatcher + "} in the crew file has the ticker hand them to a role for a verdict"
		}

		add("later", "warn", "%d parked over %s (%s): take, drop or keep them, zmina later ls%s", len(old), days(parkedAge),
			clipList(old), sweep)
	}

	if copies := crewCopies(c.Path); len(copies) > 0 {
		noun := "copies"
		if len(copies) == 1 {
			noun = "copy"
		}

		add("crew", "warn", "%d %s of the crew file next to it (%s): zmina keeps the file's versions itself now "+
			"(zmina crew history lists them, --diff and --restore use them); the copies are old or hand-made, remove "+
			"them when you no longer need them", len(copies), noun, clipList(copies))
	}

	checkWorktrees(c, st, add)
	checkReview(c, add)
	checkReconcile(c, add)
	checkRules(c, add)
	checkCriteria(c, add)
	checkRank(c, add)
}

// checkRank is the crew file's rank:, when it writes one, and what orders starts by it: the priority rule, off by default, and in
// this build judged in shadow alone, never holding a start back.
func checkRank(c *crew.Crew, add func(name, level, format string, args ...any)) {
	if c.Rank == 0 {
		return
	}

	switch priorityMode(c) {
	case crew.RuleOff:
		add("rank", "ok", "rank: %s · orders no start: rules: priority is off", c.Rank)
	case crew.RuleOn:
		add("rank", "ok", "rank: %s · rules: priority on: the start after a memory shortage waits for a crew ranked before", c.Rank)
	default:
		add("rank", "ok", "rank: %s · rules: priority %s, judged in shadow: the start after a memory shortage is logged "+
			"(rule-shadow), never held back", c.Rank, c.Rules.Mode("priority"))
	}
}

// checkRules is the crew file's rules: each kind a rule decides and how it acts. Nothing when every kind is off. A kind the file sets on
// that reads as shadow (not set so by the owner's hand, demoted by his redo, or one this build does not act on) has a warning of its
// own saying why.
func checkRules(c *crew.Crew, add func(name, level, format string, args ...any)) {
	if len(c.Rules.Set()) == 0 {
		return
	}

	var acts []string

	for _, k := range c.Rules.Kinds() {
		r := readRule(c, k)
		if r.File == crew.RuleOff {
			continue
		}

		acts = append(acts, k+" "+string(r.Mode))

		if r.Mode != r.File {
			add("rules", "warn", "rules: %s on in the file, read as shadow: %s", k, r.Why)
		}
	}

	pings := ""
	if n := c.Rules.Pings(); n > 0 {
		pings = fmt.Sprintf(" · pings %d a day", n)

		if got, why := rulePings(c); why != "" {
			pings = fmt.Sprintf(" · pings %d a day", got)

			add("rules", "warn", "rules: pings %d in the file, read as 0: %s", n, why)
		}
	}

	add("rules", "ok", "rules: %s%s · on takes a yes itself (accept: into local main, never pushed or installed; crew-sync: the push "+
		"asked, signed with owner.key; seat: one more instance, taken back after %s idle; criteria:<kind>: the draft accepted, "+
		"the first ten and one of each five after to the owner as a look); shadow only measures; zmina rules report",
		strings.Join(acts, ", "), pings, age(seatBackAfter))
}

// checkReview is the crew file's auto_review: on, with who reviews, or on and doing nothing since the routes name no reviewer.
// Nothing when it is off.
func checkReview(c *crew.Crew, add func(name, level, format string, args ...any)) {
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

	add("review", "ok", "auto_review: %d %s · %s%s", c.AutoReview.Rounds, plural(c.AutoReview.Rounds, "round", "rounds"),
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
			listed[route.Family(r.Runtime, pinnedModel(r))] = true
		}
	}

	for _, name := range c.Names() {
		r, err := c.Role(name)
		if err != nil || name == c.Dispatcher {
			continue
		}

		fam := route.Family(r.Runtime, pinnedModel(r))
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

// checkReconcile is the crew file's reconcile: which parts are on and what each does. Nothing when it is off. A spare crew has no
// ticker by design, and restart and orphans are the ticker's: they never act there, which is a warning.
func checkReconcile(c *crew.Crew, add func(name, level, format string, args ...any)) {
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

// checkOrphans warns of each live session of the crew's tmux server that no role names, when reconcile: orphans is on: the ticker
// reports it once and, with orphans: down, takes it down when nothing says someone uses it. Nothing when it is off, or tmux does not answer
// (the tmux check says that).
func checkOrphans(c *crew.Crew, st *shift.State, list []tmux.SessionInfo, add func(name, level, format string, args ...any)) {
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

// checkWorktrees is the closed tasks' worktrees: with worktree_gc on the ticker sweeps them daily, and what is left
// is what the sweep keeps (unmerged work, changes), so it is not a warning; with it off they pile up until someone
// runs `zmina task gc`.
func checkWorktrees(c *crew.Crew, st *shift.State, add func(name, level, format string, args ...any)) {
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

// crewCopies are the files beside the crew file whose name starts with its own and says bak.
func crewCopies(path string) []string {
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
	all, err := taskStore(c).All()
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

// clipList is up to three items and how many more.
func clipList(items []string) string {
	if len(items) <= 3 {
		return strings.Join(items, ", ")
	}

	return fmt.Sprintf("%s and %d more", strings.Join(items[:3], ", "), len(items)-3)
}

// days is a whole number of days, as "7 days".
func days(d time.Duration) string { return fmt.Sprintf("%d days", int(d/(24*time.Hour))) }
