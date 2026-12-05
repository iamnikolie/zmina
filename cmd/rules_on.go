package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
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
)

// Decisions by rules, on (see Rules in skill.md). A kind the crew file sets on acts only when the owner's hand set it so: the newest
// version of the crew file that changed the kind's mode was made by a zmina command from his own shell (crew history, by hand). Any
// other change, an edit zmina only noticed, or one older than the history reads as shadow, and doctor says so. On, a yes of the rule
// closes the ask by the rule, zmina takes what was asked (accept: the merge loop's merge into local main, nothing pushed or
// installed) and a decided item lands for the owner's digest. His redo of that item demotes the kind to shadow (rules.json) until
// zmina rules resume <kind>, by his hand.

// ruleKindsActing are the kinds whose action this build takes on a yes: every other kind set on reads as shadow.
var ruleKindsActing = []string{rule.KindAccept}

// ruleRead is how a kind is run now: the mode the crew file writes, the mode it acts in, and, when that is shadow for a kind the
// file sets on, why.
type ruleRead struct {
	File crew.RuleMode
	Mode crew.RuleMode
	Why  string
}

// readRule is the mode kind acts in now, in crew c: on only when the file says on, this build acts on the kind, the owner's hand
// last wrote it (crew history) and no redo of his demoted it (rules.json).
func readRule(c *crew.Crew, kind string) ruleRead {
	r := ruleRead{File: c.Rules.Mode(kind)}
	r.Mode = r.File

	if r.File != crew.RuleOn {
		return r
	}

	r.Mode = crew.RuleShadow

	if !slices.Contains(ruleKindsActing, kind) {
		r.Why = "this build acts on " + strings.Join(ruleKindsActing, ", ") + " only"

		return r
	}

	raw, err := os.ReadFile(c.Path)
	if err != nil {
		r.Why = "the crew file does not read: " + err.Error()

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

	if d, ok := readRulesJournal(c).demoted(kind); ok {
		r.Why = fmt.Sprintf("demoted %s by the owner's redo of %s: zmina rules resume %s", d.At.Local().Format("2006-01-02 15:04"),
			d.Item, kind)

		return r
	}

	r.Mode = crew.RuleOn

	return r
}

// ruleOwnerWrote reports whether the newest change of kind's mode in the crew file was the owner's hand's.
func ruleOwnerWrote(c *crew.Crew, kind string) bool {
	raw, err := os.ReadFile(c.Path)
	if err != nil {
		return false
	}

	w, err := c.History().RuleWriter(raw, kind)

	return err == nil && w.ByOwner()
}

// rulesJournal is rules.json: each demotion of a kind by the owner's redo of an item a rule took, and each resume, oldest first. A
// kind is demoted while its last entry is a demotion.
type rulesJournal struct {
	Entries []rulesEntry `json:"entries"`
}

// rulesEntry is one line of the journal: a kind demoted (the item the owner redid, his words) or resumed (by whom).
type rulesEntry struct {
	Kind string    `json:"kind"`
	What string    `json:"what"`
	At   time.Time `json:"at"`
	Item string    `json:"item,omitempty"`
	By   string    `json:"by,omitempty"`
	Why  string    `json:"why,omitempty"`
}

const (
	ruleDemoted = "demoted"
	ruleResumed = "resumed"
)

// readRulesJournal reads rules.json; empty when it is missing. A journal that does not read demotes every kind that can act: a lost
// demotion must not let a rule act again.
func readRulesJournal(c *crew.Crew) rulesJournal {
	var j rulesJournal

	raw, err := os.ReadFile(c.Layout().RulesJournal())
	if errors.Is(err, os.ErrNotExist) {
		return j
	}

	if err == nil && json.Unmarshal(raw, &j) == nil {
		return j
	}

	for _, k := range ruleKindsActing {
		j.Entries = append(j.Entries, rulesEntry{Kind: k, What: ruleDemoted, Item: "rules.json (it does not read)"})
	}

	return j
}

// demoted is the demotion kind is under, when it is.
func (j rulesJournal) demoted(kind string) (rulesEntry, bool) {
	for _, e := range slices.Backward(j.Entries) {
		if e.Kind == kind {
			return e, e.What == ruleDemoted
		}
	}

	return rulesEntry{}, false
}

// add appends e to the crew's journal. The caller holds the state lock.
func (j rulesJournal) add(c *crew.Crew, e rulesEntry) error {
	j.Entries = append(j.Entries, e)

	raw, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return err
	}

	return fsx.WriteFile(c.Layout().RulesJournal(), append(raw, '\n'), 0o600)
}

