package lesson

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
)

// The prune pass: once a week (lessons.prune on), a verdict on each rule lessons added to the instruction files and
// the removals as one draft MR. zmina never merges it: taking a rule away is the owner's. This file is the crew's side of
// it: the start of a pass under the state lock and its record, the owner's todo text, the beat's due check and doctor's.

// PruneTodoTitle is the owner's todo for a prune MR.
const PruneTodoTitle = "Rules to prune: MR to review"

// pruneReviewedKeep is how long a rule's last reading is remembered: one gone from the files falls out after it.
const pruneReviewedKeep = 180 * 24 * time.Hour

// PruneRun is what the lock-held start of a pass hands to the part that runs outside it.
type PruneRun struct {
	Cfg   Config
	Opt   PruneOptions
	Model string
	Dir   string
	Crew  *crew.Crew
}

// PruneStart decides under the lock whether a pass goes, and marks it running.
func PruneStart(s *shift.Shift, dry, hand, scheduled bool) (PruneRun, error) {
	c := s.Crew
	dir := lessonDir(c)

	if (!c.Lessons.On || !c.Lessons.Prune.On) && !dry {
		return PruneRun{}, errors.New("pruning is off for this crew: lessons: {prune: on} in its crew file turns the weekly pass on")
	}

	pst, err := LoadPruneState(dir)
	if err != nil {
		return PruneRun{}, err
	}

	if !pst.Running.IsZero() && s.Now().Sub(pst.Running) < RunStale {
		return PruneRun{}, quiet(scheduled, "a prune pass is already going since "+pst.Running.Local().Format(time.TimeOnly))
	}

	if lst, _ := LoadState(dir); !lst.Running.IsZero() && s.Now().Sub(lst.Running) < RunStale {
		return PruneRun{}, quiet(scheduled, "a lessons run is going since "+lst.Running.Local().Format(time.TimeOnly))
	}

	// One prune MR at a time: the next pass would offer the same removals again.
	if pst.Open != nil && !dry {
		return PruneRun{}, quiet(scheduled, "the prune MR "+txt.IfEmpty(pst.Open.URL, pst.Open.Branch)+" waits on the owner: the next pass waits for it")
	}

	if pst.Held != "" && scheduled {
		return PruneRun{}, quiet(scheduled, "held after a refused push ("+pst.Held+"): zmina lesson prune tries again")
	}

	repo, branch, err := RepoOf(c)
	if err != nil {
		return PruneRun{}, err
	}

	// The pass counts against the lessons' week, with the daily runs.
	spent := lessonsWeekSpend(c, s.Now())
	budget := min(c.Lessons.Prune.RunBudget(), c.Lessons.RunWeekBudget()-spent)

	if budget < 0.5 {
		s.Log("ticker", "prune-skipped", "", fmt.Sprintf("week budget spent: $%.2f of $%.2f", spent, c.Lessons.RunWeekBudget()))

		if scheduled {
			// The week is spent: the pass waits for the next week's slot rather than ask at every beat.
			pst.LastRun = s.Now()
			_ = SavePruneState(dir, pst)
		}

		return PruneRun{}, quiet(scheduled, fmt.Sprintf("this week's lessons budget is spent ($%.2f of $%.2f)", spent,
			c.Lessons.RunWeekBudget()))
	}

	deny, err := Deny(c)
	if err != nil {
		s.Log("ticker", "prune-failed", "", err.Error())

		return PruneRun{}, err
	}

	pst.Running = s.Now()
	if err := SavePruneState(dir, pst); err != nil {
		return PruneRun{}, err
	}

	opt := PruneOptions{Hand: hand || c.Lessons.Prune.Hand, Max: c.Lessons.Prune.RunMax(), Reviewed: pst.Reviewed}

	// The rules zmina landed that are on probation stay out of the pass until it ends (lesson.Config.Probation).
	var trial []Lesson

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

	return PruneRun{
		Cfg: Config{Repo: repo, Branch: branch, Agents: c.Agents, Roles: c.Names(), Targets: Targets(c, repo),
			Work: filepath.Join(dir, "work"), Deny: deny, Budget: budget, Now: s.Now(), Probation: trial},
		Opt: opt, Model: c.Lessons.RunModel(), Dir: dir, Crew: c,
	}, nil
}

