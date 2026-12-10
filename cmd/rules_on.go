package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/todoflow"
)

// Decisions by rules, on (see Rules in the skill reference). A kind the crew file sets on acts only when the owner's hand set it so: the newest
// version of the crew file that changed the kind's mode was made by a zmina command from his own shell (crew history, by hand). Any
// other change, an edit zmina only noticed, or one older than the history reads as shadow, and doctor says so. On, a yes of the rule
// closes the ask by the rule, zmina takes what was asked (accept: the merge loop's merge into local main, nothing pushed or
// installed; crew-sync: the asked push, signed with owner.key; seat: one more instance, taken back when nothing queued for
// seatBackAfter) and a decided item lands for the owner's digest. His redo of that item demotes the kind to shadow (rules.json) until
// zmina rules resume <kind>, by his hand.

// ruleKindsActing are the kinds whose action this build takes on a yes, with every kind read by meaning (criteria:<kind>: the
// draft accepted, ruleActs): every other kind set on reads as shadow.
var ruleKindsActing = []string{rule.KindAccept, rule.KindCrewSync, rule.KindSeat}

// ruleActs reports whether this build takes kind's action on a yes.
func ruleActs(kind string) bool { return meaningKind(kind) || slices.Contains(ruleKindsActing, kind) }

// ruleRead is how a kind is run now: the mode the crew file writes, the mode it acts in, and, when that is shadow for a kind the
// file sets on, why.
type ruleRead struct {
	File crew.RuleMode
	Mode crew.RuleMode
	Why  string
	// Max is rules.seat.max as the same bytes say it: a bound acts only as read with the mode beside it.
	Max int
}

// readRule is the mode kind acts in now, in crew c: on only when the crew file as it is now says on, this build acts on the kind,
// the owner's hand last wrote its value (crew history) and no redo of his demoted it (rules.json). The mode is read from the same
// bytes the history is asked about, never from c alone: c may have been loaded before the state lock was got, and an off the
// owner wrote meanwhile must not pass for his on.
func readRule(c *crew.Crew, kind string) ruleRead {
	raw, fresh, rerr := freshRules(c)

	r := ruleRead{File: c.Rules.Mode(kind), Max: c.Rules.SeatMax()}
	if rerr == nil {
		r.File, r.Max = fresh.Mode(kind), fresh.SeatMax()
	}

	r.Mode = r.File

	if r.File != crew.RuleOn {
		return r
	}

	r.Mode = crew.RuleShadow

	if !ruleActs(kind) {
		r.Why = "this build acts on " + strings.Join(ruleKindsActing, ", ") + " and criteria:<kind> only"

		return r
	}

	if rerr != nil {
		r.Why = "the crew file does not read: " + rerr.Error()

		return r
	}

	w, err := c.History().RuleWriter(raw, kind)

	switch {
	case err != nil:
		r.Why = "the crew history does not read: " + err.Error()

		return r
	case !w.ByOwner():
		r.Why = "last changed " + w.Says() + ", not by the owner's hand (zmina rules set " + kind + " on, from his shell)"

		return r
	}

	if d, ok := ruleDemotion(c, kind); ok {
		if d.mend != "" {
			r.Why = fmt.Sprintf("demoted: %s: mend or move %s; the demotion ends once it reads", d.Item, d.mend)

			return r
		}

		r.Why = fmt.Sprintf("demoted %s by the owner's redo of %s: zmina rules resume %s", d.At.Local().Format("2006-01-02 15:04"),
			d.Item, kind)
		if d.At.IsZero() {
			r.Why = fmt.Sprintf("demoted: %s: zmina rules resume %s", d.Item, kind)
		}

		return r
	}

	r.Mode = crew.RuleOn

	return r
}

// freshRules is the crew file's bytes as they are now and the rules: they say.
func freshRules(c *crew.Crew) ([]byte, crew.Rules, error) {
	raw, err := os.ReadFile(c.Path)
	if err != nil {
		return nil, crew.Rules{}, err
	}

	r, err := crew.RulesIn(raw)

	return raw, r, err
}

