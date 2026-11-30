package cmd

import (
	"fmt"
	"slices"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/learn"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

// learnOpen is the week's question while it waits on the owner: its candidates, and the base of each risen signal
// (this node's own count, the mean week before the rise) a pick is frozen with.
type learnOpen struct {
	Ask        string             `json:"ask"`
	Day        string             `json:"day"`
	Candidates []learn.Candidate  `json:"candidates"`
	Base       map[string]float64 `json:"base"`
}

// learnPick is a candidate the owner picked: the task made of it, what it was frozen with, and its verdict.
type learnPick struct {
	ID       string  `json:"id"`
	Signal   string  `json:"signal"`
	Change   string  `json:"change"`
	Forecast string  `json:"forecast"`
	Base     float64 `json:"base"`
	Task     string  `json:"task,omitempty"`
	Picked   string  `json:"picked"`
	// From is the first day the change ran: the day after its task was closed as done.
	From    string `json:"from,omitempty"`
	Verdict string `json:"verdict,omitempty"`
	Line    string `json:"line,omitempty"`
}

// learnPastKeep is how many past candidates the state keeps for the next passes.
const learnPastKeep = 30

// learnFollow is the beat's part after the count: the owner's answer to the week's question (a pick becomes a task,
// nothing else does), and the verdicts of the picks whose window has passed. Under the learn lock.
func (a *app) learnFollow(c *crew.Crew, st *learnState, now time.Time) {
	if st.Open != nil {
		a.learnAnswered(c, st, now)
	}

	if len(st.Picks) == 0 || st.Checked == learnYesterday(now, c.Location()) {
		return
	}

	rows, err := learnStore(c).Load()
	if err != nil {
		return
	}

	last := learnYesterday(now, c.Location())
	risen := map[string]bool{}

	for _, r := range learn.Judge(rows, last, 1, nil) {
		risen[r.Signal] = r.Risen
	}

	tasks := taskStore(c)

	for i := range st.Picks {
		p := &st.Picks[i]

		if p.From == "" && p.Task != "" {
			if t, err := tasks.Get(p.Task); err == nil && t.State == task.Done {
				p.From = learn.AddDays(t.Updated.In(c.Location()).Format(time.DateOnly), 1)
			}
		}

		switch {
		case p.From == "":
			continue
		case p.Verdict == learn.Helped && risen[p.Signal]:
			p.Verdict = learn.Returned
			p.Line = p.ID + " (" + p.Signal + "): returned — it helped, and has risen again"
			a.logCrew(c, "learn-verdict", p.Line)
		case p.Verdict == "":
			v, k, weeks := learn.Verdict(rows, p.Signal, p.Base, p.From, last)
			if v == learn.Waiting {
				continue
			}

			p.Verdict, p.Line = v, learn.VerdictLine(p.ID, p.Signal, v, k, weeks, p.Base)
			a.logCrew(c, "learn-verdict", p.Line)
		}
	}
}

// learnAnswered reads the owner's answer once the question is closed: the candidate it names becomes a task for the seat
// the routes give project zmina; nothing, or a lapse (its recommendation is nothing), makes none.
func (a *app) learnAnswered(c *crew.Crew, st *learnState, now time.Time) {
	ask, err := askStore(c).Get(st.Open.Ask)
	if err != nil || ask.Open() {
		return
	}

	picked := learn.Picked(ask.Answer, st.Open.Candidates)

	for _, cd := range st.Open.Candidates {
		answered := "not picked"
		if cd.ID == picked {
			answered = "picked"
		}

		st.Past = append(st.Past, learn.Past{ID: st.Open.Day + " " + cd.ID, Signal: cd.Signal, Change: cd.Change, Answered: answered})
	}

	if len(st.Past) > learnPastKeep {
		st.Past = st.Past[len(st.Past)-learnPastKeep:]
	}

	if picked == "" {
		a.logCrew(c, "learn-picked", st.Open.Ask+": nothing")
		st.Open = nil

		return
	}

	i := slices.IndexFunc(st.Open.Candidates, func(cd learn.Candidate) bool { return cd.ID == picked })
	cd := st.Open.Candidates[i]

	id, err := a.learnTask(c, cd, st.Open.Ask)
	if err != nil {
		a.logCrew(c, "learn-failed", "the task of "+picked+": "+err.Error())
	}

	st.Picks = append(st.Picks, learnPick{ID: st.Open.Day + " " + cd.ID, Signal: cd.Signal, Change: cd.Change,
		Forecast: cd.Forecast, Base: st.Open.Base[cd.Signal], Task: id, Picked: now.In(c.Location()).Format(time.DateOnly)})
	st.Picks = st.Picks[max(0, len(st.Picks)-learnPastKeep):]

	a.logCrew(c, "learn-picked", fmt.Sprintf("%s: %s, task %s", st.Open.Ask, picked, or(id, "not made")))
	st.Open = nil
}

// learnTask makes the picked candidate a task, for the seat the routes give project zmina; with no routes, or none
// that answers, the dispatcher is told the candidate instead.
func (a *app) learnTask(c *crew.Crew, cd learn.Candidate, askID string) (string, error) {
	text := fmt.Sprintf("zmina learn %s (the owner picked it on %s): %s. Signal %s. Evidence: %s Cause: %s Change: %s "+
		"Risk: %s The counter checks it after it ships: %s", cd.ID, askID, cd.Title, cd.Signal, cd.Evidence, cd.Cause,
		cd.Change, cd.Risk, cd.Forecast)

	var id string

	err := a.forCrew(c.Path).withState(func(s *shift.Shift) error {
		s.By = "zmina"

		pick, err := a.pickRole(s, routeAsk{project: "zmina"}, true, "", []string{text})
		if err != nil {
			_, nerr := s.Note("zmina", "learn: the owner picked "+cd.ID+" on "+askID+" and no route gives project zmina a seat ("+
				err.Error()+"): make it a task — "+text, false)

			return nerr
		}

		t, _, err := a.openTask(s, pick, ledger.NewTask{Title: "zmina learn: " + cd.Title, Project: "zmina",
			Criteria: []string{"the change named in the candidate, or a smaller one that moves the same number",
				"cmd/skill.md updated if a command or the crew file changes"}})
		id = t.ID

		return err
	})

	return id, err
}

// learnChecked are the verdicts the next revision shows under Checked.
func learnChecked(st learnState) []string {
	var out []string

	for _, p := range st.Picks {
		switch {
		case p.Line != "":
			out = append(out, p.Line)
		case p.From != "":
			out = append(out, p.ID+" ("+p.Signal+"): shipped "+p.From+", its window is not over")
		case p.Task != "":
			out = append(out, p.ID+" ("+p.Signal+"): picked, "+p.Task+" not done yet")
		}
	}

	return out
}
