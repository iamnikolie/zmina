package cockpit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/budget"
	"github.com/iamnikolie/zmina/internal/cli/ops/worklist"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/crewname"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/plain"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/spf13/cobra"
)

// The owner's layer: every live work, step and ask said again for the owner by a small model, once for each version of
// the record, and kept beside it (internal/plain). The roles keep writing for each other as they do; the board shows the
// owner this layer, and the roles' text only when he unfolds it.

const (
	plainModel   = "haiku"
	plainBudget  = 0.05
	plainTimeout = 2 * time.Minute
	// plainRunMax is how many records one run makes; plainEvery how often the ticker starts a run.
	plainRunMax = 12
	plainEvery  = 2 * time.Minute
	// plainCapDefault is the daily cap in dollars when the owner set none in the cockpit's settings.
	plainCapDefault = 3.0
	// plainAskedMax and plainHandoffMax are how much of a step's brief and handoff the model is given.
	plainAskedMax   = 3000
	plainHandoffMax = 4000
)

// plainSeat runs the model; tests replace it.
var plainSeat = func(namespace string) lesson.Seat {
	return lesson.ClaudeSeatWithin(namespace, plainModel, plainTimeout)
}

// plainLedger is the machine's daily spend on the layer, shared by its crews; a variable so tests can move it.
var plainLedger = func() plain.Ledger {
	return plain.Ledger{Path: crew.ExpandHome("~/.zmina/plain-spend.json")}
}

func plainStore(c *crew.Crew) *plain.Store { return plain.In(c.StateDir()) }

// plainLang is the language the layer is written in: the cockpit's choice, else the crew's owner_lang, else English.
func plainLang(c *crew.Crew) string {
	if l := readUISettings().Lang; l != "" {
		return l
	}

	if c.OwnerLang != "" {
		return c.OwnerLang
	}

	return "en"
}

// plainCap is the daily cap in dollars: the cockpit's setting, else the default; 0 turns the layer off.
func plainCap() float64 {
	if c := readUISettings().PlainCap; c != nil {
		return *c
	}

	return plainCapDefault
}

// plainJob is one record to say for the owner.
type plainJob struct {
	kind, id, print, lang string
	prompt, schema        string
	// options is how many options the ask has (its plain ones must match); checks how many done-check lines the step's
	// work has.
	options, checks int
	// doneWhen is a work's done check, kept with its entry.
	doneWhen string
	// workID scopes a closed step's cache, checklist names its exact check lines.
	workID, checklist string
	// closed: a step that closed (did, met), not one going (now).
	closed bool
	// order sorts the queue: works, steps going, asks, steps closed; newest first within each.
	order int
	at    time.Time
}

// plainVersion is the prompts' version: a change to them that should remake what was made raises it.
const plainVersion = "4:"

const plainHead = "You write for the owner of an AI team: a busy person who does not read the team's internal notes. " +
	"Write every field meant for him in the language with the code %q: everyday words, short, concrete. Never write task, " +
	"work or ask ids (like T-12, W-3, A-5), commit hashes, file names, paths, commands, flags or role names: say what it " +
	"means for him instead. Product and tool names are fine. Do not invent what the text does not say: no condition, " +
	"result, blocker or decision that is not written there. Names: %s are teams, not servers; dev, lead, devops, " +
	"reviewer, dispatcher and the like are members of a team, not systems; a name you do not know stays as written. Keep " +
	"what the text says it is about (the project, the product) so he knows where it is.\n\n"

const plainWorkSchema = `{"type":"object","properties":{"gets":{"type":"string"},"checks":{"type":"array","items":{"type":"object",` +
	`"properties":{"ears":{"type":"string"},"how":{"type":"string"},"plain":{"type":"string"}},"required":["ears","how","plain"],` +
	`"additionalProperties":false}},"unclear":{"type":"string"}},"required":["gets","checks","unclear"],"additionalProperties":false}`

