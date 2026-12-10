package cmd

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/txt"
)

// The shadow report (see Typed asks in shadow, The shadow report, in the skill reference): per kind, how the rule's verdicts compared with the
// answers of whoever decides today, and whether the kind is ready to be turned on. It only reads the asks: it never turns a kind
// on (the crew file is the owner's), never writes an ask and keeps nothing.

// What a kind must show in shadow before the report calls it ready: days in shadow (since its first typed ask or its last
// demotion, shadowFrom), answers compared, no false yes, and at most a fifth of the answers missed. A kind short of answers this
// long in shadow is told it has not enough to judge: it stays in shadow.
const (
	ruleReadyDays     = 7
	ruleReadyAnswered = 10
	ruleReadyMissedPc = 20
	ruleThinDays      = 21
)

// The owner's two choices on accept's batch form, made: each kept here alone; nothing else reads them.
const (
	// batchVerdictsReady (O1): the batch form's verdicts count toward readiness together with the task form's; the report still
	// shows the two forms apart.
	batchVerdictsReady = true
	// heldByDesignMissed (O2): a typed accept item the rule sent to the owner by design (a stored format, the rules' own code or
	// the skill reference's Rules section touched) that its decider took is no miss: it shows as held by design, outside the missed share.
	heldByDesignMissed = false
)

// The owner's choice on the days in shadow, made: kept here alone; nothing else reads it.
const (
	// shadowDaysRestart (D1): a kind's days in shadow count again from its last demotion (his answer in words to an item its rule
	// took); before any demotion, from its first typed ask.
	shadowDaysRestart = true
)

// ruleTally is one kind's shadow measure: its typed asks (a look zmina put to the owner on a disagreement is not one: its answer
// is the item's), how many were answered and compared (agree, false-yes, missed), how many wait for an answer or for the rule,
// how many zmina closed with no answer, whose answer each baseline is, the disagreements whose look the owner has not answered,
// and from when.
type ruleTally struct {
	Kind       string `json:"kind"`
	Mode       string `json:"mode"`
	Asks       int    `json:"asks"`
	Answered   int    `json:"answered"`
	Agree      int    `json:"agree"`
	FalseYes   int    `json:"false_yes"`
	Missed     int    `json:"missed"`
	Open       int    `json:"open"`
	Unanswered int    `json:"unanswered"`
	ByOwner    int    `json:"by_owner"`
	ByRole     int    `json:"by_role"`
	LooksOpen  int    `json:"looks_open"`
	// Held is how many answered items the rule sent to the owner by design (heldByDesignMissed: counted in Missed too, or not).
	Held int `json:"held_by_design"`
	// Task and Batch are accept's two forms apart, each counted whole (nil for any other kind): the counts above are those of the
	// forms readiness reads (batchVerdictsReady).
	Task  *ruleForm `json:"task,omitempty"`
	Batch *ruleForm `json:"batch,omitempty"`
	First time.Time `json:"first,omitzero"`
	Days  int       `json:"days"`
	Ready bool      `json:"ready"`
	Why   []string  `json:"why,omitempty"`
}

// ruleForm is one form of accept's counts in the report: about a task, or about a batch (an integration branch).
type ruleForm struct {
	Asks     int `json:"asks"`
	Answered int `json:"answered"`
	Agree    int `json:"agree"`
	FalseYes int `json:"false_yes"`
	Missed   int `json:"missed"`
	Held     int `json:"held_by_design"`
	Open     int `json:"open"`
}

// ruleReport counts the shadow asks of kind created at or after since (zero: all) out of items, as of now; demoted is the latest
// demotion of kind the rules journal keeps (zero: none). For accept it counts both forms apart too, and only the forms readiness
// reads in the tally itself.
func ruleReport(items []asks.Ask, kind string, mode crew.RuleMode, since, now, demoted time.Time) ruleTally {
	r := ruleTallyOf(items, kind, mode, since, func(it asks.Ask) bool { return !batchItem(it) || batchVerdictsReady })

	if kind == rule.KindAccept {
		r.Task = ruleTallyOf(items, kind, mode, since, func(it asks.Ask) bool { return !batchItem(it) }).form()
		r.Batch = ruleTallyOf(items, kind, mode, since, batchItem).form()
	}

	r.First = shadowFrom(items, kind, r.First, demoted, shadowDaysRestart)
	r.judge(now)

	return r
}