// ruleSeatMax is rules.seat.max as the crew file says it now (c's when the file does not read): a bound is read fresh, as the mode
// beside it is.
func ruleSeatMax(c *crew.Crew) int {
	if _, r, err := freshRules(c); err == nil {
		return r.SeatMax()
	}

	return c.Rules.SeatMax()
}

// rulePings is rules.pings as it acts: the file's value now when the owner's hand last wrote it, else 0 (every sample a look for
// his digest), with why when the file's value is not taken.
func rulePings(c *crew.Crew) (int, string) {
	raw, r, err := freshRules(c)
	if err != nil {
		return 0, "the crew file does not read: " + err.Error()
	}

	if r.Pings() == 0 {
		return 0, ""
	}

	w, err := c.History().RuleWriter(raw, crew.RulePings)

	switch {
	case err != nil:
		return 0, "the crew history does not read: " + err.Error()
	case !w.ByOwner():
		return 0, "last changed " + w.Says() + ", not by the owner's hand (zmina rules set pings " + fmt.Sprint(r.Pings()) +
			", from his shell)"
	}

	return r.Pings(), ""
}

// ruleOwnerWrote reports whether the newest change of kind's value in the crew file was the owner's hand's.
func ruleOwnerWrote(c *crew.Crew, kind string) bool {
	raw, err := os.ReadFile(c.Path)
	if err != nil {
		return false
	}

	w, err := c.History().RuleWriter(raw, kind)

	return err == nil && w.ByOwner()
}

// rulesJournal is rules.json: each demotion of a kind by the owner's redo of an item a rule took, and each resume, oldest first; and
// each instance the seat rule added, until it is taken back or left. A kind is demoted while its last demotion or resume is a
// demotion.
type rulesJournal struct {
	Entries []rulesEntry `json:"entries"`

	// unread: the file is there and does not read; the journal holds a demotion of every kind that can act, and nothing of seats.
	unread bool
}

// rulesEntry is one line of the journal: a kind demoted (the item the owner redid, his words) or resumed (by whom); an instance the
// seat rule added (the decided item that records it, the role, its instances: before and after, and since when nothing waits at it)
// and how that ended (back: taken back by the rule; left: left as it is, why); a rule's take of an ask: its intent before the
// effect and its end (rules_recover.go).
type rulesEntry struct {
	Kind  string    `json:"kind"`
	What  string    `json:"what"`
	At    time.Time `json:"at"`
	Item  string    `json:"item,omitempty"`
	By    string    `json:"by,omitempty"`
	Why   string    `json:"why,omitempty"`
	Role  string    `json:"role,omitempty"`
	From  int       `json:"from,omitempty"`
	To    int       `json:"to,omitempty"`
	Empty time.Time `json:"empty,omitzero"`

	// A take's intent (taking): the accept rule's repository, main before, the merge it moves main to and the head merged; the
	// number of a draft a meaning rule accepts.
	Repo  string `json:"repo,omitempty"`
	Base  string `json:"base,omitempty"`
	Merge string `json:"merge,omitempty"`
	Head  string `json:"head,omitempty"`
	N     int    `json:"n,omitempty"`

	// mend is what a demotion that a file which does not read holds the kind under waits for: that file read again. No resume
	// ends it; it is never written.
	mend string
}

const (
	ruleDemoted = "demoted"
	ruleResumed = "resumed"
	seatAdded   = "seat-added"
	seatBack    = "seat-back"
	seatLeft    = "seat-left"
)

// readRulesJournal reads rules.json; empty when it is missing. A journal that does not read demotes every kind that can act, the
// kinds read by meaning the crew file names too: a lost demotion must not let a rule act again.
func readRulesJournal(c *crew.Crew) rulesJournal {
	var j rulesJournal

	raw, err := os.ReadFile(c.Layout().RulesJournal())
	if errors.Is(err, os.ErrNotExist) {
		return j
	}

	if err == nil && json.Unmarshal(raw, &j) == nil {
		return j
	}

	j.unread = true

	for _, k := range c.Rules.Kinds() {
		if ruleActs(k) {
			j.Entries = append(j.Entries, rulesEntry{Kind: k, What: ruleDemoted, Item: "rules.json (it does not read)",
				mend: c.Layout().RulesJournal()})
		}
	}

	return j
}

