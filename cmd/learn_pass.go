package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/doc"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/learn"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/limits"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/usage"
)

// learnSeat replaces the Claude seat in tests.
var learnSeat func(model string) lesson.Seat

// learnNow is the pass's clock: a test steps it.
var learnNow = time.Now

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

	c, err := a.LoadCrew()
	if err != nil {
		return err
	}

	now := learnNow()

	// A dry run reads and prints, with learn on or off: no lock, no state, no model.
	if dry {
		spent, err := learn.WeekSpend(c, now)
		if err != nil {
			return err
		}

		st := learn.LoadState(c)

		_, err = a.learnRunPass(ctx, c, st, now, c.Learn.RunWeekBudget()-max(spent, st.WeekSpent(learn.Monday(now, c.Location()))), true)

		return err
	}

	if carrier := a.learnCarrier(); carrier == nil || carrier.Path != c.Path {
		return cli.QuietRefusal(scheduled, "this crew does not carry learn (learn: on in the first crew of the node that has it)")
	}

	if !c.Learn.WeeklyOn() {
		return cli.QuietRefusal(scheduled, "learn.weekly is off in this crew's file")
	}

	monday := learn.Monday(now, c.Location())

	unlock, ok := learn.Lock(c)
	if !ok {
		return cli.QuietRefusal(scheduled, "the learn lock is taken: a count or a pass is going")
	}

	st, err := learn.ReadState(c)
	if err != nil {
		unlock()

		return fmt.Errorf("learn: the pass is not started, its state does not read: %w", err)
	}

	// One pass at a time, scheduled or not: the budget is held for the one going.
	if !st.Running.IsZero() && now.Sub(st.Running) < learn.RunStale {
		unlock()

		return cli.QuietRefusal(scheduled, "a pass is going since "+st.Running.In(c.Location()).Format("15:04"))
	}

	if scheduled && st.Passed == monday {
		unlock()

		return nil
	}

	// One question at a time: the week's question still waiting on the owner (or its pick on its task) is not
	// replaced, so an answer to it is never left unread.
	if st.Open != nil {
		unlock()

		return cli.QuietRefusal(scheduled, "the question "+st.Open.Ask+" of "+st.Open.Day+" is not settled yet: no new pass until it is")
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
			st.Charge(monday, st.Reserved)
		}

		if err := logCrewErr(c, "learn-cost", said); err != nil {
			unlock()

			return fmt.Errorf("learn: the pass is not started, the last one's cost is not in the log: %w", err)
		}
	}

	// The log's sum for the week is folded into the state's, saved with this pass's hold: a cost only the log holds (an
	// older zmina's) is kept once it has been read, and a log rotated, cut or lost later gives nothing back.
	spent, err := learn.WeekSpend(c, now)
	if err != nil {
		unlock()

		return fmt.Errorf("learn: the pass is not started: %w", err)
	}

	st.Raise(monday, spent)
	budget := c.Learn.RunWeekBudget() - st.WeekSpent(monday)

	st.Running, st.Reserved = now, max(budget, 0)
	if err := learn.SaveState(c, st); err != nil {
		unlock()

		return fmt.Errorf("learn: the pass is not started, its state does not save: %w", err)
	}

	unlock()

	res, perr := a.learnRunPass(ctx, c, st, now, budget, false)

	// The cost is in the log at once, lock or none: the log is what the week's budget is read from. One the log does
	// not take stays held in the state, and the next pass writes it before it starts.
	var unwritten error
	if res.Spent > 0 {
		unwritten = logCrewErr(c, "learn-cost", fmt.Sprintf("$%.2f", res.Spent))
	}

	unlock, ok = learn.LockWait(ctx, c, learn.LockWaitFor)
	if !ok {
		return fmt.Errorf("learn: the pass ran (%s) but its state is not written: the learn lock stayed taken", learn.Said(res, perr))
	}

	defer unlock()

	// A state that does not read now is not written over: its hold stays, and the next pass refuses until it reads.
	st, err = learn.ReadState(c)
	if err != nil {
		return errors.Join(fmt.Errorf("learn: the pass ran (%s) but its state does not read: %w", learn.Said(res, perr), err), unwritten)
	}

	st.Running, st.Reserved, st.Passed, st.LastError = time.Time{}, 0, monday, ""
	st.Charge(monday, res.Spent)

	if unwritten != nil {
		st.Reserved = res.Spent
		unwritten = fmt.Errorf("learn: the pass's cost $%.2f is not in the log, held for the next pass to write: %w",
			res.Spent, unwritten)
	}

	if perr != nil {
		perr = errors.Join(perr, unwritten)
		st.LastError = perr.Error()
		a.logCrew(c, "learn-failed", perr.Error())

		// A pass that failed before the seat spent anything is tried again on the next beat of the week.
		if res.Spent == 0 && !res.Ran {
			st.Passed = ""
		}

		if err := learn.SaveState(c, st); err != nil {
			return errors.Join(perr, err)
		}

		return cli.QuietRefusal(scheduled, perr.Error())
	}

	if st.Snoozed == nil {
		st.Snoozed = map[string]int{}
	}

	for _, r := range res.All {
		if !r.Risen {
			delete(st.Snoozed, r.Signal)
		}
	}

	for _, r := range res.Risen {
		st.Snoozed[r.Signal] = r.X
	}

	if res.Open != nil {
		st.Open = res.Open
	}

	if unwritten != nil {
		st.LastError = unwritten.Error()
	}

	if err := learn.SaveState(c, st); err != nil {
		return errors.Join(unwritten, err)
	}

	a.logCrew(c, "learn-pass", res.Said)
	fmt.Fprintln(a.Out, res.Said)

	return unwritten
}

