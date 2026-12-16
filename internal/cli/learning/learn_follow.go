package learning

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/assign"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/learn"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
)

// learnFollow is the beat's part after the count: the owner's answer to the week's question (a pick becomes a task,
// nothing else does), and the verdicts of the picks whose window has passed. Under the learn lock.
func (a *area) learnFollow(c *crew.Crew, st *learn.State, now time.Time) {
	if st.Open != nil {
		a.learnAnswered(c, st, now)
	}

	if len(st.Picks) == 0 || st.Checked == learn.Yesterday(now, c.Location()) {
		return
	}

	rows, err := learn.StoreOf(c).Load()
	if err != nil {
		return
	}

	last := learn.Yesterday(now, c.Location())
	risen := map[string]bool{}

	for _, r := range learn.Judge(rows, last, 1, nil) {
		risen[r.Signal] = r.Risen
	}

	tasks := cli.TaskStore(c)
	has := learn.Versions{}

	for i := range st.Picks {
		p := &st.Picks[i]

		if p.Task != "" && p.Verdict == "" {
			learn.Shipped(tasks, p, rows, has)
		}

		switch {
		case p.From == "":
			continue
		case p.Verdict == learn.Helped && risen[p.Signal]:
			p.Verdict = learn.Returned
			p.Line = p.ID + " (" + p.Signal + "): returned — it helped, and has risen again"
			a.logCrew(c, "learn-verdict", p.Line)
		case p.Verdict == "":
			seen := learn.Since(rows, p, has)

			v, k, weeks := learn.Verdict(seen, p.Signal, p.Base, p.From, last, p.Crews...)
			if v == learn.Waiting {
				continue
			}

			p.Verdict, p.Line = v, learn.VerdictLine(p.ID, p.Signal, v, k, weeks, p.Base)
			if n := learn.Missing(seen, p.From, learn.AddDays(p.From, 7*weeks-1), p.Crews...); n > 0 {
				p.Line += fmt.Sprintf("; %d crew-days of the window not counted, or not by a zmina known to have it", n)
			}

			a.logCrew(c, "learn-verdict", p.Line)
		default:
			continue
		}

		// The next passes are told how what they offered came out.
		for j := range st.Past {
			if st.Past[j].ID == p.ID {
				st.Past[j].Verdict = p.Verdict
			}
		}
	}
}

// learnAnswered reads the owner's answer once the question is closed: the candidate it names becomes a task for the seat
// the routes give project zmina; nothing, or a lapse (its recommendation is nothing), makes none. A pick whose task
// could not be made, nor the dispatcher told, keeps the question open: the next beat tries again.
func (a *area) learnAnswered(c *crew.Crew, st *learn.State, now time.Time) {
	ask, err := cli.AskStore(c).Get(st.Open.Ask)
	if err != nil || ask.Open() {
		return
	}

	picked := learn.Picked(ask.Answer, st.Open.Candidates)

	var id string

	if picked != "" {
		i := slices.IndexFunc(st.Open.Candidates, func(cd learn.Candidate) bool { return cd.ID == picked })
		cd := st.Open.Candidates[i]

		id, err = a.learnTask(c, st, cd, now)
		if err != nil {
			if msg := err.Error(); msg != st.Open.Failed {
				st.Open.Failed = msg
				a.logCrew(c, "learn-failed", "the task of "+picked+", tried again on the next beat: "+msg)
			}

			return
		}

		st.Picks = append(st.Picks, learn.Pick{ID: st.Open.Day + " " + cd.ID, Signal: cd.Signal, Change: cd.Change,
			Forecast: cd.Forecast, Base: st.Open.Base[cd.Signal], Crews: st.Open.Crews, Task: id,
			Picked: now.In(c.Location()).Format(time.DateOnly)})
		st.Picks = st.Picks[max(0, len(st.Picks)-learn.PastKeep):]
	}

	for _, cd := range st.Open.Candidates {
		answered := "not picked"
		if cd.ID == picked {
			answered = "picked"
		}

		st.Past = append(st.Past, learn.Past{ID: st.Open.Day + " " + cd.ID, Signal: cd.Signal, Change: cd.Change, Answered: answered})
	}

	if len(st.Past) > learn.PastKeep {
		st.Past = st.Past[len(st.Past)-learn.PastKeep:]
	}

	if picked == "" {
		a.logCrew(c, "learn-picked", st.Open.Ask+": nothing")
	} else {
		a.logCrew(c, "learn-picked", fmt.Sprintf("%s: %s, task %s", st.Open.Ask, picked, txt.IfEmpty(id, "not made, the dispatcher told")))
	}

	st.Open = nil
}

