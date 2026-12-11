package workops

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/usage"
	"github.com/iamnikolie/zmina/internal/work"
)

// workBudgetEvery is how often the beat reads what the works with a budget cost: it reads the roles' transcripts.
const workBudgetEvery = 30 * time.Minute

// LimitAskFor asks the owner about work w: a decision of the work, which holds it waiting on him until answered.
func LimitAskFor(s *shift.Shift, w work.Work, kind, title, text string) {
	ask, err := s.Asks.Add(asks.Ask{Kind: asks.Decision, Role: "zmina", By: "zmina work", Work: w.ID, Project: w.Project,
		Title: title, Text: text + "\n\nWork " + w.ID + ": " + w.Title + " (zmina work show " + w.ID + ")", Class: asks.Decide}, s.Now())
	if err != nil {
		s.Log("", "work-failed", w.ID, "ask not made: "+err.Error())

		return
	}

	s.Log("", "work", w.ID, fmt.Sprintf("to the owner (%s): %s, %s", kind, title, ask.ID))
}

// Costs is what each work with a budget cost so far: the turns of its steps, read once since the oldest of them; nil when
// the prices or the transcripts cannot be read. It is read at most every workBudgetEvery (the beat's marker).
func Costs(s *shift.Shift, b *work.Book, now time.Time, crewKey func() string) map[string]cost.Row {
	out := map[string]cost.Row{}

	marker := filepath.Join(s.Crew.Layout().Works(), ".costs")
	if fi, err := os.Stat(marker); err == nil && now.Sub(fi.ModTime()) < workBudgetEvery {
		return out
	}

	_ = fsx.WriteFile(marker, []byte(now.UTC().Format(time.RFC3339)+"\n"), 0o600)

	prices, err := cost.Load(crew.ExpandHome("~/.zmina/prices.json"))
	if err != nil {
		return out
	}

	since := now
	ids := map[string][]string{}

	for _, w := range b.Works {
		if !w.State.Open() || w.Budget <= 0 {
			continue
		}

		for _, t := range b.Steps(w.ID) {
			ids[w.ID] = append(ids[w.ID], t.ID)
			if t.Created.Before(since) {
				since = t.Created
			}
		}
	}

	if len(ids) == 0 {
		return out
	}

	cells, _ := usage.Cells([]usage.Crew{{Key: crewKey(), Path: s.Crew.Path}}, "", since.Add(-time.Minute), prices)

	by := map[string][]cost.Cell{}
	for _, c := range cells {
		by[c.Task] = append(by[c.Task], c)
	}

	for w, tasks := range ids {
		var cs []cost.Cell
		for _, id := range tasks {
			cs = append(cs, by[id]...)
		}

		out[w] = cost.Total(cs)
	}

	return out
}

// Delivered tells the owner a work of his is done: a look in todo with the done check and what the last step handed over
// (its summary and where the result is). A part of another work of this crew is told with that work, not on its own.
func Delivered(s *shift.Shift, b *work.Book, w work.Work) {
	if !b.Top(w) {
		return
	}

	text := "Done check: " + w.DoneWhen

	if last := LastHandoff(s, b.Steps(w.ID)); last != nil {
		for _, k := range []string{"summary", "artifacts", "remaining"} {
			if v := strings.TrimSpace(last.Values[k]); v != "" {
				text += "\n" + k + ": " + v
			}
		}
	}

	text += "\n\nzmina work show " + w.ID

	// A work done is a notice, not a question: it waits on the owner's list, and no plugin is told of it.
	ask, err := s.Asks.Add(asks.Ask{Kind: asks.Check, Class: asks.Look, Role: "zmina", By: "zmina work", Work: w.ID,
		Project: w.Project, Title: "Done: " + w.Title, Text: text, Quiet: true}, s.Now())
	if err != nil {
		s.Log("", "work-failed", w.ID, "done not told: "+err.Error())

		return
	}

	s.Log("", "work", w.ID, "told the owner it is done, "+ask.ID)
}

// LastHandoff is the result of the step closed last that saved one, nil when none did.
func LastHandoff(s *shift.Shift, steps []task.Task) *record.Document {
	var last *task.Task

	for i, t := range steps {
		if t.Result == nil || t.Closed == nil {
			continue
		}

		if last == nil || t.Closed.At.After(last.Closed.At) {
			last = &steps[i]
		}
	}

	if last == nil {
		return nil
	}

	d, err := record.Load(s.Crew.StateDir(), "result", last.ID, last.Result.Revision)
	if err != nil {
		return nil
	}

	return &d
}