// shadowFrom is when kind's days in shadow count from: its first typed ask (first), or, with restart, its last demotion when that
// came later: the journal's (demoted), or the owner's answer in words to an item its rule took, so a demotion only one of them
// keeps still counts.
func shadowFrom(items []asks.Ask, kind string, first, demoted time.Time, restart bool) time.Time {
	if !restart || first.IsZero() {
		return first
	}

	if demoted.After(first) {
		first = demoted
	}

	for _, it := range items {
		if rulework.RuleRedoable(it) && it.State == asks.Answered && it.Rule.Kind == kind && it.Updated.After(first) {
			first = it.Updated
		}
	}

	return first
}

// batchItem reports whether a typed item is about a batch (an integration branch) rather than a task.
func batchItem(it asks.Ask) bool { return it.Rule != nil && it.Rule.Branch != "" }

func (r ruleTally) form() *ruleForm {
	return &ruleForm{Asks: r.Asks, Answered: r.Answered, Agree: r.Agree, FalseYes: r.FalseYes, Missed: r.Missed, Held: r.Held,
		Open: r.Open}
}

// ruleTallyOf counts the shadow asks of kind that counted says count.
func ruleTallyOf(items []asks.Ask, kind string, mode crew.RuleMode, since time.Time, counted func(asks.Ask) bool) ruleTally {
	r := ruleTally{Kind: kind, Mode: string(mode)}

	byID := make(map[string]asks.Ask, len(items))
	for _, it := range items {
		byID[it.ID] = it
	}

	for _, it := range items {
		rr := it.Rule
		if rr == nil || rr.Kind != kind || rr.Mode != asks.RuleShadow || rr.Of != "" || it.Created.Before(since) || !counted(it) {
			continue
		}

		r.Asks++
		if r.First.IsZero() || it.Created.Before(r.First) {
			r.First = it.Created
		}

		_, hasBase := it.Baseline()

		switch {
		case rr.Agreed != "":
			r.Answered++
			r.count(it, byID)
		case it.Open() || (hasBase && !rr.Gathered()):
			r.Open++
		default:
			r.Unanswered++
		}
	}

	return r
}

// count adds an answered ask's comparison and whose answer it was compared with: the owner's when he answered it, redid it, or
// answered the look zmina put to him on it; else a role's (a role took it, or a lead answered it), and when that disagreed with the
// rule and its look still waits, one look open. A look left open after the owner redid the item counts for nothing: his redo is
// the baseline.
func (r *ruleTally) count(it asks.Ask, byID map[string]asks.Ask) {
	switch it.Rule.Agreed {
	case asks.RuleAgree:
		r.Agree++
	case asks.RuleFalseYes:
		r.FalseYes++
	case asks.RuleMissed:
		if byDesign(it.Rule.Facts) {
			r.Held++
		}

		if !byDesign(it.Rule.Facts) || heldByDesignMissed {
			r.Missed++
		}
	}

	look, hasLook := byID[it.Rule.Look]
	lookAnswered := hasLook && look.Rule != nil && look.Rule.Agreed != ""

	switch {
	case ownerDecided(it) || lookAnswered:
		r.ByOwner++
	default:
		r.ByRole++

		if hasLook && look.Open() {
			r.LooksOpen++
		}
	}
}

// byDesign reports whether a verdict sent the item to the owner by design: a fact of the diff the rule never says yes on failed (a
// stored format, the rules' own code or the skill reference's Rules section).
func byDesign(facts []asks.Fact) bool {
	for _, f := range facts {
		if !f.Held && (f.Name == rule.FactStoredFormat || f.Name == rule.FactRules) {
			return true
		}
	}

	return false
}