// demoted is the demotion kind is under, when it is.
func (j rulesJournal) demoted(kind string) (rulesEntry, bool) {
	for _, e := range slices.Backward(j.Entries) {
		if e.Kind == kind && (e.What == ruleDemoted || e.What == ruleResumed) {
			return e, e.What == ruleDemoted
		}
	}

	return rulesEntry{}, false
}

// lastDemoted is when the journal's latest demotion of kind was written, whether resumed since or not; zero when it keeps none.
func (j rulesJournal) lastDemoted(kind string) time.Time {
	var at time.Time

	for _, e := range j.Entries {
		if e.Kind == kind && e.What == ruleDemoted && e.At.After(at) {
			at = e.At
		}
	}

	return at
}

// ruleDemotion is the demotion kind is under now, when it is: the journal's, or the owner's redo an item keeps. His answer in words
// to an item a rule took demotes its kind whatever rules.json says: such an item closed after the kind's last resume demotes it as
// well, so a journal that did not read when he answered, or one lost since, never lets the rule act again on its own. Asks that do
// not read may hold such a redo: they demote it too.
func ruleDemotion(c *crew.Crew, kind string) (rulesEntry, bool) {
	j := readRulesJournal(c)
	if d, ok := j.demoted(kind); ok {
		return d, true
	}

	items, problems, err := askStore(c).Scan()
	if err != nil || len(problems) > 0 {
		return unreadAsks(c, kind, err), true
	}

	since := resumedAt(j, kind)

	for _, it := range slices.Backward(items) {
		if ruleRedoable(it) && it.State == asks.Answered && it.Rule.Kind == kind && it.Updated.After(since) {
			return rulesEntry{Kind: kind, What: ruleDemoted, At: it.Updated, Item: it.ID, By: it.ClosedBy}, true
		}
	}

	return rulesEntry{}, false
}

// unreadAsks is the demotion asks that do not read hold kind under: they may hold the owner's redo, so it lasts until they read
// again. It names the files to mend, or the asks' directory when that does not read.
func unreadAsks(c *crew.Crew, kind string, err error) rulesEntry {
	st := askStore(c)
	e := rulesEntry{Kind: kind, What: ruleDemoted, Item: "the asks (not all of them read)", mend: st.Dir}

	if bad, uerr := st.Unreadable(); err == nil && uerr == nil && len(bad) > 0 {
		paths := make([]string, 0, len(bad))
		for _, name := range slices.Sorted(maps.Keys(bad)) {
			paths = append(paths, filepath.Join(st.Dir, name))
		}

		e.mend = strings.Join(paths, ", ")
	}

	return e
}

// add appends e to the crew's journal. The caller holds the state lock.
func (j rulesJournal) add(c *crew.Crew, e rulesEntry) error {
	j.Entries = append(j.Entries, e)

	return j.write(c)
}

// write writes the journal as it is. The caller holds the state lock.
func (j rulesJournal) write(c *crew.Crew) error {
	raw, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return err
	}

	return fsx.WriteFile(c.Layout().RulesJournal(), append(raw, '\n'), 0o600)
}

// ruleRedoable is an item a rule took (a decided item zmina added when a rule in on closed an ask, or a sample of a draft a rule
// accepted): the owner's answer in words to it says the rule's yes was wrong.
func ruleRedoable(item asks.Ask) bool {
	r := item.Rule

	return r != nil && (item.Kind == asks.Decided || r.Sampled()) && r.Mode == asks.RuleOn && r.Of != ""
}