// PruneFinish records a pass under the lock: the rules read, the open MR, the owner's todo, the cost.
func PruneFinish(s *shift.Shift, run PruneRun, res PruneResult, runErr error, dry bool) error {
	pst, err := LoadPruneState(run.Dir)
	if err != nil {
		return err
	}

	pst.Running, pst.LastCost = time.Time{}, res.Cost

	if res.Cost > 0 {
		// Logged as the lessons' cost: zmina usage sums it with theirs, and the week's budget holds both.
		s.Log("ticker", "lessons-cost", "", fmt.Sprintf("$%.2f prune", res.Cost))
	}

	if dry {
		return SavePruneState(run.Dir, pst)
	}

	pst.LastRun, pst.LastError = s.Now(), ""

	if runErr != nil {
		pst.LastError = runErr.Error()
		s.Log("ticker", "prune-failed", "", runErr.Error())
		s.AddNotes([]string{txt.Clip(fmt.Sprintf("lessons prune pass failed: %v", runErr), 300)})

		if res.PushRefused {
			pst.Held = runErr.Error()
		}

		return SavePruneState(run.Dir, pst)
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
			res.Rules, OnTrialNote(res), len(res.Kept), len(res.Held)))

		if len(res.Held) > 0 {
			// Held back is hygiene, not the owner's: the dispatcher sees it, as the lessons run's questions.
			s.AddNotes([]string{txt.Clip("Prune: held back (not put to the owner): "+strings.Join(res.Held, "; "), 600)})
		}

		return SavePruneState(run.Dir, pst)
	}

	pst.Held = ""

	var problems Problems

	ask, err := askStore(s.Crew).Add(asks.Ask{Kind: asks.Check, Title: PruneTodoTitle, Text: pruneTodoText(res, run),
		Role: "ticker", By: "ticker"}, s.Now())
	if err != nil {
		problems.Add("the owner's todo for the prune MR", err)

		ask.ID = ""
	}

	var ids []string
	for _, p := range res.Pruned {
		ids = append(ids, p.ID)
	}

	// The MR is on the remote: recorded as open even when its todo could not be written, or the next pass would open
	// another.
	pst.Open = &Open{Branch: res.Branch, Target: run.Cfg.Branch, URL: res.MRURL, Base: res.Base, Tip: res.Tip,
		IDs: ids, Applied: ids, Todo: ask.ID, Opened: s.Now()}

	s.Log("ticker", "prune-mr", "", strings.TrimSpace(txt.IfEmpty(res.MRURL, res.Branch)+" "+ask.ID))
	s.Log("ticker", "prune-draft", "", DraftLine(Result{Branch: res.Branch, MRURL: res.MRURL,
		Draft: res.Draft, DraftVia: res.DraftVia}, run.Cfg.Remote))

	if perr := problems.Report(s); perr != nil {
		pst.LastError = perr.Error()

		return shift.Partial(errors.Join(perr, SavePruneState(run.Dir, pst)))
	}

	return SavePruneState(run.Dir, pst)
}

// pruneTodoText is the owner's todo for a prune MR: each rule with its verdict and evidence, each file's size before
// and after and who saves it, what was held back.
func pruneTodoText(res PruneResult, run PruneRun) string {
	var b strings.Builder

	if res.Draft == "no" {
		fmt.Fprintf(&b, "NOT A DRAFT: GitLab holds %s as a ready MR (read by %s); mark it draft before anyone merges "+
			"it by mistake. ", res.MRURL, res.DraftVia)
	}

	fmt.Fprintf(&b, "Draft MR %s on %s: %d rules out of the instruction files, one commit each. Review and merge it "+
		"in GitLab; zmina never merges it, whatever lessons.merge says. Mark this done if you close it instead.",
		txt.IfEmpty(res.MRURL, res.Branch), filepath.Base(run.Cfg.Repo), len(res.Pruned))

	if res.PushNote != "" {
		b.WriteString(" " + res.PushNote + ".")
	}

	b.WriteString(pruneLines(res, run))

	return b.String()
}

