package cmd

import (
	"fmt"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/doctor"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
)

const (
	// askAge is how old an open ask for the owner gets before doctor names it.
	askAge = 7 * 24 * time.Hour
	// parkedAge is how old a parked item gets before doctor counts it.
	parkedAge = 14 * 24 * time.Hour
)

// checkHygiene names what piles up while the plumbing is fine: old questions for the owner, old parked items, copies
// of the crew file, worktrees of closed tasks. Each is one line with the command that shows it. st is the saved state
// (nil when it could not be read).
func checkHygiene(c *crew.Crew, st *shift.State, now time.Time, add func(name, level, format string, args ...any)) {
	var old []string

	for _, it := range cli.AskStore(c).Pending() {
		// A decided item waits on nobody, and the list stops showing it after a week.
		// One addressed to a role (a worker's question to its lead) is not the owner's.
		if it.Kind != asks.Decided && !it.CompletionNotice() && it.ForOwner() && now.Sub(it.Created) >= askAge {
			old = append(old, it.ID)
		}
	}

	if len(old) > 0 {
		push := ""
		if c.Notify.Empty() && !c.NotifyOff() && len(c.Plugins) == 0 {
			push = "; nothing pushes them to you: notify: or plugins: in the crew file"
		}

		add("asks", "warn", "%d open for the owner over %s (%s): zmina todo ls%s", len(old), txt.Days(askAge), doctor.ClipList(old), push)
	}

	old = old[:0]

	for _, it := range cli.LaterStore(c).Parked() {
		if now.Sub(it.Created) >= parkedAge {
			old = append(old, it.ID)
		}
	}

	if len(old) > 0 {
		sweep := ""
		if c.LaterSweep == nil {
			sweep = "; later_sweep: {role: " + c.Dispatcher + "} in the crew file has the ticker hand them to a role for a verdict"
		}

		add("later", "warn", "%d parked over %s (%s): take, drop or keep them, zmina later ls%s", len(old), txt.Days(parkedAge),
			doctor.ClipList(old), sweep)
	}

	if copies := doctor.CrewCopies(c.Path); len(copies) > 0 {
		noun := "copies"
		if len(copies) == 1 {
			noun = "copy"
		}

		add("crew", "warn", "%d %s of the crew file next to it (%s): zmina keeps the file's versions itself now "+
			"(zmina crew history lists them, --diff and --restore use them); the copies are old or hand-made, remove "+
			"them when you no longer need them", len(copies), noun, doctor.ClipList(copies))
	}

	doctor.CheckWorktrees(c, st, add)
	doctor.CheckReview(c, add)
	doctor.CheckReconcile(c, add)
	checkRules(c, add)
	rulework.CheckCriteria(c, add)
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
		r := rulework.ReadRule(c, k)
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

		if got, why := rulework.RulePings(c); why != "" {
			pings = fmt.Sprintf(" · pings %d a day", got)

			add("rules", "warn", "rules: pings %d in the file, read as 0: %s", n, why)
		}
	}

	add("rules", "ok", "rules: %s%s · on takes a yes itself (accept: into local main, never pushed or installed; crew-sync: the push "+
		"asked, signed with owner.key; seat: one more instance, taken back after %s idle; criteria:<kind>: the draft accepted, "+
		"the first ten and one of each five after to the owner as a look); shadow only measures; zmina rules report",
		strings.Join(acts, ", "), pings, txt.Age(rulework.SeatBackAfter))
}
