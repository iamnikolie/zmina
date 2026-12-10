package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/doc"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/learn"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/limits"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/usage"
)

// learnSeat replaces the Claude seat in tests.
var learnSeat func(model string) lesson.Seat

// learnRunStale is how long a pass marked running is taken as going; one older is gone.
const learnRunStale = time.Hour

// learnLockWaitFor is how long a pass that ran waits for the lock to write what it did: a count holds it for seconds.
const learnLockWaitFor = 2 * time.Minute

// learnLockWait takes the learn lock, waiting up to wait for a holder to let it go.
func learnLockWait(ctx context.Context, c *crew.Crew, wait time.Duration) (func(), bool) {
	deadline := time.Now().Add(wait)

	for {
		if unlock, ok := learnLock(c); ok {
			return unlock, true
		}

		if time.Now().After(deadline) {
			return nil, false
		}

		select {
		case <-ctx.Done():
			return nil, false
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// learnNow is the pass's clock: a test steps it.
var learnNow = time.Now

// learnMonday is the Monday of the week now is in, on the clock, as 2006-01-02.
func learnMonday(now time.Time, loc *time.Location) string {
	local := now.In(loc)

	return local.AddDate(0, 0, -(int(local.Weekday())+6)%7).Format(time.DateOnly)
}

// learnPassDue says whether the week's pass should start: weekly on, Monday past its time (or later in a week that had
// none), not passed this week, none going, no question of an earlier one unsettled.
func learnPassDue(c *crew.Crew, st learnState, now time.Time) bool {
	if !c.Learn.WeeklyOn() || st.Passed == learnMonday(now, c.Location()) || st.Open != nil {
		return false
	}

	if !st.Running.IsZero() && now.Sub(st.Running) < learnRunStale {
		return false
	}

	local := now.In(c.Location())
	h, m := c.Learn.RunAt()
	monday, _ := time.ParseInLocation(time.DateOnly, learnMonday(now, c.Location()), c.Location())

	return !local.Before(time.Date(monday.Year(), monday.Month(), monday.Day(), h, m, 0, 0, c.Location()))
}

// learnWeekSpend is what the passes cost since Monday, from the carrier's log; a log that does not read is an error,
// never a week that spent nothing.
func learnWeekSpend(c *crew.Crew, now time.Time) (float64, error) {
	monday, _ := time.ParseInLocation(time.DateOnly, learnMonday(now, c.Location()), c.Location())

	evs, err := eventLog(c).Read(events.Filter{Since: monday})
	if err != nil {
		return 0, fmt.Errorf("the week's spend does not read: %w", err)
	}

	var sum float64

	for _, e := range evs {
		if e.Event == "learn-cost" {
			if v, err := strconv.ParseFloat(strings.TrimPrefix(strings.Fields(e.Detail + " ")[0], "$"), 64); err == nil {
				sum += v
			}
		}
	}

	return sum, nil
}

// spawnLearnPass starts `zmina learn pass --scheduled` in a process of its own, its output in learn/run.log.
func spawnLearnPass(c *crew.Crew) {
	exe, err := os.Executable()
	if err != nil || fsxMkdir(learnDir(c)) != nil {
		return
	}

	logf, err := os.OpenFile(filepath.Join(learnDir(c), "run.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}

	defer func() { _ = logf.Close() }()

	cmd := exec.Command(exe, "--crew", c.Path, "learn", "pass", "--scheduled")
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	if err := cmd.Start(); err == nil {
		_ = cmd.Process.Release()
	}
}

func fsxMkdir(dir string) error { return fsx.MkdirAll(dir, 0o700) }

func (a *app) learnPassCommand() *cobra.Command {
	var dry, scheduled bool

	c := &cobra.Command{
		Use:   "pass",
		Short: "Run the weekly pass now: one model run over what rose, at most three candidates in the zmina-learn document",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.learnPass(cmd.Context(), dry, scheduled)
		},
	}

	c.Flags().BoolVar(&dry, "dry-run", false, "print the input the model would get; no model, no document, no question")
	c.Flags().BoolVar(&scheduled, "scheduled", false, "started by the ticker")
	_ = c.Flags().MarkHidden("scheduled")

	return c
}

// learnPass is one weekly pass on the crew that carries learn: judge, gather, ask the seat, write the revision and
// the owner's question. It makes no task.
func (a *app) learnPass(ctx context.Context, dry, scheduled bool) error {
	if ctx == nil {
		ctx = context.Background()
	}

	c, err := a.loadCrew()
	if err != nil {
		return err
	}

	now := learnNow()

	// A dry run reads and prints, with learn on or off: no lock, no state, no model.
	if dry {
		spent, err := learnWeekSpend(c, now)
		if err != nil {
			return err
		}

		st := loadLearnState(c)

		_, err = a.learnRunPass(ctx, c, st, now, c.Learn.RunWeekBudget()-max(spent, st.weekSpent(learnMonday(now, c.Location()))), true)

		return err
	}

	if carrier := a.learnCarrier(); carrier == nil || carrier.Path != c.Path {
		return quiet(scheduled, "this crew does not carry learn (learn: on in the first crew of the node that has it)")
	}

	if !c.Learn.WeeklyOn() {
		return quiet(scheduled, "learn.weekly is off in this crew's file")
	}

	monday := learnMonday(now, c.Location())

	unlock, ok := learnLock(c)
	if !ok {
		return quiet(scheduled, "the learn lock is taken: a count or a pass is going")
	}

	st, err := readLearnState(c)
	if err != nil {
		unlock()

		return fmt.Errorf("learn: the pass is not started, its state does not read: %w", err)
	}

	// One pass at a time, scheduled or not: the budget is held for the one going.
	if !st.Running.IsZero() && now.Sub(st.Running) < learnRunStale {
		unlock()

		return quiet(scheduled, "a pass is going since "+st.Running.In(c.Location()).Format("15:04"))
	}

	if scheduled && st.Passed == monday {
		unlock()

		return nil
	}

	// One question at a time: the week's question still waiting on the owner (or its pick on its task) is not
	// replaced, so an answer to it is never left unread.
	if st.Open != nil {
		unlock()

		return quiet(scheduled, "the question "+st.Open.Ask+" of "+st.Open.Day+" is not settled yet: no new pass until it is")
	}

	// A pass that never came back may have spent all it was given: it is counted at that, in the state's week (saved
	// with this pass's hold, below) and in the log. A cost the log did not take, the state's week holds already, is
	// written now. Neither written, no pass.
	if st.Reserved > 0 {
		said := fmt.Sprintf("$%.2f held by a pass that began %s and never came back", st.Reserved,
			st.Running.In(c.Location()).Format(time.DateTime))
		if st.Running.IsZero() {
			said = fmt.Sprintf("$%.2f spent by the last pass, its cost not written then", st.Reserved)
		} else {
			st.charge(monday, st.Reserved)
		}

		if err := logCrewErr(c, "learn-cost", said); err != nil {
			unlock()

			return fmt.Errorf("learn: the pass is not started, the last one's cost is not in the log: %w", err)
		}
	}

	// The log's sum for the week is folded into the state's, saved with this pass's hold: a cost only the log holds (an
	// older zmina's) is kept once it has been read, and a log rotated, cut or lost later gives nothing back.
	spent, err := learnWeekSpend(c, now)
	if err != nil {
		unlock()

		return fmt.Errorf("learn: the pass is not started: %w", err)
	}

	st.raise(monday, spent)
	budget := c.Learn.RunWeekBudget() - st.weekSpent(monday)

	st.Running, st.Reserved = now, max(budget, 0)
	if err := saveLearnState(c, st); err != nil {
		unlock()

		return fmt.Errorf("learn: the pass is not started, its state does not save: %w", err)
	}

	unlock()

	res, perr := a.learnRunPass(ctx, c, st, now, budget, false)

	// The cost is in the log at once, lock or none: the log is what the week's budget is read from. One the log does
	// not take stays held in the state, and the next pass writes it before it starts.
	var unwritten error
	if res.spent > 0 {
		unwritten = logCrewErr(c, "learn-cost", fmt.Sprintf("$%.2f", res.spent))
	}

	unlock, ok = learnLockWait(ctx, c, learnLockWaitFor)
	if !ok {
		return fmt.Errorf("learn: the pass ran (%s) but its state is not written: the learn lock stayed taken", learnSaid(res, perr))
	}

	defer unlock()

	// A state that does not read now is not written over: its hold stays, and the next pass refuses until it reads.
	st, err = readLearnState(c)
	if err != nil {
		return errors.Join(fmt.Errorf("learn: the pass ran (%s) but its state does not read: %w", learnSaid(res, perr), err), unwritten)
	}

	st.Running, st.Reserved, st.Passed, st.LastError = time.Time{}, 0, monday, ""
	st.charge(monday, res.spent)

	if unwritten != nil {
		st.Reserved = res.spent
		unwritten = fmt.Errorf("learn: the pass's cost $%.2f is not in the log, held for the next pass to write: %w",
			res.spent, unwritten)
	}

	if perr != nil {
		perr = errors.Join(perr, unwritten)
		st.LastError = perr.Error()
		a.logCrew(c, "learn-failed", perr.Error())

		// A pass that failed before the seat spent anything is tried again on the next beat of the week.
		if res.spent == 0 && !res.ran {
			st.Passed = ""
		}

		if err := saveLearnState(c, st); err != nil {
			return errors.Join(perr, err)
		}

		return quiet(scheduled, perr.Error())
	}

	if st.Snoozed == nil {
		st.Snoozed = map[string]int{}
	}

	for _, r := range res.all {
		if !r.Risen {
			delete(st.Snoozed, r.Signal)
		}
	}

	for _, r := range res.risen {
		st.Snoozed[r.Signal] = r.X
	}

	if res.open != nil {
		st.Open = res.open
	}

	if unwritten != nil {
		st.LastError = unwritten.Error()
	}

	if err := saveLearnState(c, st); err != nil {
		return errors.Join(unwritten, err)
	}

	a.logCrew(c, "learn-pass", res.said)
	fmt.Fprintln(a.out, res.said)

	return unwritten
}

// learnPast is the candidates offered before, each with the verdict its pick has by now.
func learnPast(st learnState) []learn.Past {
	out := slices.Clone(st.Past)

	for i := range out {
		for _, p := range st.Picks {
			if p.ID == out[i].ID && p.Verdict != "" {
				out[i].Verdict = p.Verdict
			}
		}
	}

	return out
}

// learnSaid is what a pass came to, for an error that has to say it.
func learnSaid(res learnResult, err error) string {
	if err != nil {
		return err.Error()
	}

	return res.said
}

// learnResult is what a pass did, for the record.
type learnResult struct {
	all, risen []learn.Rise
	open       *learnOpen
	spent      float64
	ran        bool
	said       string
}

// learnRunPass is the pass's work out of the lock; budget is what its seat may spend.
func (a *app) learnRunPass(ctx context.Context, c *crew.Crew, st learnState, now time.Time, budget float64,
	dry bool,
) (learnResult, error) {
	var res learnResult

	last := learnYesterday(now, c.Location())
	first := learn.AddDays(last, -7*(learn.PassWeeks+learn.BaseWeeks)+1)
	rows, missed := a.learnRows(first, last)
	local := slices.Clone(rows)

	if c.Learn.Peers {
		peers := peersLearn(ctx, learn.PassWeeks+learn.BaseWeeks)
		rows = append(rows, peers.Rows...)
		missed = append(missed, peers.Problems...)
	}

	res.all = learn.Judge(rows, last, learn.PassWeeks, st.Snoozed)
	res.risen = learn.Risen(res.all)

	if len(res.risen) == 0 {
		res.said = "nothing rose in the week to " + last + ": no model run"

		if dry {
			fmt.Fprintln(a.out, res.said)
		}

		return res, nil
	}

	if budget <= 0.05 && !dry {
		res.said = fmt.Sprintf("%d rose, but the week's budget ($%.2f) is spent: no model run", len(res.risen), c.Learn.RunWeekBudget())

		return res, nil
	}

	in := learn.Input{Day: last, Rises: res.risen, Missed: missed, Examples: map[string][]learn.Example{}}

	for _, r := range res.all {
		if !r.Fresh() {
			in.Others = append(in.Others, r)
		}
	}

	tasks := a.learnExamples(&in, learn.AddDays(last, -6), last)
	in.Cost = a.learnCost(tasks, now.AddDate(0, 0, -35))
	in.Past = learnPast(st)

	prompt, err := learn.Prompt(in)
	if err != nil {
		return res, err
	}

	if dry {
		fmt.Fprintln(a.out, prompt)

		return res, nil
	}

	repo := c.Learn.Repo
	if repo == "" {
		return res, errors.New("learn.repo is not set: the weekly pass reads zmina's source from a checkout")
	}

	// The seat reads main as it is, in a worktree of its own that goes when the pass ends: never a role's checkout.
	wt, err := os.MkdirTemp("", "zmina-learn-")
	if err != nil {
		return res, err
	}

	_ = os.Remove(wt)

	if _, err := lesson.Git(repo, "worktree", "add", "--detach", wt, "main"); err != nil {
		return res, fmt.Errorf("a worktree of %s on main: %w", repo, err)
	}

	defer func() {
		_, _ = lesson.Git(repo, "worktree", "remove", "--force", wt)
	}()

	seat := lesson.ClaudeSeatIn(crew.ExpandHome(c.Namespace), c.Learn.RunModel())
	if learnSeat != nil {
		seat = learnSeat(c.Learn.RunModel())
	}

	var ans learn.Answer

	res.ran = true
	res.spent, err = lesson.Ask(ctx, seat, wt, prompt, learn.CandidateSchema, budget, &ans)

	if err != nil {
		return res, err
	}

	cands, err := learn.Vet(ans, res.risen)
	if err != nil {
		return res, err
	}

	var crews []string

	for _, r := range rows {
		where := r.Crew
		if r.Node != "" {
			where = r.Node + "/" + r.Crew
		}

		if !slices.Contains(crews, where) {
			crews = append(crews, where)
		}
	}

	slices.Sort(crews)

	body := learn.Report(last, crews, res.risen, cands, ans.Note, learnChecked(st), missed, res.spent)

	rev, _, err := doc.Store{Dir: c.Layout().Docs()}.Save(learn.Doc, body, doc.SaveOpts{Force: true, By: "zmina learn",
		Note: "the week to " + last, At: now})
	if err != nil {
		return res, err
	}

	res.said = fmt.Sprintf("%d rose, %d candidates: %s revision %d", len(res.risen), len(cands), learn.Doc, rev.N)

	if len(cands) == 0 {
		return res, nil
	}

	id, err := a.learnAsk(c, cands, rev.N)
	if err != nil {
		return res, err
	}

	// A pick's verdict is counted on this node's history, so its base is this node's too.
	res.open = &learnOpen{Ask: id, Day: last, Candidates: cands, Base: map[string]float64{}}
	for _, r := range learn.Judge(local, last, 1, nil) {
		res.open.Base[r.Signal] = r.M
	}

	for _, r := range local {
		if !slices.Contains(res.open.Crews, r.Crew) {
			res.open.Crews = append(res.open.Crews, r.Crew)
		}
	}

	slices.Sort(res.open.Crews)

	res.said += ", asked " + id

	return res, nil
}

// learnAsk puts the week's question on the owner's list: a candidate or nothing, nothing recommended, so a question
// left to lapse starts nothing.
func (a *app) learnAsk(c *crew.Crew, cands []learn.Candidate, rev int) (string, error) {
	opts := make([]string, 0, len(cands)+1)
	for _, cd := range cands {
		opts = append(opts, learn.Option(cd))
	}

	ask := asks.Ask{Kind: asks.Decision, Class: asks.Look, Title: "zmina learn: pick a change, or nothing",
		Text: fmt.Sprintf("zmina's weekly pass proposes %d changes to zmina (document %s, revision %d): pick one to make it a "+
			"task, or nothing", len(cands), learn.Doc, rev),
		Rec: learn.Nothing, Reason: "only a pick becomes a task; read the evidence first", Options: append(opts, learn.Nothing),
		Project: "zmina", Role: "zmina", By: "zmina"}

	var id string

	err := a.withState(func(s *shift.Shift) error {
		added, err := askStore(s.Crew).Add(ask, s.Now())
		if err != nil {
			return err
		}

		id = added.ID
		s.Log("zmina", "asked", "", added.ID+" "+string(added.Kind)+": "+added.Text)

		return nil
	})

	return id, err
}

// learnExamples fills the input's examples from this node's crews: the newest MaxExamples events of each risen signal in
// the days given, the detail cut and scanned as a lesson is (a finding drops the example whole). It returns the tasks
// each signal fell on, all of them, for the cost.
func (a *app) learnExamples(in *learn.Input, first, last string) map[string]map[string]bool {
	tasks := map[string]map[string]bool{}
	want := map[string]bool{}

	for _, r := range in.Rises {
		want[r.Signal] = true
		tasks[r.Signal] = map[string]bool{}
	}

	for _, uc := range uiCrews(a.extraCrew()) {
		c, err := crew.Load(uc.Path)
		if err != nil {
			continue
		}

		deny, err := lessonDeny(c)
		if err != nil {
			continue
		}

		evs, _ := eventLog(c).Read(events.Filter{})

		for i := len(evs) - 1; i >= 0; i-- {
			e := evs[i]
			day := e.TS.In(c.Location()).Format(time.DateOnly)

			if day > last {
				continue
			}

			if day < first {
				break
			}

			signal, _ := learn.Classify(e)
			if !want[signal] {
				continue
			}

			if e.Task != "" {
				tasks[signal][uc.Key+" "+e.Task] = true
			}

			detail := learn.Cut(e.Detail)
			if len(in.Examples[signal]) >= learn.MaxExamples || len(lesson.Scan(detail+"\n"+e.Role+" "+e.Task, deny)) > 0 {
				continue
			}

			in.Examples[signal] = append(in.Examples[signal], learn.Example{Day: day, Crew: uc.Key, Role: e.Role, Task: e.Task,
				Detail: detail})
		}
	}

	return tasks
}

// learnCost is what the tasks each signal fell on cost, from this node's transcripts since then.
func (a *app) learnCost(tasks map[string]map[string]bool, since time.Time) []learn.SigCost {
	prices, err := cost.Load(pricesPath())
	if err != nil {
		return nil
	}

	cells, _ := usage.Cells(uiCrews(a.extraCrew()), "", since, prices)

	byTask := map[string]float64{}
	for _, cl := range cells {
		byTask[cl.Crew+" "+cl.Task] += cl.Cost
	}

	var out []learn.SigCost

	for signal, ts := range tasks {
		sc := learn.SigCost{Signal: signal, Tasks: len(ts)}
		for t := range ts {
			sc.Dollars += byTask[t]
		}

		out = append(out, sc)
	}

	slices.SortFunc(out, func(x, y learn.SigCost) int { return strings.Compare(x.Signal, y.Signal) })

	return out
}

// learnPlanHeld says whether the Claude plan is held for the crew now: no pass then.
func learnPlanHeld(a *app, now time.Time) bool {
	held := false

	_ = a.readState(func(s *shift.Shift) error {
		held = s.PlanHeldFor(limits.PlanClaude, now)

		return nil
	})

	return held
}

// learnDoctor checks a crew with the weekly pass on: zmina's source found, claude on PATH, the last pass. Each is a level
// and a line.
func learnDoctor(c *crew.Crew) [][2]string {
	if !c.Learn.WeeklyOn() {
		return nil
	}

	var out [][2]string

	switch {
	case c.Learn.Repo == "":
		out = append(out, [2]string{"fail", "learn.repo is not set: the weekly pass reads zmina's source from a checkout"})
	case !fileExists(filepath.Join(c.Learn.Repo, ".git")):
		out = append(out, [2]string{"fail", "learn.repo " + c.Learn.Repo + " is not a git checkout"})
	default:
		out = append(out, [2]string{"ok", "zmina's source: " + c.Learn.Repo})
	}

	if _, err := exec.LookPath("claude"); err != nil {
		out = append(out, [2]string{"fail", "claude is not on PATH: the weekly pass cannot run"})
	}

	st, err := readLearnState(c)

	switch {
	case err != nil:
		out = append(out, [2]string{"fail", err.Error() + ": no pass starts and the beat writes nothing until it reads"})
	case st.LastError != "":
		out = append(out, [2]string{"warn", "the last pass failed: " + st.LastError})
	case st.Passed != "":
		out = append(out, [2]string{"ok", "the last pass: the week of " + st.Passed})
	}

	return out
}