// judge says whether the kind is ready, and why not: every gate it misses, or, with too few answers this long in shadow (from
// r.First), that there is not enough to judge.
func (r *ruleTally) judge(now time.Time) {
	if r.Asks == 0 {
		r.Why = []string{"no shadow data"}

		return
	}

	span := now.Sub(r.First)
	r.Days = int(span / (24 * time.Hour))

	var why []string

	switch {
	case r.Answered < ruleReadyAnswered && span >= ruleThinDays*24*time.Hour:
		why = append(why, fmt.Sprintf("not enough: %d answered in %d days, stays in shadow", r.Answered, r.Days))
	case r.Answered < ruleReadyAnswered:
		why = append(why, fmt.Sprintf("%d answered, needs %d", r.Answered, ruleReadyAnswered))
	}

	if span < ruleReadyDays*24*time.Hour {
		why = append(why, fmt.Sprintf("%d days in shadow, needs %d", r.Days, ruleReadyDays))
	}

	if r.FalseYes > 0 {
		why = append(why, fmt.Sprintf("%d false-yes, needs none", r.FalseYes))
	}

	if r.Answered > 0 && r.Missed*100 > r.Answered*ruleReadyMissedPc {
		why = append(why, fmt.Sprintf("%d of %d missed, needs at most %d%%", r.Missed, r.Answered, ruleReadyMissedPc))
	}

	if r.LooksOpen > 0 {
		why = append(why, fmt.Sprintf("%d %s for the owner still open: his answer is the baseline", r.LooksOpen,
			txt.Plural(r.LooksOpen, "look", "looks")))
	}

	r.Ready, r.Why = len(why) == 0, why
}

// line is the tally as the report prints it: the counts (the items held by design apart when they are no miss), then ready or not
// ready with every reason. With none of the asks readiness reads, it is no shadow data, or, with batch items only (when only the
// task form is read), the forms apart.
func (r ruleTally) line() string {
	if forms := r.formsLine(); r.Asks == 0 && forms != "" {
		return fmt.Sprintf("%s (%s): no task-form ask in shadow\n", r.Kind, r.Mode) + forms
	} else if r.Asks == 0 {
		return fmt.Sprintf("%s (%s): no shadow data\n", r.Kind, r.Mode)
	}

	var b strings.Builder

	fmt.Fprintf(&b, "%s (%s): %d %s, %d answered: %d agree, %d false-yes, %d missed", r.Kind, r.Mode, r.Asks,
		txt.Plural(r.Asks, "ask", "asks"), r.Answered, r.Agree, r.FalseYes, r.Missed)

	if r.Held > 0 && !heldByDesignMissed {
		fmt.Fprintf(&b, ", %d held by design", r.Held)
	}

	fmt.Fprintf(&b, "; %d open", r.Open)

	if r.Unanswered > 0 {
		fmt.Fprintf(&b, ", %d closed unanswered", r.Unanswered)
	}

	fmt.Fprintf(&b, " · baselines: %d the owner's, %d a role's · since %s (%d days)\n", r.ByOwner, r.ByRole,
		r.First.Local().Format("2006-01-02"), r.Days)

	b.WriteString(r.formsLine())

	if r.Ready {
		b.WriteString("  ready: the owner may set it on in the crew file\n")
	} else {
		b.WriteString("  not ready: " + strings.Join(r.Why, "; ") + "\n")
	}

	return b.String()
}

