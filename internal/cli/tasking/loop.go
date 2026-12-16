package tasking

import (
	"fmt"
	"time"

	"github.com/iamnikolie/zmina/internal/task"
)

// loopWords is what the merge loop did with a task, for task show: `gate red at 1a2b3c4d5e (27 Nov 14:00): why`, `merged
// 9f8e7d6c5b into main (…); install by hand`.
func loopWords(l task.Loop, loc *time.Location) string {
	at := func(t time.Time) string { return t.In(loc).Format("2 Jan 15:04") }
	short := func(sha string) string { return sha[:min(len(sha), 10)] }

	if l.Merge == "" {
		w := fmt.Sprintf("gate %s at %s (%s)", l.Gate, short(l.Head), at(l.GateAt))
		if l.Why != "" {
			w += ": " + l.Why
		}

		if l.Ask != "" {
			w += "; the second in a row, " + l.Ask + " for the owner"
		}

		return w
	}

	return fmt.Sprintf("merged %s into main (%s, make verify green); install by hand", short(l.Merge), at(l.Merged))
}
