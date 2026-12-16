package itemview

import (
	"fmt"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/task"
)

// AfterMergeWhen is when a check after merge runs, in words: `24h after the merge`, `2d after the deploy web`.
func AfterMergeWhen(am task.AfterMerge) string {
	after := "the merge"
	if am.Deploy != "" {
		after = "the deploy " + am.Deploy
	}

	return cli.SpanText(am.Span()) + " after " + after
}

// AfterMergeWords is a check after merge in one line: `T-4: after merge, 1d after the merge: make probe · waits for the merge ·
// set by dispatcher (lead)`. A check the task's own role set is its author's exam of its own work: it is marked self-set, and
// its pass is shown as the author's own word, not as verified.
func AfterMergeWords(t task.Task, am task.AfterMerge, c *crew.Crew) string {
	state := am.State(c.Location())
	self := ledger.SelfSet(am.By, t.Role, c.Dispatcher)

	if self && am.Ran != nil && am.Ran.Passed() {
		state += " (self-set: the author's own check, not verified)"
	}

	return fmt.Sprintf("%s: after merge, %s: %s · %s · set by %s", t.ID, AfterMergeWhen(am), donecheck.Line(am.Check.Run), state,
		ledger.SetterWords(am.By, t.Role, c.Dispatcher))
}