// ruleDemote writes the demotion the owner's answer in words to an item a rule took makes, by is who answers: before the item closes,
// so a close that fails or stops halfway leaves the kind demoted, never the answer kept without its demotion. Nothing when the kind
// is demoted already. The caller holds the state lock.
func ruleDemote(s *shift.Shift, item asks.Ask, by, words string) error {
	if !ruleRedoable(item) {
		return nil
	}

	// A journal that does not read demotes every kind already, and is not written over.
	j := readRulesJournal(s.Crew)
	if _, ok := j.demoted(item.Rule.Kind); ok {
		return nil
	}

	return j.add(s.Crew, rulesEntry{Kind: item.Rule.Kind, What: ruleDemoted, At: s.Now(), Item: item.ID, By: by,
		Why: clip(oneLine(words), 200)})
}

// ruleRedone is the owner's redo of an item a rule took, or his answer in words to a sample of a draft a rule accepted (a look,
// criteria:<kind>), once the item is closed: the kind is demoted to shadow (ruleDemote wrote it before the close; written here
// too when it is not there), and the item keeps that its rule's yes was wrong. It says what to add to the dispatcher's note, ""
// when the item is no such one. The caller holds the state lock.
func ruleRedone(s *shift.Shift, item asks.Ask, words string) (string, error) {
	if !ruleRedoable(item) || item.State != asks.Answered {
		return "", nil
	}

	r := item.Rule

	if err := ruleDemote(s, item, item.ClosedBy, words); err != nil {
		return "", err
	}

	r.Agreed = asks.RuleFalseYes
	if err := askStore(s.Crew).Put(item); err != nil {
		return "", err
	}

	s.Log("zmina", "rule-demoted", item.Task, fmt.Sprintf("%s · %s redone: %s is shadow until zmina rules resume %s", item.ID,
		ruleVersion(r), r.Kind, r.Kind))

	return "; rules: " + r.Kind + " is shadow again until the owner runs zmina rules resume " + r.Kind, nil
}

func ruleVersion(r *asks.Rule) string { return fmt.Sprintf("rule %s v%d", r.Kind, r.Version) }

// acceptGate is what the accept rule's gather built and the take moves main to: the repository, main when the gate ran, the merge
// commit it built and the head it merged; Check is the done_check the gate ran, in crew.DoneCheckWords ("" none).
type acceptGate struct {
	Repo, Base, Merge, Head, Check string
}

// takeAccept is the accept rule's yes, on: with the ledger held, the facts zmina keeps are read again and the rule run again on them
// with the git facts the gather found and the head the worktree is at now; only a yes still moves local main to the gate's merge, as
// the merge loop does (the checkout on main and clean, main where the gate found it, a fast-forward). Then the ask is closed by the
// rule, the task records the merge, a decided item lands for the owner's digest, and the role that asked is told. It says why it
// took nothing, "" when it took it. The caller holds the state lock.
func (a *app) takeAccept(ctx context.Context, s *shift.Shift, env loop.Env, ask asks.Ask, f rule.AcceptFacts, g acceptGate) (string,
	error) {
	tasks, badTasks, err := taskStore(s.Crew).ScanFiles()
	if err != nil {
		return "", err
	}

	items, badAsks, err := s.Asks.Scan()
	if err != nil {
		return "", err
	}

	if len(badTasks) > 0 || len(badAsks) > 0 {
		return "the ledger does not all read", nil
	}

	i := slices.IndexFunc(tasks, func(x task.Task) bool { return x.ID == ask.Task })
	if i < 0 {
		return "the task is gone", nil
	}

	t := tasks[i]
	if t.Worktree == "" {
		return "the task has no worktree now", nil
	}

	head, err := env.Git(ctx, t.Worktree, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return "the task's worktree does not read", nil
	}

	// The ledger's facts again, fresh; git's as the gather found them, on the head the worktree is at now.
	now := rule.AcceptFacts{Decide: f.Decide, Security: f.Security, Head: strings.TrimSpace(head), MergeClean: f.MergeClean,
		MergeEmpty: f.MergeEmpty, Verify: f.Verify, VerifyBy: f.VerifyBy, Diff: f.Diff}
	acceptLedgerFacts(&now, s.Crew, t, tasks, items)

	if v := rule.Accept(now); v.Answer != rule.Yes || now.Head != g.Head {
		return "the task changed since the facts were gathered", nil
	}

	owners, why := doneCheckWhy(s.Crew)
	if why == "" && g.Check != owners {
		why = "the gate ran a done_check other than the one the owner's hand set accept on with"
	}

	if why != "" {
		return why, nil
	}

	if err := ruleIntent(s, ask, rulesEntry{Repo: g.Repo, Base: g.Base, Merge: g.Merge, Head: g.Head}); err != nil {
		return "", err
	}

	if err := a.ruleStop("before"); err != nil {
		return "", err
	}

	if why := loop.Advance(ctx, env, g.Repo, g.Base, g.Merge); why != "" {
		return why, ruleEnd(s, ask.Rule.Kind, ask.ID, ruleNotTaken, why)
	}

	if err := a.ruleStop("effect"); err != nil {
		return "", err
	}

	if err := acceptRecorded(s, ask, g); err != nil {
		return "", err
	}

	return "", ruleEnd(s, ask.Rule.Kind, ask.ID, ruleTaken, "")
}