// ruleRedone is the owner's redo of an item a rule took (a decided item zmina added when a rule in on closed an ask): the kind is
// demoted to shadow at once, in rules.json, and the item keeps that its rule's yes was wrong. It says what to add to the dispatcher's
// note, "" when the item is no such one. The caller holds the state lock.
func ruleRedone(s *shift.Shift, item asks.Ask, words string) (string, error) {
	r := item.Rule
	if item.Kind != asks.Decided || item.State != asks.Answered || r == nil || r.Mode != asks.RuleOn || r.Of == "" {
		return "", nil
	}

	r.Agreed = asks.RuleFalseYes
	if err := askStore(s.Crew).Put(item); err != nil {
		return "", err
	}

	j := readRulesJournal(s.Crew)
	if _, ok := j.demoted(r.Kind); !ok {
		if err := j.add(s.Crew, rulesEntry{Kind: r.Kind, What: ruleDemoted, At: s.Now(), Item: item.ID, By: item.ClosedBy,
			Why: clip(oneLine(words), 200)}); err != nil {
			return "", err
		}
	}

	s.Log("zmina", "rule-demoted", item.Task, fmt.Sprintf("%s · %s redone: %s is shadow until zmina rules resume %s", item.ID,
		ruleVersion(r), r.Kind, r.Kind))

	return "; rules: " + r.Kind + " is shadow again until the owner runs zmina rules resume " + r.Kind, nil
}

func ruleVersion(r *asks.Rule) string { return fmt.Sprintf("rule %s v%d", r.Kind, r.Version) }

// acceptGate is what the accept rule's gather built and the take moves main to: the repository, main when the gate ran, the merge
// commit it built and the head it merged.
type acceptGate struct {
	Repo, Base, Merge, Head string
}

