package cmd

import (
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/limits"
	"github.com/iamnikolie/zmina/internal/shift"
)

// The prune pass: once a week (lessons.prune on), a verdict on each rule lessons added to the instruction files and
// the removals as one draft MR. zmina never merges it: taking a rule away is the owner's.

// pruneTodoTitle is the owner's todo for a prune MR.
const pruneTodoTitle = "Rules to prune: MR to review"

// pruneReviewedKeep is how long a rule's last reading is remembered: one gone from the files falls out after it.
const pruneReviewedKeep = 180 * 24 * time.Hour

// pruneFinished asks the remote whether the prune MR is merged or gone; a seam for tests.
var pruneFinished = lesson.FinishedPrune

func (a *app) lessonPruneCommand() *cobra.Command {
	var dry, hand, scheduled bool

	c := &cobra.Command{
		Use:   "prune",
		Short: "Offer the rules to take out of the instruction files as one draft MR now (weekly with lessons.prune); --dry-run prints the verdicts",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.lessonPrune(cmd.Context(), dry, hand, scheduled)
		},
	}

	c.Flags().BoolVar(&dry, "dry-run", false, "run both seats and print the verdicts; nothing is pushed, works with pruning off")
	c.Flags().BoolVar(&hand, "hand", false, "also the rules written by hand, this pass (lessons.prune.hand: every pass)")
	c.Flags().BoolVar(&scheduled, "scheduled", false, "started by the ticker")
	_ = c.Flags().MarkHidden("scheduled")

	return c
}

// pruneRun is what the lock-held start of a pass hands to the part that runs outside it.
type pruneRun struct {
	cfg   lesson.Config
	opt   lesson.PruneOptions
	model string
	dir   string
	crew  *crew.Crew
}

// lessonPrune runs one pass: the start under the lock, the seats and git outside it, the record under the lock again.
func (a *app) lessonPrune(ctx context.Context, dry, hand, scheduled bool) error {
	var run pruneRun

	err := a.withState(func(s *shift.Shift) error {
		r, err := pruneStart(s, dry, hand, scheduled)
		run = r

		return err
	})
	if err != nil || run.crew == nil {
		return err
	}

	if ctx == nil {
		ctx = context.Background()
	}

	seat := lesson.ClaudeSeatIn(crew.ExpandHome(run.crew.Namespace), run.model)
	if lessonSeat != nil {
		seat = lessonSeat(run.model)
	}

	res, perr := lesson.PruneRules(ctx, run.cfg, run.opt, seat)

	if dry {
		a.printPrune(res, run)

		if err := lesson.DropPruneBranch(run.cfg.Repo, res); err != nil {
			fmt.Fprintf(a.err, "zmina: warning: the dry run's %v\n", err)
		}

		return errors.Join(perr, a.withState(func(s *shift.Shift) error { return pruneFinish(s, run, res, perr, true) }))
	}

	if perr == nil && len(res.Pruned) > 0 {
		title := fmt.Sprintf("Prune %s: %d rules out of the %s crew's files", run.cfg.Now.Format("2006-01-02"),
			len(res.Pruned), run.crew.Name)
		desc := fmt.Sprintf("%d rules taken out, one commit each (its message: the rule, the verdict, the evidence). "+
			"%d bytes fewer for every turn that reads these files. %d held back: zmina todo on the crew's cockpit. Drafted "+
			"by zmina; it never merges this MR.", len(res.Pruned), res.Saved(), len(res.Held))

		perr = lesson.PushPrune(run.cfg, &res, title, desc)
		if perr == nil && res.MRURL != "" {
			res.Draft, res.DraftVia = lesson.ReadDraft(res.MRURL)
		}
	}

	if !res.Pushed {
		// Nothing pushed: the branch was only the pass's scaffolding. One the pass did not cut is never touched.
		if err := lesson.DropPruneBranch(run.cfg.Repo, res); err != nil {
			fmt.Fprintf(a.err, "zmina: warning: %v\n", err)
		}
	}

	err = a.withState(func(s *shift.Shift) error { return pruneFinish(s, run, res, perr, false) })
	if perr != nil {
		return perr
	}

	a.printPrune(res, run)

	return err
}