// pruneLines is a pass's rules, sizes and held-back proposals, a line each.
func pruneLines(res PruneResult, run PruneRun) string {
	var b strings.Builder

	for _, p := range res.Pruned {
		fmt.Fprintf(&b, "\n- %s %s (%s): %s", p.ID, p.Verdict, p.File, txt.Clip(strings.Join(strings.Fields(p.Rule), " "), 160))

		if p.With != "" {
			fmt.Fprintf(&b, " With: %s.", txt.Clip(strings.Join(strings.Fields(p.With), " "), 120))
		}

		fmt.Fprintf(&b, " Evidence: %s", txt.Clip(p.Evidence, 200))
	}

	if len(res.Sizes) > 0 {
		b.WriteString("\nSizes:")

		for _, f := range res.Sizes {
			fmt.Fprintf(&b, "\n- %s %d -> %d bytes (%s)", f.File, f.Before, f.After,
				TurnSaving(f.Before-f.After, Readers(run.Cfg, f.File)))
		}

		fmt.Fprintf(&b, "\nIn all %d bytes fewer, about %d tokens.", res.Saved(), tokens(res.Saved()))
	}

	for _, h := range res.Held {
		b.WriteString("\nHeld back, not in the MR: " + h)
	}

	fmt.Fprintf(&b, "\nRead %d of %d lesson rules%s; kept %d.", res.Read, res.Rules, OnTrialNote(res), len(res.Kept))

	return b.String()
}

// tokens is a size in bytes as tokens, roughly (four bytes a token for English prose and markdown).
func tokens(bytes int64) int64 { return (bytes + 2) / 4 }

func TurnSaving(saved int64, who string) string {
	return fmt.Sprintf("-%d, about %d tokens on %s", saved, tokens(saved), who)
}

// Readers says whose turns read an instruction file: the repository's CLAUDE.md or AGENTS.md every seat's, a role's
// AGENT.md that role's (and a target the roles' it serves), a SKILL.md a turn's that loaded the skill.
func Readers(cfg Config, file string) string {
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
		if rel := AgentsRel(cfg); rel != "" {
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

// PruneDue reports whether the week's pass should start: on, this week's slot (its day at the lessons' time) passed
// and no pass since, no MR open, not held, nothing running.
func PruneDue(c *crew.Crew, pst PruneState, lst RunState, now time.Time) bool {
	if !c.Lessons.On || !c.Lessons.Prune.On || pst.Open != nil || pst.Held != "" {
		return false
	}

	if !pst.Running.IsZero() && now.Sub(pst.Running) < RunStale ||
		!lst.Running.IsZero() && now.Sub(lst.Running) < RunStale {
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

// pruneLine is what ls says of the prune pass, beside the lessons: the open MR, a hold, the last failure.
func pruneLine(c *crew.Crew) []string {
	pst, err := LoadPruneState(lessonDir(c))
	if err != nil {
		return []string{"prune: " + err.Error()}
	}

	switch {
	case pst.Open != nil:
		return []string{"prune MR open " + txt.IfEmpty(pst.Open.URL, pst.Open.Branch)}
	case !c.Lessons.On || !c.Lessons.Prune.On:
		return nil
	case pst.Held != "":
		return []string{"prune held after a refused push: zmina lesson prune tries again"}
	case pst.LastError != "":
		return []string{"last prune failed: " + pst.LastError}
	}

	return nil
}

// PruneDoctor checks a crew with pruning on: when the pass runs and what it reads, the last pass's failure.
func PruneDoctor(c *crew.Crew) [][2]string {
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

	if pst, err := LoadPruneState(lessonDir(c)); err != nil {
		out = append(out, [2]string{"warn", err.Error()})
	} else if pst.LastError != "" {
		out = append(out, [2]string{"warn", "the last prune pass failed: " + pst.LastError})
	}

	return out
}

// OnTrialNote says how many lesson rules a pass left out for their probation; empty when none.
func OnTrialNote(res PruneResult) string {
	if res.Trial == 0 {
		return ""
	}

	return fmt.Sprintf(" (%d more on probation, left for later)", res.Trial)
}