// learnTask makes the picked candidate a task, for the seat the routes give project zmina, in a worktree of learn.repo
// from main (its branch is what the verdict follows once it ships); with no routes, or none that answers, the
// dispatcher is told the candidate instead. A task an earlier try made is found, not made again: the mark it is found
// by is saved before the first try, so a try after a crash or a lost save finds it too. A task found dropped (its
// worktree was not made) is no task of the pick's: another is made, at once after the first such, a day after the last
// one after that, so a git that keeps failing does not leave a dropped task each beat.
func (a *area) learnTask(c *crew.Crew, st *learn.State, cd learn.Candidate, now time.Time) (string, error) {
	open := st.Open

	mark := fmt.Sprintf("zmina learn %s (the owner picked it on %s)", cd.ID, open.Ask)
	text := fmt.Sprintf("%s: %s. Signal %s. Evidence: %s Cause: %s Change: %s Risk: %s The counter checks it after it "+
		"ships: %s", mark, cd.Title, cd.Signal, cd.Evidence, cd.Cause, cd.Change, cd.Risk, cd.Forecast)

	tasks := cli.TaskStore(c)

	if open.After == nil {
		n, err := tasks.Highest()
		if err != nil {
			return "", err
		}

		open.After = &n

		if err := learn.SaveState(c, *st); err != nil {
			open.After = nil

			return "", fmt.Errorf("the pick's mark does not save: %w", err)
		}
	} else {
		made, _, err := tasks.After(*open.After)
		if err != nil {
			return "", err
		}

		var dropped []task.Task

		for _, t := range made {
			switch {
			case !strings.Contains(t.Asked, mark):
			case t.State == task.Dropped:
				dropped = append(dropped, t)
			default:
				return t.ID, nil
			}
		}

		if n := len(dropped); n > 1 {
			last := slices.MaxFunc(dropped, func(x, y task.Task) int { return x.Updated.Compare(y.Updated) })
			if next := last.Updated.Add(learn.TaskRetry); now.Before(next) {
				return "", fmt.Errorf("%s was dropped (%s): another is tried at %s", last.ID, last.Note,
					next.In(c.Location()).Format(time.DateTime))
			}
		}
	}

	var id string

	err := a.Aimed(c.Path).WithState(func(s *shift.Shift) error {
		s.By = "zmina"

		pick, err := assign.PickRole(a.Err, s, assign.RouteAsk{Project: "zmina"}, true, "", []string{text})
		if err != nil {
			_, nerr := s.Note("zmina", "learn: the owner picked "+cd.ID+" on "+open.Ask+" and no route gives project zmina a seat ("+
				err.Error()+"): make it a task — "+text, false)

			return nerr
		}

		t, _, err := assign.OpenTask(a.App, s, pick, ledger.NewTask{Title: "zmina learn: " + cd.Title, Project: "zmina",
			Repo: c.Learn.Repo, Worktree: c.Learn.Repo != "", Base: "main",
			Criteria: []string{"the change named in the candidate, or a smaller one that moves the same number",
				"internal/reference/skill/skill_*.md updated if a command or the crew file changes"}})
		id = t.ID

		return err
	})

	return id, err
}