// doneCheckWhy says why the crew's done_check is not one the accept rule may take a yes on, "" when it is: the gate's check must be
// the one the crew file said when the owner's hand last wrote accept's mode. A done_check put in or changed since (by a role's
// command, or an edit of the file zmina only noticed) is his to take: zmina rules set accept on, again. owners is that check, in
// crew.DoneCheckWords, when why is "".
func doneCheckWhy(c *crew.Crew) (owners, why string) {
	raw, err := os.ReadFile(c.Path)
	if err != nil {
		return "", "the crew file does not read: " + err.Error()
	}

	h := c.History()

	w, err := h.RuleWriter(raw, rule.KindAccept)

	switch {
	case err != nil:
		return "", "the crew history does not read: " + err.Error()
	case !w.ByOwner():
		return "", "accept was last changed " + w.Says() + ", not by the owner's hand"
	}

	then, err := h.Bytes(w.Version)
	if err != nil {
		return "", "the crew history does not read: " + err.Error()
	}

	was, errWas := crew.DoneCheckIn(then)
	now, errNow := crew.DoneCheckIn(raw)

	switch {
	case errWas != nil || errNow != nil:
		return "", "done_check does not read"
	case was != now:
		return "", fmt.Sprintf("done_check changed since the owner's hand set accept on (%s): zmina rules set accept on takes it",
			w.At.Local().Format("2006-01-02 15:04"))
	}

	return was, ""
}

// doneCheckOwners reports whether the crew's done_check is the one the owner's hand set accept on with (doneCheckWhy says none).
func doneCheckOwners(c *crew.Crew) bool {
	_, why := doneCheckWhy(c)

	return why == ""
}

// ruleTake is what a rule in on took, in words: the decided item's title, what was done, what was not (or how to undo it), the gist
// for the log and the dispatcher, and what the role that asked is told. Sample: a draft a rule accepted goes to the owner as a look
// of class Class, its text Full, instead of the decided item.
type ruleTake struct {
	Title, Did, Why, Short, Told string

	Sample bool
	Class  asks.Class
	Full   string
}