func plainWorkPrompt(lang string, w work.Work) string {
	var b strings.Builder

	b.WriteString(plainHeadFor(lang))
	b.WriteString("This is a work: an outcome the owner receives, done in steps by the team.\n\nFields:\n" +
		"- gets: what the owner has when it is done, one sentence of at most 140 characters, as a result and not as an " +
		"activity. Good: \"Old branches and working copies are removed by themselves when a work closes.\" Bad: \"Work on branch cleanup.\"\n" +
		"- checks: the done check split into 1 to 5 lines. For each line: ears, the line for the team in English in EARS " +
		"form (\"When <trigger>, <who> shall <response>.\", \"While <state>, <who> shall <response>.\", \"If <condition>, then " +
		"<who> shall <response>.\" or \"<who> shall <response>.\"), precise, it may name anything; how, how the team checks it " +
		"(a test, a command, a look), in English; plain, the same line for the owner, at most 120 characters.\n" +
		"- unclear: empty when the done check says how to tell the work is done. Otherwise one short line for the owner on what " +
		"is missing.\n" +
		"A done check such as \"the task is done and handed over\" or \"it works\" says nothing: then checks holds only " +
		"what the title and why state outright, in their scope (\"plan it, do not build it\" makes the outcome a plan, not a " +
		"working thing; an order such as \"first A, then B\" is kept), at most 2 lines, or none, and unclear says the done " +
		"check is missing. Never make up a test, a threshold, a report or a closing step.\n\nThe work:\n")
	fmt.Fprintf(&b, "Title: %s\nWhy: %s\nDone when: %s\n", w.Title, w.Why, w.DoneWhen)

	return b.String()
}

const (
	plainStepNowSchema = `{"type":"object","properties":{"now":{"type":"string"}},"required":["now"],"additionalProperties":false}`
	plainStepDidSchema = `{"type":"object","properties":{"did":{"type":"string"},"met":{"type":"array","items":{"type":"integer"}}},` +
		`"required":["did","met"],"additionalProperties":false}`
)

func plainStepPrompt(lang string, w work.Work, checks []plain.Check, t task.Task, handoff map[string]string, keys []string) string {
	var b strings.Builder

	b.WriteString(plainHeadFor(lang))
	fmt.Fprintf(&b, "This is one step of the work %q: one member of the team does it.\n\nFields:\n", w.Title)

	if t.State.Active() {
		b.WriteString("- now: what is being done in this step, one sentence of at most 110 characters, present tense, " +
			"without the doer. Good: \"Writing how the work page shows its branches.\"\n")
	} else {
		b.WriteString("- did: what this step achieved, one sentence of at most 140 characters, past tense, without the doer. " +
			"Say which project or product it is about. A review says its verdict as given (accepted, or what it sent back) and the " +
			"one finding that matters; a step that was dropped or failed says so. Keep what qualifies a result: checks that failed " +
			"before and are not from this step, tests skipped instead of fixed, what is not done yet.\n" +
			"- met: the numbers of the work's done-check lines below that what was handed over shows met, line by line: a line " +
			"the handover says is not met, or says nothing about, is left out; [] when none.\n")
	}

	fmt.Fprintf(&b, "\nThe step: %s\nState: %s\n", t.Headline(), t.State)

	switch {
	case t.Review != nil:
		fmt.Fprintf(&b, "It is a review of another step; verdict: %s\n", t.Review.Verdict)
	case t.Verify != nil:
		b.WriteString("It checks a review's findings.\n")
	}

	fmt.Fprintf(&b, "What was asked (for the team):\n%s\n", txt.ClipRunes(t.Asked, plainAskedMax))

	if !t.State.Active() {
		if len(checks) > 0 {
			b.WriteString("\nThe work's done-check lines:\n")

			for i, c := range checks {
				fmt.Fprintf(&b, "%d. %s\n", i, c.EARS)
			}
		}

		if len(handoff) > 0 {
			var h strings.Builder
			for _, k := range keys {
				if v := strings.TrimSpace(handoff[k]); v != "" {
					fmt.Fprintf(&h, "%s: %s\n", k, v)
				}
			}

			fmt.Fprintf(&b, "\nWhat it handed over when it closed:\n%s", txt.ClipRunes(h.String(), plainHandoffMax))
		} else if t.Note != "" {
			fmt.Fprintf(&b, "\nIts last note: %s\n", t.Note)
		}
	}

	return b.String()
}