// formsLine is accept's two forms apart, and the items held by design, as the report prints them under the counts; "" for a kind
// with no forms or with no batch item.
func (r ruleTally) formsLine() string {
	if r.Task == nil || r.Batch == nil || r.Batch.Asks == 0 {
		return ""
	}

	form := func(name string, f *ruleForm) string {
		return fmt.Sprintf("%s %d answered of %d (%d agree, %d false-yes, %d missed)", name, f.Answered, f.Asks, f.Agree, f.FalseYes,
			f.Missed)
	}

	held, how := r.Task.Held+r.Batch.Held, "counted as missed"
	if !heldByDesignMissed {
		how = "outside missed"
	}

	reads := "the task form only"
	if batchVerdictsReady {
		reads = "both forms"
	}

	return fmt.Sprintf("  %s · %s · held by design %d (%s) · readiness reads %s\n", form("task", r.Task), form("batch", r.Batch),
		held, how, reads)
}

// rulesGroup is zmina rules: what the crew's rules did. Its pass, _rules, is the ticker's and stays a command of its own.
func (a *app) rulesGroup() *cobra.Command {
	c := &cobra.Command{
		Use:   "rules",
		Short: "Decisions by rules: how each kind did in shadow (report), and the owner's set and resume",
		Args:  cobra.NoArgs,
	}

	c.AddCommand(a.rulesReportCommand(), a.rulesWaitCommand(), a.rulesSetCommand(), a.rulesResumeCommand())

	return c
}

func (a *app) rulesReportCommand() *cobra.Command {
	var (
		kind, since string
		asJSON      bool
	)

	c := &cobra.Command{
		Use:   "report",
		Short: "Per kind, how the rule's verdicts compared with today's answers in shadow, and ready or not (it turns nothing on)",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if kind != "" && !crew.ValidKind(kind) {
				return fmt.Errorf("--kind %s: no such kind (%s)", kind, crew.KindsWord())
			}

			now := time.Now()

			var from time.Time

			if since != "" {
				d, err := parseAge(since)
				if err != nil {
					return fmt.Errorf("--since %w", err)
				}

				from = now.Add(-d)
			}

			c, err := a.loadCrew()
			if err != nil {
				return err
			}

			items, _, err := askStore(c).Scan()
			if err != nil {
				return err
			}

			return a.printRuleReport(ruleReports(items, c.Rules, rulework.ReadRulesJournal(c), kind, from, now), asJSON)
		},
	}

	c.Flags().StringVar(&kind, "kind", "", "one kind ("+crew.KindsWord()+")")
	c.Flags().StringVar(&since, "since", "", "only typed asks this recent: 12h, 7d (default: all)")
	c.Flags().BoolVar(&asJSON, "json", false, "JSON output")

	return c
}

// ruleReports is the tally of kind, or with none of every kind the crew file sets or that has shadow data (a kind read by meaning the
// file no longer names too).
func ruleReports(items []asks.Ask, rules crew.Rules, j rulework.RulesJournal, kind string, since, now time.Time) []ruleTally {
	var out []ruleTally

	kinds := rules.Kinds()

	for _, it := range items {
		if it.Rule != nil && crew.ValidKind(it.Rule.Kind) && !slices.Contains(kinds, it.Rule.Kind) {
			kinds = append(kinds, it.Rule.Kind)
		}
	}

	if kind != "" && !slices.Contains(kinds, kind) {
		kinds = append(kinds, kind)
	}

	for _, k := range kinds {
		if kind != "" && k != kind {
			continue
		}

		t := ruleReport(items, k, rules.Mode(k), since, now, j.LastDemoted(k))
		if kind == "" && t.Asks == 0 && rules.Mode(k) == crew.RuleOff {
			continue
		}

		out = append(out, t)
	}

	return out
}

func (a *app) printRuleReport(tallies []ruleTally, asJSON bool) error {
	if asJSON {
		if tallies == nil {
			tallies = []ruleTally{}
		}

		return a.printJSON(struct {
			Kinds []ruleTally `json:"kinds"`
		}{tallies})
	}

	if len(tallies) == 0 {
		fmt.Fprintln(a.out, "rules: no shadow data (the crew file sets no kind and no typed ask ran in shadow)")

		return nil
	}

	for _, t := range tallies {
		fmt.Fprint(a.out, t.line())
	}

	return nil
}