// takeAccept is the accept rule's yes, on: with the ledger held, the facts zmina keeps are read again and the rule run again on them
// with the git facts the gather found and the head the worktree is at now; only a yes still moves local main to the gate's merge, as
// the merge loop does (the checkout on main and clean, main where the gate found it, a fast-forward). Then the ask is closed by the
// rule, the task records the merge, a decided item lands for the owner's digest, and the role that asked is told. It says why it
// took nothing, "" when it took it. The caller holds the state lock.
func (a *app) takeAccept(ctx context.Context, s *shift.Shift, env loop.Env, ask asks.Ask, f rule.AcceptFacts, g acceptGate) (string,
	error) {
	tasks, _, err := taskStore(s.Crew).ScanFiles()
	if err != nil {
		return "", err
	}

	items, _, err := s.Asks.Scan()
	if err != nil {
		return "", err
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
		Verify: f.Verify, Diff: f.Diff}
	acceptLedgerFacts(&now, s.Crew, t, tasks, items)

	if v := rule.Accept(now); v.Answer != rule.Yes || now.Head != g.Head {
		return "the task changed since the facts were gathered", nil
	}

	if why := loop.Advance(ctx, env, g.Repo, g.Base, g.Merge); why != "" {
		return why, nil
	}

	at := s.Now()
	t.Loop = &task.Loop{Head: g.Head, Gate: task.GateGreen, GateAt: at, Merge: g.Merge, Merged: at}

	if err := s.Tasks.Put(t); err != nil {
		return "", err
	}

	by := ruleVersion(ask.Rule)
	merged := fmt.Sprintf("main %s -> %s", shortSHA(g.Base), shortSHA(g.Merge))

	s.Log(t.Role, "loop-merged", t.ID, merged+" (make verify green, "+by+")")

	closed, err := askStore(s.Crew).CloseBy(ask.ID, asks.Yes, "", by, at)
	if err != nil {
		return "", err
	}

	rr := *closed.Rule
	rr.Of, rr.Look, rr.Agreed, rr.Facts = closed.ID, "", "", slices.Clone(closed.Rule.Facts)

	item, err := s.Asks.Add(asks.Ask{Kind: asks.Decided, Role: "zmina", By: by, Task: t.ID, Project: closed.Project,
		Title: "Took " + t.ID + " into local main by rule",
		Text:  fmt.Sprintf("Took %s's reviewed work into local main (%s), %s answering %s", t.ID, merged, by, closed.ID),
		Reason: fmt.Sprintf("every fact of %s held (%d facts); nothing pushed or installed. Redo it to say it was wrong: the kind "+
			"goes back to shadow", by, len(rr.Facts)),
		Rule: &rr}, at)
	if err != nil {
		return "", err
	}

	s.Log("zmina", "rule-taken", t.ID, fmt.Sprintf("%s · closed by %s: %s; %s for the owner's digest", closed.ID, by, merged, item.ID))

	if asker := askerOf(s, closed, "zmina"); asker != "" && askerUp(s, asker) {
		queueAsker(s, asker, closed, fmt.Sprintf("[zmina] Your %s («%s») was taken by %s: %s's reviewed work is in local main (%s). "+
			"Nothing was pushed or installed. It is recorded in the ledger (zmina log).", closed.ID, quoted(closed.Text, turnHeadMax),
			by, t.ID, merged))
	}

	if _, err := s.Note("zmina", fmt.Sprintf("%s · taken by %s: %s merged into local main (%s); %s records it for the owner", closed.ID,
		by, t.ID, merged, item.ID), false); err != nil {
		return "", err
	}

	return "", nil
}

// rulesSetCommand writes a kind's mode in the crew file, by the owner's hand only: the one way a kind counts as on.
func (a *app) rulesSetCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "set <kind> <off|shadow|on>",
		Short: "Set how a kind of typed question is decided, in the crew file (the owner's hand only; on acts only when he set it)",
		Args:  cobra.ExactArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			kind, mode := args[0], crew.RuleMode(args[1])

			if err := a.ownerHand("zmina rules set"); err != nil {
				return err
			}

			return a.withState(func(s *shift.Shift) error {
				e, err := crew.Open(s.Crew.Path)
				if err != nil {
					return err
				}

				how := "zmina rules set " + kind + " " + string(mode)

				// The file says on already, but not by his hand: the same bytes would keep no version, so his command passes through
				// shadow first and the history has him write on.
				if mode == crew.RuleOn && s.Crew.Rules.Mode(kind) == crew.RuleOn && !ruleOwnerWrote(s.Crew, kind) {
					if err := e.SetRule(kind, crew.RuleShadow); err != nil {
						return err
					}

					e.Note(s.By, how+" (from on not set by the owner's hand)")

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
			if !slices.Contains(crew.RuleKinds, kind) {
				return fmt.Errorf("%s: no such kind (%s)", kind, strings.Join(crew.RuleKinds, ", "))
			}

			if err := a.ownerHand("zmina rules resume"); err != nil {
				return err
			}

			return a.withState(func(s *shift.Shift) error {
				j := readRulesJournal(s.Crew)

				d, ok := j.demoted(kind)
				if !ok {
					fmt.Fprintf(a.out, "rules: %s is not demoted; it is %s\n", kind, readRule(s.Crew, kind).Mode)

					return nil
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