// pruneStart decides under the lock whether a pass goes, and marks it running.
func pruneStart(s *shift.Shift, dry, hand, scheduled bool) (pruneRun, error) {
	c := s.Crew
	dir := lessonDir(c)

	if (!c.Lessons.On || !c.Lessons.Prune.On) && !dry {
		return pruneRun{}, errors.New("pruning is off for this crew: lessons: {prune: on} in its crew file turns the weekly pass on")
	}

	pst, err := lesson.LoadPruneState(dir)
	if err != nil {
		return pruneRun{}, err
	}

	if !pst.Running.IsZero() && s.Now().Sub(pst.Running) < lessonsRunStale {
		return pruneRun{}, quiet(scheduled, "a prune pass is already going since "+pst.Running.Local().Format(time.TimeOnly))
	}

	if lst, _ := lesson.LoadState(dir); !lst.Running.IsZero() && s.Now().Sub(lst.Running) < lessonsRunStale {
		return pruneRun{}, quiet(scheduled, "a lessons run is going since "+lst.Running.Local().Format(time.TimeOnly))
	}

	// One prune MR at a time: the next pass would offer the same removals again.
	if pst.Open != nil && !dry {
		return pruneRun{}, quiet(scheduled, "the prune MR "+or(pst.Open.URL, pst.Open.Branch)+" waits on the owner: the next pass waits for it")
	}

	if pst.Held != "" && scheduled {
		return pruneRun{}, quiet(scheduled, "held after a refused push ("+pst.Held+"): zmina lesson prune tries again")
	}

	repo, branch, err := lessonsRepoOf(c)
	if err != nil {
		return pruneRun{}, err
	}

	// The pass counts against the lessons' week, with the daily runs.
	spent := lessonsWeekSpend(c, s.Now())
	budget := min(c.Lessons.Prune.RunBudget(), c.Lessons.RunWeekBudget()-spent)

	if budget < 0.5 {
		s.Log("ticker", "prune-skipped", "", fmt.Sprintf("week budget spent: $%.2f of $%.2f", spent, c.Lessons.RunWeekBudget()))

		if scheduled {
			// The week is spent: the pass waits for the next week's slot rather than ask at every beat.
			pst.LastRun = s.Now()
			_ = lesson.SavePruneState(dir, pst)
		}

		return pruneRun{}, quiet(scheduled, fmt.Sprintf("this week's lessons budget is spent ($%.2f of $%.2f)", spent,
			c.Lessons.RunWeekBudget()))
	}

	deny, err := lessonDeny(c)
	if err != nil {
		s.Log("ticker", "prune-failed", "", err.Error())

		return pruneRun{}, err
	}

	pst.Running = s.Now()
	if err := lesson.SavePruneState(dir, pst); err != nil {
		return pruneRun{}, err
	}

	opt := lesson.PruneOptions{Hand: hand || c.Lessons.Prune.Hand, Max: c.Lessons.Prune.RunMax(), Reviewed: pst.Reviewed}

	// The rules zmina landed that are on probation stay out of the pass until it ends (lesson.Config.Probation).
	var trial []lesson.Lesson

	items, _ := lessonStore(c).All()
	for _, l := range items {
		if l.OnProbation(s.Now(), c.Lessons.ProbationD()) {
			trial = append(trial, l)
		}
	}

	what := "lesson rules"
	if opt.Hand {
		what += " and hand-written ones"
	}

	s.Log("ticker", "prune", "", fmt.Sprintf("%s, %s on %s", what, c.Lessons.RunModel(), filepath.Base(repo)))

	return pruneRun{
		cfg: lesson.Config{Repo: repo, Branch: branch, Agents: c.Agents, Roles: c.Names(), Targets: lessonTargets(c, repo),
			Work: filepath.Join(dir, "work"), Deny: deny, Budget: budget, Now: s.Now(), Probation: trial},
		opt: opt, model: c.Lessons.RunModel(), dir: dir, crew: c,
	}, nil
}