const plainAskSchema = `{"type":"object","properties":{"question":{"type":"string"},"options":{"type":"array","items":{"type":"string"}},` +
	`"rec":{"type":"string"}},"required":["question","options","rec"],"additionalProperties":false}`

func plainAskPrompt(lang string, a asks.Ask) string {
	var b strings.Builder

	b.WriteString(plainHeadFor(lang))
	b.WriteString("This is something the team puts to the owner.\n\nFields:\n" +
		"- question: what he must decide or do, at most 280 characters, with only the context he needs to answer, and why " +
		"it is asked when a reason is given. When it is a report and not a question (something done, changed or found, " +
		"for him to see), say what was done and why, and end with what is wanted of him: to see it, or to say if he is " +
		"against it. Never turn a report into a question it does not ask (\"fix this bug?\" of a change made on purpose), " +
		"and never end with an empty one (\"what to do?\", \"anything to decide?\").\n" +
		"- options: the asker's options below, each said again in at most 6 words, as many and in the same order; [] when there are none.\n" +
		"- rec: the recommended answer and why, one line of at most 140 characters; empty when none is given.\n\nThe question:\n")
	text := "Text"
	if a.Kind == asks.Decided {
		text = "What the team decided and now does (a change made, not a fault found)"
	}

	fmt.Fprintf(&b, "Kind: %s\nTitle: %s\n%s: %s\n", askKindWords(a), a.Title, text, a.Text)

	if a.Project != "" {
		fmt.Fprintf(&b, "Project: %s\n", a.Project)
	}

	if a.Rec == "" && a.Reason != "" {
		fmt.Fprintf(&b, "Why: %s\n", a.Reason)
	}

	if len(a.Options) > 0 {
		fmt.Fprintf(&b, "Options: %s\n", strings.Join(a.Options, " | "))
	}

	if a.Rec != "" {
		fmt.Fprintf(&b, "Recommended: %s (%s)\n", a.Rec, a.Reason)
	}

	return b.String()
}

// plainHeadFor is the head of every prompt, in lang, naming this machine's teams.
func plainHeadFor(lang string) string {
	return fmt.Sprintf(plainHead, lang, plainTeams())
}

// plainTeams are the names of the teams the owner has here (organizations and crews), as the model is to read them.
var plainTeams = func() string {
	var n crewname.Index

	n.Read()

	seen := map[string]bool{}

	for o, crews := range n.OrgMembers() {
		seen[o] = true

		for _, c := range crews {
			seen[c] = true
		}
	}

	delete(seen, "default")

	if len(seen) == 0 {
		return "the short names of the owner's teams"
	}

	return strings.Join(slices.Sorted(maps.Keys(seen)), ", ")
}

// askKindWords says what kind of thing an ask is, for the model.
func askKindWords(a asks.Ask) string {
	switch {
	case a.Kind == asks.Check:
		return "a check: something for him to do or confirm by hand"
	case a.Kind == asks.Decided:
		return "a decision the team took itself and has carried out already, told to him to see; he answers only if he is against it"
	case len(a.Options) > 0:
		return "a decision he must take, between the options below"
	case a.Looks():
		return "a report for him to see (a look); he answers only if he is against it"
	case a.Decides():
		return "a decision he must take"
	default:
		return "a question to him"
	}
}

