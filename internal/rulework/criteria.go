package rulework

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/criteria"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

// SampleFirst is how many drafts a rule accepts, from the kind's start or its last resume, that all go to the owner as samples;
// after them, one of every sampleEvery does, which one drawn as they come.
const (
	SampleFirst = 10
	SampleEvery = 5
)

// meaningAsk is what todo add --rule criteria:<k> (and todo decided) makes of an ask about a draft: the draft's absolute path and
// the sum of its text now, and its default words and recommendation.
func meaningAsk(c *crew.Crew, k string, ask *asks.Ask, noText bool, draft string) (string, string, error) {
	if draft == "" {
		return "", "", fmt.Errorf("--rule %s is about a draft: --draft <path>", rule.Meaning(k))
	}

	path, err := filepath.Abs(draft)
	if err != nil {
		return "", "", err
	}

	text, err := os.ReadFile(path)
	if err != nil {
		return "", "", fmt.Errorf("--draft: %w", err)
	}

	if err := criteria.CheckDraft(text); err != nil {
		return "", "", fmt.Errorf("--draft %s: %w", path, err)
	}

	if ask.Task != "" {
		if _, err := (&task.Store{Dir: c.Layout().Tasks(), Rename: c.Canonical}).Get(ask.Task); err != nil {
			return "", "", fmt.Errorf("--rule %s: %w", rule.Meaning(k), err)
		}
	}

	switch {
	case ask.Kind == asks.Decided && noText:
		ask.Text = "Accepted the " + k + " draft " + path
	case ask.Kind == asks.Decided:
	case noText:
		ask.Text = "Accept the " + k + " draft " + path + ": does it meet the owner's criteria?"
	}

	if ask.Rec == "" && ask.Kind != asks.Decided {
		ask.Rec = "accept it"
	}

	return path, criteria.Sum(text), nil
}

// CriteriaStoreOf is the crew's criteria and their checks.
func CriteriaStoreOf(c *crew.Crew) criteria.Store { return criteria.Store{Dir: c.Layout().Criteria()} }

// CheckCriteria warns of each kind whose latest criteria version the owner's zmina criteria set did not write (a file written
// or rewritten by another hand): no rule holds a draft to it, every ask of the kind goes to the owner. Nothing when every kind's
// latest is his, or none is written.
func CheckCriteria(c *crew.Crew, add func(name, level, format string, args ...any)) {
	store := CriteriaStoreOf(c)

	kinds, err := store.Kinds()
	if err != nil {
		add("criteria", "warn", "criteria: %s does not read: %v", c.Layout().Criteria(), err)

		return
	}

	for _, k := range kinds {
		v, err := store.Latest(k)
		if err != nil {
			add("criteria", "warn", "criteria: %s does not read: %v", k, err)

			continue
		}

		if why := store.Owned(v); why != "" {
			add("criteria", "warn", "criteria: %s %s; no rule holds a draft to it, its asks go to the owner: zmina criteria set %s "+
				"--file <the text> from his shell writes the text he means", k, why, k)
		}
	}
}

// Sampled reports whether the n-th draft a rule accepted goes to the owner as a sample: each of the first ten, then one of each
// five after (11-15, 16-20, ...), drawn as they come so that the count tells no role which draft he reads: none when taken (one
// of n's five was a sample already), else one chance in the drafts left in the five, the last of them sure. draw(k) is a random
// number in [0, k).
func Sampled(n int, taken bool, draw func(int) int) bool {
	switch {
	case n <= SampleFirst:
		return true
	case taken:
		return false
	}

	return draw(SampleEvery-(n-SampleFirst-1)%SampleEvery) == 0
}

// SampleTaken reports whether one of the five the n-th accepted draft is in was a sample already, out of the samples the rule
// added since the kind's start or last resume: one a five after the first ten.
func SampleTaken(n, samples int) bool {
	return n > SampleFirst && samples > SampleFirst+(n-SampleFirst-1)/SampleEvery
}

// AcceptedSince is how many drafts the rule of kind accepted at or after since (the decided items and the samples it added), and
// how many of them were samples.
func AcceptedSince(items []asks.Ask, kind string, since time.Time) (int, int) {
	n, samples := 0, 0

	for _, it := range items {
		r := it.Rule
		if r == nil || r.Kind != kind || r.Mode != asks.RuleOn || r.Of == "" || it.Created.Before(since) {
			continue
		}

		if it.Kind == asks.Decided || r.Sampled() {
			n++
		}

		if r.Sampled() {
			samples++
		}
	}

	return n, samples
}

// ResumedAt is when kind was last resumed (zero: never): the count of accepted drafts starts again there, the first ten sampled
// again.
func ResumedAt(j RulesJournal, kind string) time.Time {
	for _, e := range slices.Backward(j.Entries) {
		if e.Kind == kind && e.What == RuleResumed {
			return e.At
		}
	}

	return time.Time{}
}

// SamplesAtOnce is how many samples of accepted drafts went to the owner at once (decides) in the 24 hours before now, every kind
// read by meaning together: rules.pings caps them.
func SamplesAtOnce(items []asks.Ask, now time.Time) int {
	n := 0

	for _, it := range items {
		if it.Rule.Sampled() && it.Class == asks.Decide && it.Created.After(now.Add(-24*time.Hour)) {
			n++
		}
	}

	return n
}

// CriteriaCheckOf is the check the ask's rule read, nil when it is not kept.
func CriteriaCheckOf(s *shift.Shift, ask asks.Ask) (*criteria.Check, error) {
	k, _ := rule.MeaningOf(ask.Rule.Kind)

	checks, err := CriteriaStoreOf(s.Crew).Checks(k)
	if err != nil {
		return nil, err
	}

	for i := range checks {
		if checks[i].N == ask.Rule.Check {
			return &checks[i], nil
		}
	}

	return nil, nil
}
