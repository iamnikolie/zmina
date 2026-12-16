package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/task"
)

// The doctor's checks that several areas run, and the line each one adds (DoctorCheck).

// DoctorCheck is one line of the doctor's report.
type DoctorCheck struct {
	Name   string `json:"name"`
	Level  string `json:"level"` // ok, warn, fail
	Detail string `json:"detail"`
}

// ParkedAge is how old a parked item gets before doctor counts it.
const ParkedAge = 14 * 24 * time.Hour

// LookIn finds an executable the way a process with that PATH would.
func LookIn(path, name string) (string, error) {
	if strings.Contains(name, "/") {
		return exec.LookPath(name)
	}

	for _, d := range filepath.SplitList(path) {
		p := filepath.Join(d, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p, nil
		}
	}

	return "", exec.ErrNotFound
}

// A task's change in the log (ledger.Set) is its parts joined by ", ", in a fixed order: the state, on, role, note, title, project,
// url, budget, criteria, check. A note, a title, a project, a url, an "on" and a check's command are free text and may say ", criteria:
// 1" or ", check: x" themselves, so a part is read as a change of the criteria or the check only when every part before it is one
// zmina writes in words of its own. "on the owner" is not: an "on" of free text may start with those words. A line where the words could be free text's is ambiguous: it says nothing sure of who set
// them, and the setter is not known from the log after it.
var (
	criteriaPartRe = regexp.MustCompile(`^criteria(: [0-9]+| cleared)$`)
	checkPartRe    = regexp.MustCompile(`^check(: .*| cleared)$`)
	fixedPartRe    = regexp.MustCompile(`^(open|waiting|done|dropped|parked|role [^ ,]+|(title|project|url|budget) cleared|budget \$[0-9.e+]+)$`)
	mentionRe      = map[string]*regexp.Regexp{
		"criteria": regexp.MustCompile(`(^|, )criteria(: [0-9]+| cleared)(,|$)`),
		"check":    regexp.MustCompile(`(^|, )check(: | cleared(,|$))`),
	}
)

// ChangeOf says what a task's change in the log says of its criteria (what "criteria") or its check (what "check"): set (a part
// that says so, with nothing but zmina's own words before it), ambiguous (the words are there and could be a note's, a title's or
// a command's), or neither.
func ChangeOf(detail, what string) (set, ambiguous bool) {
	if !mentionRe[what].MatchString(detail) {
		return false, false
	}

	re := criteriaPartRe
	if what == "check" {
		re = checkPartRe
	}

	parts := strings.Split(detail, ", ")

	for i, part := range parts {
		if re.MatchString(part) {
			// A check's command is the last part and may hold ", " itself: what follows it is the command's. Criteria are
			// followed by nothing, or by a check.
			rest := parts[i+1:]
			if what == "criteria" && len(rest) > 0 && !checkPartRe.MatchString(strings.Join(rest, ", ")) {
				return false, true
			}

			return true, false
		}

		// The criteria come before the check, in words of zmina's own.
		if !fixedPartRe.MatchString(part) && (what != "check" || !criteriaPartRe.MatchString(part)) {
			return false, true
		}
	}

	return false, true
}

// SetByFromLog is who set t's criteria (what "criteria") or its own check (what "check") by the log, for a task written before zmina
// kept it on the task: the last change of it, else whoever made the task, when it was made with it. evs are the task's events,
// oldest first; only those before until count, when it is set (the check a closed task ran was set before the close). "" when
// they say nothing sure of it: a change after it that may have been one makes it unknown again. It is an inference from the
// log, and is shown as one.
func SetByFromLog(evs []events.Event, t task.Task, what string, until time.Time) string {
	by := ""

	for _, e := range evs {
		if e.Task != t.ID || e.Event != "task" || (!until.IsZero() && e.TS.After(until)) {
			continue
		}

		if strings.HasPrefix(e.Detail, "new: ") {
			by = e.By

			continue
		}

		switch set, ambiguous := ChangeOf(e.Detail, what); {
		case set:
			by = e.By
		case ambiguous:
			by = ""
		}
	}

	return by
}

// ClosedCheckSetBy is who set the check t's closure ran, by the log, for a closure that did not keep it. The check was set before
// that run began (Check.At, kept on the closure and copied by a close of a done task again, which runs nothing); the close's own
// change is logged after the closure is written, so the closure's time is no boundary. "" when the log says nothing sure: a run
// with no start kept, no close to done after the run, or a change that may have been of the check logged between the run's start
// and that close (a change written just before the run, whose line came after it).
func ClosedCheckSetBy(evs []events.Event, t task.Task) string {
	ran := t.Closed.Check.At
	if ran.IsZero() {
		return ""
	}

	for _, e := range evs {
		if e.Task != t.ID || e.Event != "task" || !e.TS.After(ran) {
			continue
		}

		if state, _, _ := strings.Cut(e.Detail, ", "); state == string(task.Done) {
			return SetByFromLog(evs, t, "check", ran)
		}

		if set, ambiguous := ChangeOf(e.Detail, "check"); set || ambiguous {
			return ""
		}
	}

	return ""
}

// ClosedCheckUnkept says t was closed past its own check, by a zmina that did not keep who had set it (Closure.CheckBy).
func ClosedCheckUnkept(t task.Task) bool {
	return t.Closed != nil && t.Closed.Check != nil && t.Closed.Check.Source == donecheck.FromTask && t.Closed.CheckBy == ""
}

// WithSetByFromLog fills, on the tasks given, the setter zmina did not keep (CriteriaBy, CheckBy, Closed.CheckBy) from the log, for doctor and task
// show to tell a role's own exam from a judge's on a task written before it kept them. It reads the log from the oldest of their
// creations; what it fills is not written back. It reports which tasks it filled.
func WithSetByFromLog(c *crew.Crew, tasks []task.Task) map[string]bool {
	var since time.Time

	want := map[string]bool{}

	for _, t := range tasks {
		if (len(t.Criteria) > 0 && t.CriteriaBy == "") || (t.Check != nil && t.CheckBy == "") || ClosedCheckUnkept(t) {
			want[t.ID] = true

			if since.IsZero() || t.Created.Before(since) {
				since = t.Created
			}
		}
	}

	if len(want) == 0 {
		return nil
	}

	all, err := EventLog(c).Read(events.Filter{Since: since.Add(-time.Second)})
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
			if t.CriteriaBy = SetByFromLog(byTask[t.ID], *t, "criteria", time.Time{}); t.CriteriaBy != "" {
				filled[t.ID] = true
			}
		}

		if t.Check != nil && t.CheckBy == "" {
			if t.CheckBy = SetByFromLog(byTask[t.ID], *t, "check", time.Time{}); t.CheckBy != "" {
				filled[t.ID] = true
			}
		}

		// The closure is a copy, so the task's own is not changed.
		if ClosedCheckUnkept(*t) {
			if by := ClosedCheckSetBy(byTask[t.ID], *t); by != "" {
				closed := *t.Closed
				closed.CheckBy, t.Closed = by, &closed
				filled[t.ID] = true
			}
		}
	}

	return filled
}

// HasClaudeRole reports whether a role of the crew runs Claude Code.
func HasClaudeRole(c *crew.Crew) bool {
	for _, r := range c.Roles {
		if r.IsClaude() {
			return true
		}
	}

	return false
}