// plainQueue is every live record whose entry is missing or stale, in the order they are made: works, steps going, asks to
// the owner, steps closed.
func plainQueue(s *shift.Shift, lang string, now time.Time) []plainJob {
	ps := plainStore(s.Crew)

	var jobs []plainJob

	add := func(j plainJob) {
		j.lang = lang
		if _, ok := ps.ForWork(j.workID).Fresh(j.kind, j.id, j.print); !ok {
			jobs = append(jobs, j)
		}
	}

	if items, _, err := cli.AskStore(s.Crew).Scan(); err == nil {
		for _, a := range items {
			if a.Open() && a.ForOwner() && !a.CompletionNotice() {
				add(plainJob{kind: plain.Ask, id: a.ID, print: plain.Print(plainVersion+lang, a.Title, a.Text, a.Rec, a.Reason, strings.Join(a.Options, "\x1f")),
					prompt: plainAskPrompt(lang, a), schema: plainAskSchema, options: len(a.Options), order: 3, at: a.Created})
			}
		}
	}

	works, _, _ := worklist.WorkStore(s.Crew).Scan()
	y, m, d := now.Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	live := map[string]work.Work{}

	for _, w := range works {
		if !w.State.Open() && (w.Closed == nil || w.Closed.At.Before(today)) {
			continue
		}

		live[w.ID] = w
		add(plainJob{kind: plain.Work, id: w.ID, print: plainWorkPrint(lang, w), prompt: plainWorkPrompt(lang, w), schema: plainWorkSchema,
			order: 0, at: w.Created, doneWhen: w.DoneWhen})
	}

	tasks, _, _ := cli.TaskStore(s.Crew).Scan()
	for _, t := range tasks {
		parents := []work.Work{}
		seen := map[string]bool{}
		for _, ref := range t.Works {
			if w, ok := live[ref]; ok && !seen[ref] {
				parents = append(parents, w)
				seen[ref] = true
			}
		}
		if len(parents) == 0 {
			continue
		}
		j := plainJob{kind: plain.Step, id: t.ID, order: 1, at: t.Created, closed: !t.State.Active()}

		if j.closed {
			j.order = 4
			j.schema = plainStepDidSchema
		} else {
			j.schema = plainStepNowSchema
		}

		for _, w := range parents {
			step, pinned := board.DeliveredStep(w, t)
			var checks []plain.Check
			var handoff map[string]string
			var keys []string
			if j.closed {
				j.workID, j.checklist = w.ID, ""
				if e, ok := ps.Fresh(plain.Work, w.ID, plainWorkPrint(lang, w)); ok && e.OK() {
					checks, j.checklist = e.Checks, e.CheckRevision()
				}
				j.checks = len(checks)
				handoff, keys = board.StepHandoff(s.Crew.StateDir(), step)
				if pinned && step.Result != nil && handoff == nil {
					continue // A missing revision cannot be recreated from the latest note.
				}
			}
			j.print = plainStepPrint(lang, step, j.workID, j.checklist)
			j.prompt = plainStepPrompt(lang, w, checks, step, handoff, keys)
			add(j)
			if !j.closed {
				break // The activity line has no checklist and is shared by every parent.
			}
		}
	}

	sort.SliceStable(jobs, func(i, k int) bool {
		if jobs[i].order != jobs[k].order {
			return jobs[i].order < jobs[k].order
		}

		return jobs[i].at.After(jobs[k].at)
	})

	return jobs
}

func plainWorkPrint(lang string, w work.Work) string {
	return plain.Print(plainVersion+lang, w.Title, w.Why, w.DoneWhen)
}

func plainStepPrint(lang string, t task.Task, workID, checklist string) string {
	if t.State.Active() {
		return plain.Print(plainVersion+lang, "going", t.Headline(), t.Asked)
	}
	var rev string
	if t.Result != nil {
		rev = t.Result.Revision
	}
	return plain.Print(plainVersion+lang, string(t.State), t.Headline(), t.Asked, rev, t.Note, workID, checklist)
}