// ruleRecorded is the trail of an ask its rule closed with a yes and took: a decided item for the owner's digest (his redo of it
// demotes the kind), the event, the dispatcher's note and a line to the role that asked. The caller holds the state lock.
func ruleRecorded(s *shift.Shift, closed asks.Ask, tk ruleTake) error {
	by := ruleVersion(closed.Rule)

	rr := *closed.Rule
	rr.Of, rr.Look, rr.Agreed, rr.Facts = closed.ID, "", "", slices.Clone(closed.Rule.Facts)

	add := asks.Ask{Kind: asks.Decided, Role: "zmina", By: by, Task: closed.Task, Project: closed.Project,
		Title:  tk.Title,
		Text:   fmt.Sprintf("%s, %s answering %s", tk.Did, by, closed.ID),
		Reason: fmt.Sprintf("every fact of %s held (%d facts); %s. Redo it to say it was wrong: the kind goes back to shadow", by, len(rr.Facts), tk.Why),
		Rule:   &rr}

	where := "for the owner's digest"

	if tk.Sample {
		rr.Sample = true
		add.Kind, add.Class, add.Text, add.Rec = asks.Decision, tk.Class, tk.Full, "fine"
		add.Reason = fmt.Sprintf("every fact of %s held (%d facts); %s. Answer in words to say it was wrong: the kind goes back to "+
			"shadow", by, len(rr.Facts), tk.Why)

		where = "a sample for the owner"
		if tk.Class == asks.Decide {
			where += ", at once"
		}
	}

	item, err := s.Asks.Add(add, s.Now())
	if err != nil {
		return err
	}

	s.Log("zmina", "rule-taken", closed.Task, fmt.Sprintf("%s · closed by %s: %s; %s %s", closed.ID, by, tk.Short, item.ID, where))

	if asker := todoflow.AskerOf(s, closed, "zmina"); asker != "" && todoflow.AskerUp(s, asker) {
		todoflow.QueueAsker(s, asker, closed, fmt.Sprintf("[zmina] Your %s («%s») was taken by %s: %s It is recorded in the ledger (zmina log).",
			closed.ID, quoted(closed.Text, turnHeadMax), by, tk.Told))
	}

	_, err = s.Note("zmina", fmt.Sprintf("%s · taken by %s: %s; %s records it for the owner", closed.ID, by, tk.Short, item.ID), false)

	return err
}

// rulesSetCommand writes a kind's mode in the crew file, by the owner's hand only: the one way a kind counts as on.
func (a *app) rulesSetCommand() *cobra.Command {
	return &cobra.Command{
		Use: "set <kind> <off|shadow|on> | set pings <n>",
		Short: "Set how a kind of typed question is decided, in the crew file (the owner's hand only; on acts only when he set it); " +
			"pings: how many samples of accepted drafts a day reach him at once",
		Args: cobra.ExactArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			kind, mode := args[0], crew.RuleMode(args[1])

			if err := a.ownerHand("zmina rules set"); err != nil {
				return err
			}

			if kind == "pings" {
				return a.rulesSetPings(args[1])
			}

			return a.withState(func(s *shift.Shift) error {
				e, err := crew.Open(s.Crew.Path)
				if err != nil {
					return err
				}

				how := "zmina rules set " + kind + " " + string(mode)

				// The file says on already, but not by his hand: the same bytes would keep no version, so his command passes through
				// shadow first and the history has him write on.
				// So does his on over a done_check changed since he wrote accept's: his command is what takes it.
				if mode == crew.RuleOn && readRule(s.Crew, kind).File == crew.RuleOn && (!ruleOwnerWrote(s.Crew, kind) ||
					kind == rule.KindAccept && !doneCheckOwners(s.Crew)) {
					if err := e.SetRule(kind, crew.RuleShadow); err != nil {
						return err
					}

					e.Note(s.By, how+" (from on not set by the owner's hand, or over a done_check he did not)")

					if err := e.SaveCrewKeys(); err != nil {
						return err
					}

					logCrewVersions(eventLog(s.Crew), e.Saved.Versions)
				}

				if err := e.SetRule(kind, mode); err != nil {
					return err
				}

				e.Note(s.By, how)

				if err := e.SaveCrewKeys(); err != nil {
					return err
				}

				logCrewVersions(eventLog(s.Crew), e.Saved.Versions)
				a.warnCrewHistory(e.Saved)

				if len(e.Saved.Versions) == 0 {
					fmt.Fprintf(a.out, "rules: %s is %s already\n", kind, mode)

					return nil
				}

				c, err := crew.Load(s.Crew.Path)
				if err != nil {
					return err
				}

				r := readRule(c, kind)
				line := fmt.Sprintf("rules: %s %s in %s (the version it replaced is kept: zmina crew history)", kind, mode, s.Crew.Path)

				// The max beside the mode is his now too: say it, so a bound he did not write is not taken unseen.
				if n := c.Rules.SeatMax(); kind == rule.KindSeat && n > 0 {
					line += fmt.Sprintf("; seat max %d", n)
				}

				if r.Mode != r.File {
					line += "; it reads as " + string(r.Mode) + ": " + r.Why
				}

				fmt.Fprintln(a.out, line)

				return nil
			})
		},
	}
}

