package cmd

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/learn"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// learnOpen is the week's question while it waits on the owner: its candidates, and the base of each risen signal
// (this node's own count, the mean week before the rise) a pick is frozen with.
type learnOpen struct {
	Ask        string             `json:"ask"`
	Day        string             `json:"day"`
	Candidates []learn.Candidate  `json:"candidates"`
	Base       map[string]float64 `json:"base"`
	// Crews are the crews the base was counted over: a verdict wants each of them counted on every day of its window.
	Crews []string `json:"crews,omitempty"`
	// After is the highest task number before the pick's task was first tried: a try again finds a task the last one
	// made among those above it, and makes no second. Failed is the last try's error, logged once.
	After  *int   `json:"after,omitempty"`
	Failed string `json:"failed,omitempty"`
}

// learnPick is a candidate the owner picked: the task made of it, what it was frozen with, and its verdict.
type learnPick struct {
	ID       string   `json:"id"`
	Signal   string   `json:"signal"`
	Change   string   `json:"change"`
	Forecast string   `json:"forecast"`
	Base     float64  `json:"base"`
	Task     string   `json:"task,omitempty"`
	Picked   string   `json:"picked"`
	Crews    []string `json:"crews,omitempty"`
	// Commit is the task's head once it is in its base, in Repo; a reopened task loses it until it is done again.
	Repo   string `json:"repo,omitempty"`
	Commit string `json:"commit,omitempty"`
	// From is the first day the change ran: the day after the first count whose zmina holds Commit.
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
	has := learnVersions{}

	for i := range st.Picks {
		p := &st.Picks[i]

		if p.Task != "" && p.Verdict == "" {
			a.learnShipped(tasks, p, rows, has)
		}

		switch {
		case p.From == "":
			continue
		case p.Verdict == learn.Helped && risen[p.Signal]:
			p.Verdict = learn.Returned
			p.Line = p.ID + " (" + p.Signal + "): returned — it helped, and has risen again"
			a.logCrew(c, "learn-verdict", p.Line)
		case p.Verdict == "":
			seen := learnSince(rows, p, has)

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

// learnShipped follows a pick's task: once it is done and its head is in its base the commit is frozen, and the first
// day after a count whose zmina holds that commit is the first day the change ran. A task opened again starts over.
func (a *app) learnShipped(tasks *task.Store, p *learnPick, rows []learn.Row, has learnVersions) {
	t, err := tasks.Get(p.Task)
	if err != nil {
		return
	}

	if t.State != task.Done {
		p.Commit, p.Repo, p.From = "", "", ""

		return
	}

	if p.Commit == "" {
		var known []string
		if t.Closed != nil && t.Closed.Check != nil {
			known = append(known, t.Closed.Check.Commit)
		}

		ctx, cancel := context.WithTimeout(context.Background(), afterMergeGit)
		head, merged, err := worktree.MergedHead(ctx, t.Repo, t.Branch, t.Base, t.Fork, known...)

		cancel()

		if err != nil || !merged {
			return
		}

		p.Commit, p.Repo = head, t.Repo
	}

	if p.From != "" {
		return
	}

	for _, r := range sortedRows(rows) {
		if r.Node == "" && r.Version != "" && has.holds(p.Repo, p.Commit, r.Version) == learnHolds {
			p.From = learn.AddDays(r.Day, 1)

			return
		}
	}
}

// learnSince are the rows a pick's verdict counts: from the day it shipped, only a row counted on a zmina known to hold
// its commit. One known not to (rolled back, or not deployed yet), and one whose zmina is not known (a day counted
// later, from what the log kept, carries none; a build git cannot place) are days not counted.
func learnSince(rows []learn.Row, p *learnPick, has learnVersions) []learn.Row {
	if p.Commit == "" {
		return rows
	}

	out := make([]learn.Row, 0, len(rows))

	for _, r := range rows {
		if r.Day >= p.From && has.holds(p.Repo, p.Commit, r.Version) != learnHolds {
			continue
		}

		out = append(out, r)
	}

	return out
}

func sortedRows(rows []learn.Row) []learn.Row {
	out := slices.Clone(rows)
	slices.SortStableFunc(out, func(x, y learn.Row) int { return strings.Compare(x.Day, y.Day) })

	return out
}

// What git says of a zmina version and a commit.
const (
	learnUnknown = iota
	learnHolds
	learnLacks
)

// learnVersions remembers, for one look, what git said of each version.
type learnVersions map[string]int

// learnVersionRe is the commit in a version git describe made (v0.1.0-4-g1a2b3c4).
var learnVersionRe = regexp.MustCompile(`-g([0-9a-f]{7,40})$`)

// holds says whether the zmina of version (git describe, or a tag) has commit, by git in repo; a version git cannot
// place (dev, a build from elsewhere) is unknown.
func (h learnVersions) holds(repo, commit, version string) int {
	key := repo + " " + commit + " " + version
	if v, ok := h[key]; ok {
		return v
	}

	rev := strings.TrimSuffix(version, "-dirty")
	if m := learnVersionRe.FindStringSubmatch(rev); m != nil {
		rev = m[1]
	} else if !strings.HasPrefix(rev, "v") {
		rev = ""
	}

	v := learnUnknown

	ctx, cancel := context.WithTimeout(context.Background(), afterMergeGit)
	defer cancel()

	if rev != "" && repo != "" {
		if _, err := lesson.GitContext(ctx, repo, "rev-parse", "--verify", "--quiet", rev+"^{commit}"); err == nil {
			v = learnLacks
			if _, err := lesson.GitContext(ctx, repo, "merge-base", "--is-ancestor", commit, rev); err == nil {
				v = learnHolds
			}
		}
	}

	h[key] = v

	return v
}

// learnAnswered reads the owner's answer once the question is closed: the candidate it names becomes a task for the seat
// the routes give project zmina; nothing, or a lapse (its recommendation is nothing), makes none. A pick whose task
// could not be made, nor the dispatcher told, keeps the question open: the next beat tries again.
func (a *app) learnAnswered(c *crew.Crew, st *learnState, now time.Time) {
	ask, err := askStore(c).Get(st.Open.Ask)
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

		st.Picks = append(st.Picks, learnPick{ID: st.Open.Day + " " + cd.ID, Signal: cd.Signal, Change: cd.Change,
			Forecast: cd.Forecast, Base: st.Open.Base[cd.Signal], Crews: st.Open.Crews, Task: id,
			Picked: now.In(c.Location()).Format(time.DateOnly)})
		st.Picks = st.Picks[max(0, len(st.Picks)-learnPastKeep):]
	}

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
	} else {
		a.logCrew(c, "learn-picked", fmt.Sprintf("%s: %s, task %s", st.Open.Ask, picked, or(id, "not made, the dispatcher told")))
	}

	st.Open = nil
}

// learnTask makes the picked candidate a task, for the seat the routes give project zmina, in a worktree of learn.repo
// from main (its branch is what the verdict follows once it ships); with no routes, or none that answers, the
// dispatcher is told the candidate instead. A task an earlier try made is found, not made again: the mark it is found
// by is saved before the first try, so a try after a crash or a lost save finds it too. A task found dropped (its
// worktree was not made) is no task of the pick's: another is made, at once after the first such, a day after the last
// one after that, so a git that keeps failing does not leave a dropped task each beat.
func (a *app) learnTask(c *crew.Crew, st *learnState, cd learn.Candidate, now time.Time) (string, error) {
	open := st.Open

	mark := fmt.Sprintf("zmina learn %s (the owner picked it on %s)", cd.ID, open.Ask)
	text := fmt.Sprintf("%s: %s. Signal %s. Evidence: %s Cause: %s Change: %s Risk: %s The counter checks it after it "+
		"ships: %s", mark, cd.Title, cd.Signal, cd.Evidence, cd.Cause, cd.Change, cd.Risk, cd.Forecast)

	tasks := taskStore(c)

	if open.After == nil {
		n, err := tasks.Highest()
		if err != nil {
			return "", err
		}

		open.After = &n

		if err := saveLearnState(c, *st); err != nil {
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
			if next := last.Updated.Add(learnTaskRetry); now.Before(next) {
				return "", fmt.Errorf("%s was dropped (%s): another is tried at %s", last.ID, last.Note,
					next.In(c.Location()).Format(time.DateTime))
			}
		}
	}

	var id string

	err := a.forCrew(c.Path).withState(func(s *shift.Shift) error {
		s.By = "zmina"

		pick, err := a.pickRole(s, routeAsk{project: "zmina"}, true, "", []string{text})
		if err != nil {
			_, nerr := s.Note("zmina", "learn: the owner picked "+cd.ID+" on "+open.Ask+" and no route gives project zmina a seat ("+
				err.Error()+"): make it a task — "+text, false)

			return nerr
		}

		t, _, err := a.openTask(s, pick, ledger.NewTask{Title: "zmina learn: " + cd.Title, Project: "zmina",
			Repo: c.Learn.Repo, Worktree: c.Learn.Repo != "", Base: "main",
			Criteria: []string{"the change named in the candidate, or a smaller one that moves the same number",
				"cmd/skill_*.md updated if a command or the crew file changes"}})
		id = t.ID

		return err
	})

	return id, err
}

// learnTaskRetry is how long a pick waits to try its task again once two tries were dropped.
const learnTaskRetry = 24 * time.Hour

// learnChecked are the verdicts the next revision shows under Checked.
func learnChecked(st learnState) []string {
	var out []string

	for _, p := range st.Picks {
		switch {
		case p.Line != "":
			out = append(out, p.Line)
		case p.From != "":
			out = append(out, p.ID+" ("+p.Signal+"): shipped "+p.From+", its window is not over")
		case p.Commit != "":
			out = append(out, p.ID+" ("+p.Signal+"): "+p.Task+" merged at "+p.Commit[:min(10, len(p.Commit))]+
				", no count has run a zmina with it yet")
		case p.Task != "":
			out = append(out, p.ID+" ("+p.Signal+"): picked, "+p.Task+" not done and merged yet")
		}
	}

	return out
}