// plainAsk runs the model once on a job, in an empty directory of its own: it is given everything it reads.
func plainAsk(namespace string, j plainJob, prompt string) (plain.Entry, float64, error) {
	dir, err := os.MkdirTemp("", "zmina-plain-")
	if err != nil {
		return plain.Entry{}, 0, err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	raw, err := plainSeat(namespace)(context.Background(), dir, prompt, j.schema, plainBudget)
	if err != nil {
		return plain.Entry{}, 0, err
	}

	var a lesson.Answer
	if err := json.Unmarshal(raw, &a); err != nil {
		return plain.Entry{}, 0, fmt.Errorf("the model's answer does not read: %w", err)
	}

	if a.IsError || len(a.Plan) == 0 {
		return plain.Entry{}, a.Cost, errors.New("the model gave no answer: " + a.Subtype)
	}

	e := plain.Entry{Kind: j.kind, ID: j.id, Lang: j.lang, Print: j.print}
	if err := json.Unmarshal(a.Plan, &e); err != nil {
		return plain.Entry{}, a.Cost, fmt.Errorf("the model's answer does not read: %w", err)
	}

	e.Kind, e.ID, e.Lang, e.Print = j.kind, j.id, j.lang, j.print

	return e, a.Cost, nil
}

// plainProblems is what is wrong with an entry made for a job: the owner's lines, and an ask's options that do not match.
func plainProblems(j plainJob, e plain.Entry) []string {
	if j.kind == plain.Step {
		// A step says one thing: what is going on while it is open, what was done once it closed.
		if j.closed {
			e.Now = ""
		} else {
			e.Did, e.Met = "", nil
		}
	}

	out := plain.LintEntry(e)

	if j.kind == plain.Ask && len(e.Options) != j.options {
		out = append(out, fmt.Sprintf("options: %d of them, not %d", len(e.Options), j.options))
	}

	if j.kind == plain.Work && len(e.Checks) == 0 {
		out = append(out, "checks: none")
	}

	return out
}

// plainMake makes one job's entry: the model once, and once more told what was wrong; an entry that still does not pass
// is kept as failed (not tried again until the record changes), an ask's options aside, which are left out.
func plainMake(namespace string, j plainJob) (plain.Entry, float64, error) {
	e, cost, err := plainAsk(namespace, j, j.prompt)
	if err != nil {
		return plain.Entry{}, cost, err
	}

	problems := plainProblems(j, e)
	if len(problems) > 0 {
		again, more, err := plainAsk(namespace, j, j.prompt+"\nYour last answer was refused: "+strings.Join(problems, "; ")+
			". Write it again without these.\n")
		cost += more

		if err != nil {
			return plain.Entry{}, cost, err
		}

		e, problems = again, plainProblems(j, again)
	}

	// An ask whose options still do not match is shown with the asker's own.
	if j.kind == plain.Ask && len(e.Options) != j.options {
		e.Options = nil
		problems = slices.DeleteFunc(problems, func(p string) bool { return strings.HasPrefix(p, "options") })
	}

	if j.kind == plain.Step {
		if j.closed {
			e.Now = ""
			e.Met = slices.DeleteFunc(e.Met, func(i int) bool { return i < 0 || i >= j.checks })
		} else {
			e.Did, e.Met = "", nil
		}
	}

	if len(problems) > 0 {
		e = plain.Entry{Kind: j.kind, ID: j.id, Lang: j.lang, Print: j.print, Failed: strings.Join(problems, "; ")}
	}

	e.Cost = cost
	e.WorkID, e.Checklist = j.workID, j.checklist
	if j.kind == plain.Work {
		e.DoneWhen = j.doneWhen
	}

	return e, cost, nil
}

// plainIndex makes up to max entries the crew is missing, within the day's cap; it prints one line for each.
func (a *area) plainIndex(out io.Writer, max int, dry bool, only ...string) error {
	c, err := a.LoadCrew()
	if err != nil {
		return err
	}

	lang := plainLang(c)
	limit := plainCap()

	var jobs []plainJob

	if err := a.ReadState(func(s *shift.Shift) error {
		jobs = plainQueue(s, lang, time.Now())

		if len(only) > 0 {
			jobs = slices.DeleteFunc(jobs, func(j plainJob) bool { return !slices.Contains(only, j.id) })
		}

		return nil
	}); err != nil {
		return err
	}

	if len(jobs) == 0 {
		fmt.Fprintln(out, "nothing to say: every live record has its plain text")

		return nil
	}

	if dry {
		for _, j := range jobs {
			fmt.Fprintf(out, "%s %s\n", j.kind, j.id)
		}

		fmt.Fprintf(out, "%d to make in %s\n", len(jobs), lang)

		return nil
	}

	ledger, ps, ns := plainLedger(), plainStore(c), crew.ExpandHome(c.Namespace)

	for i, j := range jobs {
		if i >= max {
			fmt.Fprintf(out, "%d left for the next run\n", len(jobs)-i)

			break
		}

		day := time.Now().Format("2006-01-02")
		if spent := ledger.Spent(day); spent >= limit {
			fmt.Fprintf(out, "the day's cap is reached ($%.2f of $%.2f): %d wait until tomorrow\n", spent, limit, len(jobs)-i)

			break
		}

		e, cost, err := plainMake(ns, j)
		_ = ledger.Spend(day, cost)

		if err != nil {
			fmt.Fprintf(out, "%s %s: %v\n", j.kind, j.id, err)

			continue
		}

		e.At = time.Now().UTC()
		if err := ps.ForWork(j.workID).Put(e); err != nil {
			return err
		}

		if e.OK() {
			fmt.Fprintf(out, "%s %s: made ($%.3f)\n", j.kind, j.id, cost)
		} else {
			fmt.Fprintf(out, "%s %s: failed, %s ($%.3f)\n", j.kind, j.id, e.Failed, cost)
		}
	}

	return nil
}

// plainDir is where the ticker keeps its runs of the layer: their lock, log and last start.
func plainDir(c *crew.Crew) string { return filepath.Join(c.StateDir(), "plain") }

// plainLock takes the layer's lock: one run a crew at a time.
func plainLock(c *crew.Crew) (func(), bool) {
	if err := fsx.MkdirAll(plainDir(c), 0o700); err != nil {
		return nil, false
	}

	f, err := os.OpenFile(filepath.Join(plainDir(c), "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false
	}

	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		_ = f.Close()

		return nil, false
	}

	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, true
}

// plainBeat is the ticker's part: every plainEvery it starts `zmina plain index --scheduled` in a process of its own,
// its output in plain/run.log. None while the cap is 0 or the Claude plan is held.
func (a *area) plainBeat(now time.Time) {
	c, err := a.LoadCrew()
	if err != nil || plainCap() <= 0 {
		return
	}

	mark := filepath.Join(plainDir(c), "last-run")
	if fi, err := os.Stat(mark); err == nil && now.Sub(fi.ModTime()) < plainEvery {
		return
	}

	if budget.ClaudePlanHeld(a.App, now) {
		return
	}

	exe, err := os.Executable()
	if err != nil || fsx.MkdirAll(plainDir(c), 0o700) != nil {
		return
	}

	if err := os.WriteFile(mark, nil, 0o600); err != nil {
		return
	}

	_ = os.Chtimes(mark, now, now)

	logf, err := os.OpenFile(filepath.Join(plainDir(c), "run.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}

	defer func() { _ = logf.Close() }()

	cmd := exec.Command(exe, "--crew", c.Path, "plain", "index", "--scheduled")
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	if err := cmd.Start(); err == nil {
		_ = cmd.Process.Release()
	}
}

func init() { commands.Add(cli.GroupSetup, build((*area).plainCommand)) }

func (a *area) plainCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "plain",
		Short: "The owner's text: each live work, step and ask said plainly for him by a small model, once for each version",
		Args:  cobra.NoArgs,
	}

	c.AddCommand(a.plainIndexCommand(), a.plainShowCommand())

	return c
}

func (a *area) plainIndexCommand() *cobra.Command {
	var (
		max            int
		dry, scheduled bool
	)

	c := &cobra.Command{
		Use: "index [W-n|T-n|A-n ...]",
		Short: "Make the plain text of the live records that lack it, or of only those named (the ticker runs it every two " +
			"minutes); --dry-run lists them",
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, ids []string) error {
			out := cmd.OutOrStdout()

			if scheduled {
				c, err := a.LoadCrew()
				if err != nil {
					return err
				}

				unlock, ok := plainLock(c)
				if !ok {
					return nil
				}

				defer unlock()

				fmt.Fprintf(out, "-- %s\n", time.Now().Format(time.RFC3339))
			}

			return a.plainIndex(out, max, dry, ids...)
		},
	}

	c.Flags().IntVar(&max, "max", plainRunMax, "make at most this many")
	c.Flags().BoolVar(&dry, "dry-run", false, "list what would be made; run no model")
	c.Flags().BoolVar(&scheduled, "scheduled", false, "started by the ticker")
	_ = c.Flags().MarkHidden("scheduled")

	return c
}

