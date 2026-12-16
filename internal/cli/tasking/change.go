package tasking

import (
	"github.com/iamnikolie/zmina/internal/cli/ops/delivery"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/spf13/cobra"
)

// taskChange is the flags of set, done and drop.
type taskChange struct {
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

func (o *taskChange) flags(c *cobra.Command, withRole bool) {
	delivery.HandoffFlag(c, &o.Handoff)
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
