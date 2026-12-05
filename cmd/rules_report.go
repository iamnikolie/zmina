package cmd

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
)

// The shadow report (see Typed asks in shadow, The shadow report, in skill.md): per kind, how the rule's verdicts compared with the
// answers of whoever decides today, and whether the kind is ready to be turned on. It only reads the asks: it never turns a kind
// on (the crew file is the owner's), never writes an ask and keeps nothing.

// What a kind must show in shadow before the report calls it ready: days since its first typed ask, answers compared, no false
// yes, and at most a fifth of the answers missed. A kind short of answers this long after its first typed ask is told it has not
// enough to judge: it stays in shadow.
const (
	ruleReadyDays     = 7
	ruleReadyAnswered = 10
	ruleReadyMissedPc = 20
	ruleThinDays      = 21
)

// ruleTally is one kind's shadow measure: its typed asks (a look zmina put to the owner on a disagreement is not one: its answer
// is the item's), how many were answered and compared (agree, false-yes, missed), how many wait for an answer or for the rule,
// how many zmina closed with no answer, whose answer each baseline is, the disagreements whose look the owner has not answered,
// and from when.
type ruleTally struct {
	Kind       string    `json:"kind"`
	Mode       string    `json:"mode"`
	Asks       int       `json:"asks"`
	Answered   int       `json:"answered"`
	Agree      int       `json:"agree"`
	FalseYes   int       `json:"false_yes"`
	Missed     int       `json:"missed"`
	Open       int       `json:"open"`
	Unanswered int       `json:"unanswered"`
	ByOwner    int       `json:"by_owner"`
	ByRole     int       `json:"by_role"`
	LooksOpen  int       `json:"looks_open"`
	First      time.Time `json:"first,omitzero"`
	Days       int       `json:"days"`
	Ready      bool      `json:"ready"`
	Why        []string  `json:"why,omitempty"`
}

// ruleReport counts the shadow asks of kind created at or after since (zero: all) out of items, as of now.
func ruleReport(items []asks.Ask, kind string, mode crew.RuleMode, since, now time.Time) ruleTally {
	r := ruleTally{Kind: kind, Mode: string(mode)}

	byID := make(map[string]asks.Ask, len(items))
	for _, it := range items {
		byID[it.ID] = it
	}

	for _, it := range items {
		rr := it.Rule
		if rr == nil || rr.Kind != kind || rr.Mode != asks.RuleShadow || rr.Of != "" || it.Created.Before(since) {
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

	r.judge(now)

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
		r.Missed++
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

// judge says whether the kind is ready, and why not: every gate it misses, or, with too few answers this long after its first
// typed ask, that there is not enough to judge.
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
			plural(r.LooksOpen, "look", "looks")))
	}

	r.Ready, r.Why = len(why) == 0, why
}

// line is the tally as the report prints it: the counts, then ready or not ready with every reason.
func (r ruleTally) line() string {
	if r.Asks == 0 {
		return fmt.Sprintf("%s (%s): no shadow data\n", r.Kind, r.Mode)
	}

	var b strings.Builder

	fmt.Fprintf(&b, "%s (%s): %d %s, %d answered: %d agree, %d false-yes, %d missed; %d open", r.Kind, r.Mode, r.Asks,
		plural(r.Asks, "ask", "asks"), r.Answered, r.Agree, r.FalseYes, r.Missed, r.Open)

	if r.Unanswered > 0 {
		fmt.Fprintf(&b, ", %d closed unanswered", r.Unanswered)
	}

	fmt.Fprintf(&b, " · baselines: %d the owner's, %d a role's · since %s (%d days)\n", r.ByOwner, r.ByRole,
		r.First.Local().Format("2006-01-02"), r.Days)

	if r.Ready {
		b.WriteString("  ready: the owner may set it on in the crew file\n")
	} else {
		b.WriteString("  not ready: " + strings.Join(r.Why, "; ") + "\n")
	}

	return b.String()
}

// rulesGroup is zmina rules: what the crew's rules did. Its pass, _rules, is the ticker's and stays a command of its own.
func (a *app) rulesGroup() *cobra.Command {
	c := &cobra.Command{
		Use:   "rules",
		Short: "Decisions by rules: how each kind did in shadow (report), and the owner's set and resume",
		Args:  cobra.NoArgs,
	}

	c.AddCommand(a.rulesReportCommand(), a.rulesSetCommand(), a.rulesResumeCommand())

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

			return a.printRuleReport(ruleReports(items, c.Rules, kind, from, now), asJSON)
		},
	}

	c.Flags().StringVar(&kind, "kind", "", "one kind ("+crew.KindsWord()+")")
	c.Flags().StringVar(&since, "since", "", "only typed asks this recent: 12h, 7d (default: all)")
	c.Flags().BoolVar(&asJSON, "json", false, "JSON output")

	return c
}

// ruleReports is the tally of kind, or with none of every kind the crew file sets or that has shadow data (a kind read by meaning the
// file no longer names too).
func ruleReports(items []asks.Ask, rules crew.Rules, kind string, since, now time.Time) []ruleTally {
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

		t := ruleReport(items, k, rules.Mode(k), since, now)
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
