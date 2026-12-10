package workops

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/work"
)

// FarYes checks that ask is the owner's own yes for a write to the far work ref (rule b): about that work (the ask's, or a work of its
// task), closed with yes or his words by the owner himself (his hand, the cockpit, a plugin in his voice; not entered by a session of
// another crew), and not spent on a write already.
func FarYes(ref work.Ref, ask asks.Ask, tasks *task.Store, log *events.Log) error {
	about := ask.Work != "" && work.SameRef(ask.Work, ref.String())
	if !about && ask.Task != "" {
		if t, err := tasks.Get(ask.Task); err == nil {
			for _, r := range t.Works {
				about = about || work.SameRef(r, ref.String())
			}
		}
	}

	switch {
	case !about:
		return fmt.Errorf("%s is not about %s", ask.ID, ref)
	case ask.Open():
		return fmt.Errorf("%s is not answered yet", ask.ID)
	case ask.State != asks.Yes && ask.State != asks.Answered:
		return fmt.Errorf("%s was closed as %s, not a yes", ask.ID, ask.State)
	}

	if _, entered, ok := strings.Cut(ask.ClosedBy, ", entered by "); ok {
		return fmt.Errorf("%s was entered by %s, not the owner's own answer", ask.ID, entered)
	}

	if by := ask.ClosedBy; by != "owner" && by != "ui" && !strings.HasPrefix(by, "plugin ") {
		return fmt.Errorf("%s was answered by %s, not by the owner", ask.ID, txt.Or(by, "zmina"))
	}

	evs, err := log.Read(events.Filter{Since: ask.Created})
	if err != nil {
		return err
	}

	for _, e := range evs {
		m := farSpent.FindStringSubmatch(e.Detail)
		if e.Event == "work-far" && m != nil && m[3] == ask.ID {
			return fmt.Errorf("%s was the yes for %s %s already: one yes, one write; ask again", ask.ID, m[1], farWorkAction[m[2]])
		}
	}

	return nil
}

// farSpent reads a work-far event's line: the far work, what was done to it, and the yes it was done on.
var farSpent = regexp.MustCompile(`^(\S+) (done|dropped|reopened)(?: already)?, receipt from \S+, on the owner's yes \((A-\d+)\)$`)

// farWorkAction is the verb of a work-far event's word.
var farWorkAction = map[string]string{"done": mesh.WorkDone, "dropped": mesh.WorkDrop, "reopened": mesh.WorkReopen}

// FarWorkWord is a work-far event's word for what was done: done, dropped, reopened, and already when the work was so before.
func FarWorkWord(action string, already bool) string {
	w := map[string]string{mesh.WorkDone: "done", mesh.WorkDrop: "dropped", mesh.WorkReopen: "reopened"}[action]
	if already {
		w += " already"
	}

	return w
}