// plainShowStep keeps old text inspectable but never returns indexes for a
// different checklist, even while the next index run is pending.
func plainShowStep(c *crew.Crew, id, parent string) (plain.Entry, bool) {
	ps := plainStore(c)
	t, err := cli.TaskStore(c).Get(id)
	allowLegacy := parent == ""
	if err == nil && !t.State.Active() {
		for _, ref := range t.Works {
			if parent != "" && !strings.EqualFold(parent, ref) {
				continue
			}
			w, err := worklist.WorkStore(c).Get(ref)
			step, pinned := board.DeliveredStep(w, t)
			allowLegacy = allowLegacy && !pinned
			e, ok := ps.ForWork(ref).Get(plain.Step, id)
			if !ok || e.WorkID != ref {
				continue
			}
			lang := plainLang(c)
			matches := e.Print == plainStepPrint(lang, step, ref, e.Checklist)
			if pinned && !matches {
				continue
			}
			p, fresh := ps.Fresh(plain.Work, ref, plainWorkPrint(lang, w))
			if err != nil || !fresh || e.Checklist == "" || e.Checklist != p.CheckRevision() ||
				step.State != task.Done || !matches {
				e.Met = nil
			}
			return e, true
		}
	}

	e, ok := ps.Get(plain.Step, id)
	e.Met = nil // The old task-wide file names no checklist.
	return e, allowLegacy && ok && (err != nil || t.State.Active() && e.Did == "" || !t.State.Active() && e.Now == "")
}

func (a *area) plainShowCommand() *cobra.Command {
	var parent string
	cmd := &cobra.Command{
		Use:   "show <W-n|T-n|A-n>",
		Short: "The plain text kept for a work, a step or an ask, as JSON",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.LoadCrew()
			if err != nil {
				return err
			}

			id := strings.ToUpper(strings.TrimSpace(args[0]))
			if id == "" {
				return errors.New("name a work, a step or an ask: W-<n>, T-<n> or A-<n>")
			}

			kind := map[byte]string{'W': plain.Work, 'T': plain.Step, 'A': plain.Ask}[id[0]]

			var e plain.Entry
			var ok bool
			if kind == plain.Step {
				e, ok = plainShowStep(c, id, parent)
			} else if parent != "" {
				return errors.New("--work only applies to a closed step")
			} else {
				e, ok = plainStore(c).Get(kind, id)
			}
			if !ok {
				return fmt.Errorf("%s has no plain text yet", id)
			}

			enc := json.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent("", "  ")

			return enc.Encode(e)
		},
	}
	cmd.Flags().StringVar(&parent, "work", "", "the work whose checks a closed step was held to (default first available)")
	return cmd
}