// learnRunPass is the pass's work out of the lock; budget is what its seat may spend.
func (a *app) learnRunPass(ctx context.Context, c *crew.Crew, st learn.State, now time.Time, budget float64,
	dry bool,
) (learn.Result, error) {
	var res learn.Result

	last := learn.Yesterday(now, c.Location())
	first := learn.AddDays(last, -7*(learn.PassWeeks+learn.BaseWeeks)+1)
	rows, missed := a.learnRows(first, last)
	local := slices.Clone(rows)

	if c.Learn.Peers {
		peers := peersLearn(ctx, learn.PassWeeks+learn.BaseWeeks)
		rows = append(rows, peers.Rows...)
		missed = append(missed, peers.Problems...)
	}

	res.All = learn.Judge(rows, last, learn.PassWeeks, st.Snoozed)
	res.Risen = learn.Risen(res.All)

	if len(res.Risen) == 0 {
		res.Said = "nothing rose in the week to " + last + ": no model run"

		if dry {
			fmt.Fprintln(a.Out, res.Said)
		}

		return res, nil
	}

	if budget <= 0.05 && !dry {
		res.Said = fmt.Sprintf("%d rose, but the week's budget ($%.2f) is spent: no model run", len(res.Risen), c.Learn.RunWeekBudget())

		return res, nil
	}

	in := learn.Input{Day: last, Rises: res.Risen, Missed: missed, Examples: map[string][]learn.Example{}}

	for _, r := range res.All {
		if !r.Fresh() {
			in.Others = append(in.Others, r)
		}
	}

	tasks := a.learnExamples(&in, learn.AddDays(last, -6), last)
	in.Cost = a.learnCost(tasks, now.AddDate(0, 0, -35))
	in.Past = learn.PastOf(st)

	prompt, err := learn.Prompt(in)
	if err != nil {
		return res, err
	}

	if dry {
		fmt.Fprintln(a.Out, prompt)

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

	res.Ran = true
	res.Spent, err = lesson.Ask(ctx, seat, wt, prompt, learn.CandidateSchema, budget, &ans)

	if err != nil {
		return res, err
	}

	cands, err := learn.Vet(ans, res.Risen)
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

	body := learn.Report(last, crews, res.Risen, cands, ans.Note, learn.Checked(st), missed, res.Spent)

	rev, _, err := doc.Store{Dir: c.Layout().Docs()}.Save(learn.Doc, body, doc.SaveOpts{Force: true, By: "zmina learn",
		Note: "the week to " + last, At: now})
	if err != nil {
		return res, err
	}

	res.Said = fmt.Sprintf("%d rose, %d candidates: %s revision %d", len(res.Risen), len(cands), learn.Doc, rev.N)

	if len(cands) == 0 {
		return res, nil
	}

	id, err := a.learnAsk(c, cands, rev.N)
	if err != nil {
		return res, err
	}

	// A pick's verdict is counted on this node's history, so its base is this node's too.
	res.Open = &learn.Open{Ask: id, Day: last, Candidates: cands, Base: map[string]float64{}}
	for _, r := range learn.Judge(local, last, 1, nil) {
		res.Open.Base[r.Signal] = r.M
	}

	for _, r := range local {
		if !slices.Contains(res.Open.Crews, r.Crew) {
			res.Open.Crews = append(res.Open.Crews, r.Crew)
		}
	}

	slices.Sort(res.Open.Crews)

	res.Said += ", asked " + id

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

	err := a.WithState(func(s *shift.Shift) error {
		added, err := cli.AskStore(s.Crew).Add(ask, s.Now())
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

	for _, uc := range cli.LocalCrews(a.ExtraCrew()) {
		c, err := crew.Load(uc.Path)
		if err != nil {
			continue
		}

		deny, err := lesson.Deny(c)
		if err != nil {
			continue
		}

		evs, _ := cli.EventLog(c).Read(events.Filter{})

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
	prices, err := cost.Load(cli.PricesPath())
	if err != nil {
		return nil
	}

	cells, _ := usage.Cells(cli.LocalCrews(a.ExtraCrew()), "", since, prices)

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

	_ = a.ReadState(func(s *shift.Shift) error {
		held = s.PlanHeldFor(limits.PlanClaude, now)

		return nil
	})

	return held
}
