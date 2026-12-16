package checkup

import (
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/itemview"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/doctor"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/taskproof"
)

// checkSelfJudged is zmina doctor's self-judged section: each place this crew's file and ledger let a role judge its own case, with
// the count of open tasks it applies to. It shows and refuses nothing: a place something stands in is a warning, never a failure.
func checkSelfJudged(c *crew.Crew, add func(name, level, format string, args ...any)) {
	tasks, badTasks, err := cli.TaskStore(c).ScanFiles()
	if err != nil {
		return
	}

	// Who set what on a task written before zmina kept it is read from the log.
	taskproof.WithSetByFromLog(c, tasks)

	items, badAsks, _ := cli.AskStore(c).Scan()

	// The counts below leave out what did not read: said, so that none of them reads as the whole.
	if unread := rulework.UnreadableLedger(badTasks, badAsks); len(unread) > 0 {
		files := "files"
		if len(unread) == 1 {
			files = "file"
		}

		add("self-judged", "warn", "counts partial: %d %s did not read (%s)", len(unread), files, doctor.ClipList(unread))
	}
	lessons, _ := itemview.LessonStore(c).All()

	for _, p := range doctor.SelfJudged(c, tasks, items, lessons) {
		level, detail := "ok", p.Detail()

		switch {
		case p.Guarded != "":
			detail += " · " + p.Guarded
		case len(p.Tasks) > 0 || len(p.Items) > 0:
			level = "warn"
		}

		add("self-judged", level, "%s", detail)
	}
}