// OwnerQuestions are the open asks to the owner that name a work, the first of each work's.
func OwnerQuestions(c *crew.Crew) map[string]string {
	all, _, _ := (&asks.Store{Dir: c.Layout().Asks(), Rename: c.Canonical}).Scan()
	out := map[string]string{}

	for _, it := range all {
		if it.Work == "" || it.To != "" || !it.Open() || it.Looks() {
			continue
		}

		if _, ok := out[it.Work]; !ok {
			out[it.Work] = strings.TrimSpace(txt.Or(it.Title, it.Text))
		}
	}

	return out
}

// Stuck is a work the beat found stood still past its span, with what it is now, the key of its stall (work.StuckKey), when
// it last moved (work.LastMove) and how long it has stood.
type Stuck struct {
	Work   work.Work
	Status work.Status
	Key    string
	Since  time.Time
	For    time.Duration
}

// StuckAsked is, for each work an open question about stuck works lists (asks.Ask.Stuck), when the newest such question was
// made. A question made after the work last moved asks about its stall already; one made before it asked about an earlier
// stall, and the work moved since.
func StuckAsked(c *crew.Crew) map[string]time.Time {
	all, _, _ := (&asks.Store{Dir: c.Layout().Asks(), Rename: c.Canonical}).Scan()
	out := map[string]time.Time{}

	for _, it := range all {
		if !it.Open() {
			continue
		}

		for _, id := range it.Stuck {
			if it.Created.After(out[id]) {
				out[id] = it.Created
			}
		}
	}

	return out
}

// AskStuck puts the works that turned stuck in one beat before the owner as one question for his daily digest, never his
// phone at once: a stall loses nothing by waiting a day, and many works made together stall together. It lists each (title,
// id, what it waits on or is at), offers Keep all and Drop all, and takes an answer by id ("drop W-3 W-5"); unanswered it
// lapses with Keep all. One work alone names it, too (Work), as a question about one work always did.
func AskStuck(s *shift.Shift, stuck []Stuck) (asks.Ask, error) {
	ids := make([]string, 0, len(stuck))
	lines := make([]string, 0, len(stuck))
	project := stuck[0].Work.Project

	for _, x := range stuck {
		ids = append(ids, x.Work.ID)

		if x.Work.Project != project {
			project = ""
		}

		at := "now: " + txt.IfEmpty(strings.TrimSpace(x.Status.Now), "nothing said")
		if x.Status.WaitsOn != "" {
			at = "waits on " + strings.TrimSpace(x.Status.WaitsOn+" "+x.Status.WaitsWhat)
		}

		lines = append(lines, fmt.Sprintf("- %s %q, still for %s; %s", x.Work.ID, txt.ClipRunes(x.Work.Title, 80), txt.Age(x.For), at))
	}

	title := fmt.Sprintf("%d works have not moved for days: keep them, or drop some?", len(stuck))
	one := ""

	if len(stuck) == 1 {
		title = fmt.Sprintf("%q has not moved for %s: keep it, or drop it?", txt.ClipRunes(stuck[0].Work.Title, 80), txt.Age(stuck[0].For))
		one = stuck[0].Work.ID
	}

	text := "Nothing has moved on these works: no step made or changed, nothing said of them, nothing waited on.\n\n" +
		strings.Join(lines, "\n") + "\n\n" +
		work.StuckKeepAll + ": they go on as they are (give one its next step: zmina work set <id> --now). " +
		work.StuckDropAll + ": each is dropped. Or answer by id: \"drop W-3 W-5\" drops those and keeps the rest."

	ask, err := s.Asks.Add(asks.Ask{Kind: asks.Decision, Class: asks.Look, Role: "zmina", By: "zmina work", Work: one, Stuck: ids,
		Project: project, Title: title, Text: text, Rec: work.StuckKeepAll, Options: []string{work.StuckKeepAll, work.StuckDropAll},
		Reason: "keeping loses nothing: a work still stuck is asked of again after its next stall"}, s.Now())
	if err != nil {
		return asks.Ask{}, err
	}

	for _, id := range ids {
		s.Log("", "work", id, fmt.Sprintf("to the owner (stuck): one question for %d %s, %s", len(ids), txt.Plural(len(ids), "work", "works"), ask.ID))
	}

	return ask, nil
}