// pruneFinish records a pass under the lock: the rules read, the open MR, the owner's todo, the cost.
func pruneFinish(s *shift.Shift, run pruneRun, res lesson.PruneResult, runErr error, dry bool) error {
	pst, err := lesson.LoadPruneState(run.dir)
	if err != nil {
		return err
	}

	pst.Running, pst.LastCost = time.Time{}, res.Cost

	if res.Cost > 0 {
		// Logged as the lessons' cost: zmina usage sums it with theirs, and the week's budget holds both.
		s.Log("ticker", "lessons-cost", "", fmt.Sprintf("$%.2f prune", res.Cost))
	}

	if dry {
		return lesson.SavePruneState(run.dir, pst)
	}

	pst.LastRun, pst.LastError = s.Now(), ""

	if runErr != nil {
		pst.LastError = runErr.Error()
		s.Log("ticker", "prune-failed", "", runErr.Error())
		s.AddNotes([]string{clip(fmt.Sprintf("lessons prune pass failed: %v", runErr), 300)})

		if res.PushRefused {
			pst.Held = runErr.Error()
		}

		return lesson.SavePruneState(run.dir, pst)
	}

	// What the seat read is read again last; a rule the files lost long ago is forgotten.
	if pst.Reviewed == nil {
		pst.Reviewed = map[string]time.Time{}
	}

	for _, id := range res.Reviewed {
		pst.Reviewed[id] = s.Now()
	}

	for id, at := range pst.Reviewed {
		if s.Now().Sub(at) > pruneReviewedKeep {
			delete(pst.Reviewed, id)
		}
	}

	if !res.Pushed {
		s.Log("ticker", "prune-none", "", fmt.Sprintf("read %d of %d lesson rules%s, kept %d, held back %d", res.Read,
			res.Rules, onTrialNote(res), len(res.Kept), len(res.Held)))

		if len(res.Held) > 0 {
			// Held back is hygiene, not the owner's: the dispatcher sees it, as the lessons run's questions.
			s.AddNotes([]string{clip("Prune: held back (not put to the owner): "+strings.Join(res.Held, "; "), 600)})
		}

		return lesson.SavePruneState(run.dir, pst)
	}

	pst.Held = ""

	var problems lessonProblems

	ask, err := askStore(s.Crew).Add(asks.Ask{Kind: asks.Check, Title: pruneTodoTitle, Text: pruneTodoText(res, run),
		Role: "ticker", By: "ticker"}, s.Now())
	if err != nil {
		problems.add("the owner's todo for the prune MR", err)

		ask.ID = ""
	}

	var ids []string
	for _, p := range res.Pruned {
		ids = append(ids, p.ID)
	}

	// The MR is on the remote: recorded as open even when its todo could not be written, or the next pass would open
	// another.
	pst.Open = &lesson.Open{Branch: res.Branch, Target: run.cfg.Branch, URL: res.MRURL, Base: res.Base, Tip: res.Tip,
		IDs: ids, Applied: ids, Todo: ask.ID, Opened: s.Now()}

	s.Log("ticker", "prune-mr", "", strings.TrimSpace(or(res.MRURL, res.Branch)+" "+ask.ID))
	s.Log("ticker", "prune-draft", "", lessonDraftLine(lesson.Result{Branch: res.Branch, MRURL: res.MRURL,
		Draft: res.Draft, DraftVia: res.DraftVia}, run.cfg.Remote))

	if perr := problems.report(s); perr != nil {
		pst.LastError = perr.Error()

		return shift.Partial(errors.Join(perr, lesson.SavePruneState(run.dir, pst)))
	}

	return lesson.SavePruneState(run.dir, pst)
}

