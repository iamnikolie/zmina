package cmd

import (
	"regexp"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/task"
)

// What a task's change says in the log (ledger.Set) of its criteria and its check: `criteria: 2`, `criteria cleared`, `check:
// make test`, `check cleared`, among the other changes, joined by ", ".
var (
	criteriaSetRe = regexp.MustCompile(`(?:^|, )criteria(?:: [0-9]+| cleared)(?:,|$)`)
	checkSetRe    = regexp.MustCompile(`(?:^|, )check(?:: | cleared(?:,|$))`)
)

// setByFromLog is who set t's criteria (what "criteria") or its own check (what "check") by the log, for a task written before zmina
// kept it on the task: the last change of it, else whoever made the task, when it was made with it. evs are the task's events,
// oldest first; "" when they say nothing of it. It is an inference from the log, and is shown as one.
func setByFromLog(evs []events.Event, t task.Task, what string) string {
	re := criteriaSetRe
	if what == "check" {
		re = checkSetRe
	}

	by := ""

	for _, e := range evs {
		if e.Task != t.ID || e.Event != "task" {
			continue
		}

		switch {
		case strings.HasPrefix(e.Detail, "new: "):
			by = e.By
		case re.MatchString(e.Detail):
			by = e.By
		}
	}

	return by
}

// withSetByFromLog fills, on the tasks given, the setter zmina did not keep (CriteriaBy, CheckBy) from the log, for doctor and task
// show to tell a role's own exam from a judge's on a task written before it kept them. It reads the log from the oldest of their
// creations; what it fills is not written back. It reports which tasks it filled.
func withSetByFromLog(c *crew.Crew, tasks []task.Task) map[string]bool {
	var since time.Time

	want := map[string]bool{}

	for _, t := range tasks {
		if (len(t.Criteria) > 0 && t.CriteriaBy == "") || (t.Check != nil && t.CheckBy == "") {
			want[t.ID] = true

			if since.IsZero() || t.Created.Before(since) {
				since = t.Created
			}
		}
	}

	if len(want) == 0 {
		return nil
	}

	all, err := eventLog(c).Read(events.Filter{Since: since.Add(-time.Second)})
	if err != nil {
		return nil
	}

	byTask := map[string][]events.Event{}

	for _, e := range all {
		if want[e.Task] {
			byTask[e.Task] = append(byTask[e.Task], e)
		}
	}

	filled := map[string]bool{}

	for i := range tasks {
		t := &tasks[i]
		if !want[t.ID] {
			continue
		}

		if len(t.Criteria) > 0 && t.CriteriaBy == "" {
			if t.CriteriaBy = setByFromLog(byTask[t.ID], *t, "criteria"); t.CriteriaBy != "" {
				filled[t.ID] = true
			}
		}

		if t.Check != nil && t.CheckBy == "" {
			if t.CheckBy = setByFromLog(byTask[t.ID], *t, "check"); t.CheckBy != "" {
				filled[t.ID] = true
			}
		}
	}

	return filled
}
