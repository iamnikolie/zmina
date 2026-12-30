package running

import (
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/plugin"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

// What a source is told of its items. A report is no event in a queue: each delivery compares what the ledger says of an item with
// what the source took last, and sends the difference, so nothing is lost to a crash or a plugin that is down, and a state that
// came and went in between is not told. A result goes before the done that follows it.

// sourceFailsMax is how many items may fail in one delivery before it stops: a plugin that is down fails them all, each at its
// whole deadline.
const sourceFailsMax = 2

// sourceHere reports whether this node is the one that speaks with the source.
func sourceHere(c *crew.Crew, src *crew.PluginSource) bool {
	at := c.SourcePlace(src)

	return src != nil && c.Runs() && (at == "" || at == c.Here)
}

// sourceReport tells a plugin's source what became of its items. A stopped shift reports all the same: what is done is done.
func (a *area) sourceReport(c *crew.Crew, pl crew.Plugin, now time.Time, caller string) []string {
	if !sourceHere(c, pl.Source) {
		return nil
	}

	var lines []string

	problem := func(format string, args ...any) {
		line := fmt.Sprintf(format, args...)
		lines = append(lines, "plugin "+pl.Name+": "+line)
		pluginProblem(c, caller, pl.Name, line)
	}

	path := c.Layout().PluginSource(pl.Name)

	st, err := plugin.LoadSource(path)
	if err != nil || len(st.Items) == 0 {
		return nil // sourcePull says what does not read
	}

	// A program that is not there is a mistake of the setup: no try is spent, and plugin ls and doctor say it.
	prog, err := plugin.Resolve(pl, c.Layout().Dir)
	if err != nil {
		return nil
	}

	tasks, _, err := cli.TaskStore(c).ScanFiles()
	if err != nil {
		problem("no report: %v", err)

		return lines
	}

	byID := make(map[string]task.Task, len(tasks))
	for _, t := range tasks {
		byID[t.ID] = t
	}

	pending := func(t task.Task) bool {
		ok, err := a.reviewPending(t)

		return err != nil || ok
	}

	sent, failed := 0, 0

	for _, id := range st.ReportOrder() {
		e := st.Items[id]

		for sent < plugin.MaxPerBeat && failed < sourceFailsMax && !e.Next.After(now) {
			t, known := byID[e.Task]
			if e.Task != "" && !known {
				break // its file is gone or does not read: nothing is known to tell
			}

			rep, ok := sourceNext(c, id, e, t, pending)
			if !ok {
				break
			}

			// The number is kept before the run: a report that may have been taken is never sent again under another, nor another
			// under it.
			ev, err := rep.event(c, id, e.Try(rep.key), t)
			if serr := st.Save(path); serr != nil {
				problem("not saved, so not reported: %v", serr)

				return lines
			}

			var res plugin.Result

			if err == nil {
				res = plugin.Exec(plugin.Spec{Program: prog, Dir: c.Dir, Stdin: plugin.JSONLine(ev), Timeout: pl.TimeoutD(),
					Env: plugin.Env(os.Environ(), pl.Name, rep.kind, c.Path)})
				if !res.OK() {
					err = errors.New(res.Reason(pl.TimeoutD()))
				}
			}

			sent++

			what := shift.QuoteN(id, 80) + " " + rep.words()

			if err != nil {
				failed++

				e.Fail(now, err.Error())
				problem("%s not reported, tried again later: %v", what, err)
			} else {
				e.Took()
				sourceLog(c, caller, "source-told", e.Task, pl.Name+" "+what)
				lines = append(lines, "plugin "+pl.Name+": "+what+" reported")
			}

			if serr := st.Save(path); serr != nil {
				problem("not saved: %v", serr)

				return lines
			}
		}
	}

	return lines
}

// reviewPending reports whether the crew's review loop has the task's review in hand.
func (a *area) reviewPending(t task.Task) (pending bool, err error) {
	err = a.ReadState(func(s *shift.Shift) error {
		pending, err = a.Ledger(s).ReviewPending(t)

		return err
	})

	return pending, err
}

// sourceNote is a report that is due: which event, the key it is known by once taken, and, of a work, the state.
type sourceNote struct {
	kind, key, state, on, reason string
	at                           time.Time
}

func (r sourceNote) words() string {
	if r.kind == plugin.SourceResult {
		return "result"
	}

	return strings.TrimSpace(r.state + " " + cmp.Or(r.on, r.reason))
}

// sourceNext is the next report due of an item, false when the source knows all there is: that it was taken comes first, a result
// before the done it belongs to.
func sourceNext(c *crew.Crew, id string, e *plugin.SourceEntry, t task.Task, pending func(task.Task) bool) (sourceNote, bool) {
	if e.Lost {
		return sourceNote{}, false
	}

	if e.Task == "" {
		switch {
		case e.Ask != "":
			return due(e, sourceNote{state: plugin.WorkAsked, at: e.At})
		case e.Refused == plugin.RefusedCancelled:
			return due(e, sourceNote{state: plugin.WorkDropped, at: e.At})
		}

		return due(e, sourceNote{state: plugin.WorkRefused, reason: e.Refused, at: e.At})
	}

	if !e.Taken {
		return due(e, sourceNote{state: plugin.WorkTaken, at: e.At})
	}

	at := t.StateAt
	if at.IsZero() {
		at = t.Updated
	}

	r := sourceNote{at: at}

	switch t.State {
	case task.Open:
		r.state = plugin.WorkTaken
		if d := t.Delivery; d != nil && !d.AcceptedAt.IsZero() {
			r.state = plugin.WorkStarted
			if d.AcceptedAt.After(at) {
				r.at = d.AcceptedAt
			}
		}
	case task.Waiting:
		r.state, r.on = plugin.WorkWaiting, "owner"

		if t.WaitsForPace() {
			r.on = "pace"
		} else if c.OnOthers(t.On) {
			r.on = "other"
		}
	case task.Done:
		key := resultKey(t)
		fresh := key != "" && key != e.ToldResult
		r.state = plugin.WorkDone

		// Told whole already: whether a review goes on is not asked, which reads the ledger, once a beat for every item there ever was.
		if done, news := due(e, r); !news && !fresh {
			return done, false
		}

		switch {
		case pending(t):
			r.state = plugin.WorkReview
		case fresh:
			return sourceNote{kind: plugin.SourceResult, key: key, at: at}, true
		}
	case task.Dropped:
		r.state = plugin.WorkDropped
	case task.Parked:
		r.state = plugin.WorkParked
	default:
		return r, false // a state of a newer zmina
	}

	return due(e, r)
}

// due makes a work of r, and says whether the source has yet to hear it.
func due(e *plugin.SourceEntry, r sourceNote) (sourceNote, bool) {
	r.kind = plugin.Work
	r.key = strings.Join([]string{r.state, r.on, r.reason}, "|")

	return r, r.key != e.Told
}

// resultKey names what a closed task hands over: its result's revision, else its closing note; empty for neither.
func resultKey(t task.Task) string {
	switch {
	case t.Result != nil:
		return t.Result.Revision
	case t.Closed != nil && strings.TrimSpace(t.Closed.Note) != "":
		return fmt.Sprintf("note:%x", sha256.Sum256([]byte(t.Closed.Note)))
	}

	return ""
}

// event is the report as it is sent under seq.
func (r sourceNote) event(c *crew.Crew, id string, seq int, t task.Task) (any, error) {
	at := r.at.UTC().Format(time.RFC3339)

	if r.kind == plugin.Work {
		return plugin.WorkEvent{V: plugin.Version, Event: plugin.Work, ID: id, Seq: seq, Task: t.ID, State: r.state, Role: t.Role, At: at,
			On: r.on, Reason: r.reason}, nil
	}

	ev := plugin.ResultEvent{V: plugin.Version, Event: plugin.SourceResult, ID: id, Seq: seq, Task: t.ID, URL: t.URL, Refs: slices.Clone(t.Refs), At: at}
	if t.Closed != nil {
		ev.Note = shift.MaskTags(t.Closed.Note)
	}

	if t.Result != nil {
		doc, err := record.Load(c.Layout().Dir, "result", cmp.Or(t.Result.Task, t.ID), t.Result.Revision)
		if err != nil {
			return nil, fmt.Errorf("its result does not read: %w", err)
		}

		ev.Revision, ev.Sections = t.Result.Revision, make(map[string]string, len(doc.Values))
		for name, text := range doc.Values {
			ev.Sections[name] = shift.MaskTags(text)
		}
	}

	return ev, nil
}