// pruneTodoText is the owner's todo for a prune MR: each rule with its verdict and evidence, each file's size before
// and after and who saves it, what was held back.
func pruneTodoText(res lesson.PruneResult, run pruneRun) string {
	var b strings.Builder

	if res.Draft == "no" {
		fmt.Fprintf(&b, "NOT A DRAFT: GitLab holds %s as a ready MR (read by %s); mark it draft before anyone merges "+
			"it by mistake. ", res.MRURL, res.DraftVia)
	}

	fmt.Fprintf(&b, "Draft MR %s on %s: %d rules out of the instruction files, one commit each. Review and merge it "+
		"in GitLab; zmina never merges it, whatever lessons.merge says. Mark this done if you close it instead.",
		or(res.MRURL, res.Branch), filepath.Base(run.cfg.Repo), len(res.Pruned))

	if res.PushNote != "" {
		b.WriteString(" " + res.PushNote + ".")
	}

	b.WriteString(pruneLines(res, run))

	return b.String()
}

// pruneLines is a pass's rules, sizes and held-back proposals, a line each.
func pruneLines(res lesson.PruneResult, run pruneRun) string {
	var b strings.Builder

	for _, p := range res.Pruned {
		fmt.Fprintf(&b, "\n- %s %s (%s): %s", p.ID, p.Verdict, p.File, clip(strings.Join(strings.Fields(p.Rule), " "), 160))

		if p.With != "" {
			fmt.Fprintf(&b, " With: %s.", clip(strings.Join(strings.Fields(p.With), " "), 120))
		}

		fmt.Fprintf(&b, " Evidence: %s", clip(p.Evidence, 200))
	}

	if len(res.Sizes) > 0 {
		b.WriteString("\nSizes:")

		for _, f := range res.Sizes {
			fmt.Fprintf(&b, "\n- %s %d -> %d bytes (%s)", f.File, f.Before, f.After,
				turnSaving(f.Before-f.After, readers(run.cfg, f.File)))
		}

		fmt.Fprintf(&b, "\nIn all %d bytes fewer, about %d tokens.", res.Saved(), tokens(res.Saved()))
	}

	for _, h := range res.Held {
		b.WriteString("\nHeld back, not in the MR: " + h)
	}

	fmt.Fprintf(&b, "\nRead %d of %d lesson rules%s; kept %d.", res.Read, res.Rules, onTrialNote(res), len(res.Kept))

	return b.String()
}

// tokens is a size in bytes as tokens, roughly (four bytes a token for English prose and markdown).
func tokens(bytes int64) int64 { return (bytes + 2) / 4 }

func turnSaving(saved int64, who string) string {
	return fmt.Sprintf("-%d, about %d tokens on %s", saved, tokens(saved), who)
}

// readers says whose turns read an instruction file: the repository's CLAUDE.md or AGENTS.md every seat's, a role's
// AGENT.md that role's (and a target the roles' it serves), a SKILL.md a turn's that loaded the skill.
func readers(cfg lesson.Config, file string) string {
	if file == "CLAUDE.md" || file == "AGENTS.md" {
		return "every seat's turn"
	}

	if strings.HasSuffix(file, "/SKILL.md") {
		return "a turn that loads the skill " + path.Base(path.Dir(file))
	}

	var roles []string

	for _, r := range cfg.Roles {
		if cfg.Targets[r] == file {
			roles = append(roles, r)
		}
	}

	if len(roles) == 0 {
		if rel := lesson.AgentsRel(cfg); rel != "" {
			if dir, ok := strings.CutPrefix(path.Dir(file), rel+"/"); ok && !strings.Contains(dir, "/") {
				roles = append(roles, dir)
			}
		}
	}

	if len(roles) == 0 {
		return "the turns that read it"
	}

	return "each turn of " + strings.Join(roles, ", ")
}