// rulesResumeCommand ends a kind's demotion, by the owner's hand only.
func (a *app) rulesResumeCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "resume <kind>",
		Short: "Put a kind the owner's redo demoted to shadow back to what the crew file says (the owner's hand only)",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			kind := args[0]
			if !crew.ValidKind(kind) {
				return fmt.Errorf("%s: no such kind (%s)", kind, crew.KindsWord())
			}

			if err := a.ownerHand("zmina rules resume"); err != nil {
				return err
			}

			return a.withState(func(s *shift.Shift) error {
				j := readRulesJournal(s.Crew)

				// A journal that does not read is not written over: it may hold other kinds' demotions, seats the rule added and
				// takes under way, all of which a resume would lose.
				if j.unread {
					return fmt.Errorf("rules resume %s: %s does not read; mend or move it first, nothing written over it", kind,
						s.Crew.Layout().RulesJournal())
				}

				d, ok := ruleDemotion(s.Crew, kind)
				if !ok {
					fmt.Fprintf(a.out, "rules: %s is not demoted; it is %s\n", kind, readRule(s.Crew, kind).Mode)

					return nil
				}

				if d.mend != "" {
					return fmt.Errorf("rules resume %s: %s: mend or move %s first; nothing written, the demotion ends once it reads",
						kind, d.Item, d.mend)
				}

				if err := j.add(s.Crew, rulesEntry{Kind: kind, What: ruleResumed, At: s.Now(), By: s.By}); err != nil {
					return err
				}

				s.Log(s.By, "rule-resumed", "", fmt.Sprintf("%s: demoted since %s (%s) no more", kind, d.At.Local().Format("2006-01-02 15:04"),
					d.Item))

				r := readRule(s.Crew, kind)
				line := fmt.Sprintf("rules: %s resumed: %s", kind, r.Mode)

				if r.Why != "" {
					line += " (" + r.Why + ")"
				}

				fmt.Fprintln(a.out, line)

				return nil
			})
		},
	}
}

// rulesSetPings writes rules.pings, by the owner's hand (the caller checked it): how many samples of drafts a rule accepted reach
// him at once a day, as decides; the rest are looks for his digest.
func (a *app) rulesSetPings(word string) error {
	n, err := strconv.Atoi(word)
	if err != nil {
		return fmt.Errorf("rules pings: %q: a whole number of pings a day, 0 to %d", word, crew.MaxPings)
	}

	return a.withState(func(s *shift.Shift) error {
		e, err := crew.Open(s.Crew.Path)
		if err != nil {
			return err
		}

		how := "zmina rules set pings " + strconv.Itoa(n)

		// The file says n already, but not by his hand: the same bytes would keep no version, so his command passes through none
		// first and the history has him write n.
		if _, r, err := freshRules(s.Crew); err == nil && n > 0 && r.Pings() == n && !ruleOwnerWrote(s.Crew, crew.RulePings) {
			if err := e.SetPings(0); err != nil {
				return err
			}

			e.Note(s.By, how+" (from pings not set by the owner's hand)")

			if err := e.SaveCrewKeys(); err != nil {
				return err
			}

			logCrewVersions(eventLog(s.Crew), e.Saved.Versions)
		}

		if err := e.SetPings(n); err != nil {
			return err
		}

		e.Note(s.By, how)

		if err := e.SaveCrewKeys(); err != nil {
			return err
		}

		logCrewVersions(eventLog(s.Crew), e.Saved.Versions)
		a.warnCrewHistory(e.Saved)

		if len(e.Saved.Versions) == 0 {
			fmt.Fprintf(a.out, "rules: pings is %d already\n", n)

			return nil
		}

		fmt.Fprintf(a.out, "rules: pings %d in %s: up to %d samples a day reach the owner at once, the rest wait for his digest "+
			"(the version it replaced is kept: zmina crew history)\n", n, s.Crew.Path, n)

		return nil
	})
}