func (a *app) printPrune(res lesson.PruneResult, run pruneRun) {
	for _, p := range res.Pruned {
		fmt.Fprintf(a.out, "%s %s (%s, %s): %s\n", p.ID, p.Verdict, p.File, shortSHA(p.Commit), p.Evidence)
	}

	for _, h := range res.Held {
		fmt.Fprintln(a.out, "held:", h)
	}

	for _, f := range res.Sizes {
		fmt.Fprintf(a.out, "%s %d -> %d bytes (%s)\n", f.File, f.Before, f.After, turnSaving(f.Before-f.After, readers(run.cfg, f.File)))
	}

	fmt.Fprintf(a.out, "read %d of %d lesson rules%s, kept %d\n", res.Read, res.Rules, onTrialNote(res), len(res.Kept))

	switch {
	case res.MRURL != "":
		fmt.Fprintln(a.out, "draft MR:", res.MRURL)
	case res.Pushed:
		fmt.Fprintln(a.out, "pushed", res.Branch+";", res.PushNote)
	}

	fmt.Fprintf(a.out, "cost $%.2f\n", res.Cost)
}

// pruneBeat is the ticker's part: follow the open prune MR (hourly) and start the week's pass when one is due, in a
// process of its own.
func (a *app) pruneBeat(now time.Time) {
	var (
		c   *crew.Crew
		pst lesson.PruneState
		due bool
	)

	_ = a.readState(func(s *shift.Shift) error {
		c = s.Crew
		pst, _ = lesson.LoadPruneState(lessonDir(c))
		lst, _ := lesson.LoadState(lessonDir(c))
		due = pruneDue(c, pst, lst, now) && !s.PlanHeldFor(limits.PlanClaude, now)

		return nil
	})

	if c == nil {
		return
	}

	// An open MR is followed even once pruning is turned off: the owner's todo must still close with it.
	if pst.Open != nil {
		a.pruneFollow(c, pst, now)

		return
	}

	if due {
		a.spawnLessons(c, "prune")
	}
}

// pruneDue reports whether the week's pass should start: on, this week's slot (its day at the lessons' time) passed
// and no pass since, no MR open, not held, nothing running.
func pruneDue(c *crew.Crew, pst lesson.PruneState, lst lesson.RunState, now time.Time) bool {
	if !c.Lessons.On || !c.Lessons.Prune.On || pst.Open != nil || pst.Held != "" {
		return false
	}

	if !pst.Running.IsZero() && now.Sub(pst.Running) < lessonsRunStale ||
		!lst.Running.IsZero() && now.Sub(lst.Running) < lessonsRunStale {
		return false
	}

	slot := pruneSlot(c, now)

	return !now.Before(slot) && pst.LastRun.Before(slot)
}

// pruneSlot is the last start of the week's pass at or before now: its weekday at the lessons' time, the crew's clock.
func pruneSlot(c *crew.Crew, now time.Time) time.Time {
	local := now.In(c.Location())
	h, m := c.Lessons.RunAt()
	slot := time.Date(local.Year(), local.Month(), local.Day(), h, m, 0, 0, local.Location())
	slot = slot.AddDate(0, 0, -((int(local.Weekday())-int(c.Lessons.Prune.RunDay()))+7)%7)

	if slot.After(local) {
		slot = slot.AddDate(0, 0, -7)
	}

	return slot
}

// pruneFollow looks at the open prune MR: merged or gone on the remote (or its todo marked done) settles it, closes the
// todo and brings the roles' checkout up to a merge, or gives the owner the one command.
func (a *app) pruneFollow(c *crew.Crew, pst lesson.PruneState, now time.Time) {
	open := pst.Open

	ownerDone := false
	if ask, err := askStore(c).Get(open.Todo); err == nil && !ask.Open() {
		ownerDone = true
	}

	look := ownerDone && now.Sub(pst.Checked) >= lessonsRecheck || now.Sub(pst.Checked) >= lessonsCheckEvery
	if !look {
		return
	}

	repo, _, _ := lessonsRepoOf(c)
	done, merged := false, false

	if repo == "" {
		done = ownerDone
	} else if d, m, err := pruneFinished(repo, "origin", open.Branch, open.Target, open.Base, open.Tip, open.Applied); err == nil {
		done, merged = d || ownerDone, m
	}

	var catchupCmd string

	if done && merged && repo != "" {
		if ok, cmdLine := lesson.Catchup(repo, "origin", open.Target); !ok {
			catchupCmd = cmdLine
		}
	}

	err := a.withState(func(s *shift.Shift) error {
		cur, err := lesson.LoadPruneState(lessonDir(c))
		if err != nil || cur.Open == nil || cur.Open.Branch != open.Branch {
			return err
		}

		cur.Checked = now

		if !done {
			return lesson.SavePruneState(lessonDir(c), cur)
		}

		var problems lessonProblems

		what := "closed"
		if merged {
			what = "merged"
		}

		if ask, err := askStore(s.Crew).Get(cur.Open.Todo); err == nil && ask.Open() {
			if _, err := askStore(s.Crew).Close(ask.ID, asks.Done, "the prune MR was "+what, s.Now()); err != nil {
				problems.add("todo "+ask.ID, err)
			}
		}

		if catchupCmd != "" {
			if _, err := askStore(s.Crew).Add(asks.Ask{Kind: asks.Check, Title: "Pull the pruned rules",
				Text: "The prune MR is merged, but the checkout the roles read is ahead, dirty or on another branch, so " +
					"zmina left it alone. Bring it up with: " + catchupCmd, Role: "ticker", By: "ticker"}, s.Now()); err != nil {
				problems.add("the todo to pull the pruned rules", err)
			}
		}

		s.Log("ticker", "prune-"+what, "", or(cur.Open.URL, cur.Open.Branch))
		cur.Open, cur.Catchup = nil, catchupCmd

		return shift.Partial(errors.Join(problems.report(s), lesson.SavePruneState(lessonDir(c), cur)))
	})
	if err != nil {
		a.printTick([]string{"lessons prune: " + strings.ReplaceAll(err.Error(), "\n", "; ")})
	}
}

// pruneLine is what ls says of the prune pass, beside the lessons: the open MR, a hold, the last failure.
func pruneLine(c *crew.Crew) []string {
	pst, err := lesson.LoadPruneState(lessonDir(c))
	if err != nil {
		return []string{"prune: " + err.Error()}
	}

	switch {
	case pst.Open != nil:
		return []string{"prune MR open " + or(pst.Open.URL, pst.Open.Branch)}
	case !c.Lessons.On || !c.Lessons.Prune.On:
		return nil
	case pst.Held != "":
		return []string{"prune held after a refused push: zmina lesson prune tries again"}
	case pst.LastError != "":
		return []string{"last prune failed: " + pst.LastError}
	}

	return nil
}

// pruneDoctor checks a crew with pruning on: when the pass runs and what it reads, the last pass's failure.
func pruneDoctor(c *crew.Crew) [][2]string {
	if !c.Lessons.Prune.On {
		return nil
	}

	h, m := c.Lessons.RunAt()
	what := "lesson rules"

	if c.Lessons.Prune.Hand {
		what += " and hand-written ones"
	}

	out := [][2]string{{"ok", fmt.Sprintf("prune on · %s after %02d:%02d, $%.0f a pass, %s, %d at most", c.Lessons.Prune.RunDay(),
		h, m, c.Lessons.Prune.RunBudget(), what, c.Lessons.Prune.RunMax())}}

	if pst, err := lesson.LoadPruneState(lessonDir(c)); err != nil {
		out = append(out, [2]string{"warn", err.Error()})
	} else if pst.LastError != "" {
		out = append(out, [2]string{"warn", "the last prune pass failed: " + pst.LastError})
	}

	return out
}

// onTrialNote says how many lesson rules a pass left out for their probation; empty when none.
func onTrialNote(res lesson.PruneResult) string {
	if res.Trial == 0 {
		return ""
	}

	return fmt.Sprintf(" (%d more on probation, left for later)", res.Trial)
}
