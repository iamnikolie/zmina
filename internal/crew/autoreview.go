package crew

import (
	"fmt"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/iamnikolie/zmina/internal/route"
)

// The default and the most rounds of the auto_review key.
const (
	DefaultAutoReviewRounds = 2
	MaxAutoReviewRounds     = 5
)

// The least and the most the auto_review key's plant may be: one review in that many is planted.
const (
	MinAutoReviewPlant = 2
	MaxAutoReviewPlant = 100
)

// The least and the most the auto_review key's sample may be: one trusted task in that many is drawn for a deep check.
const (
	MinAutoReviewSample = 2
	MaxAutoReviewSample = 20
)

// AutoReview is the crew's review without the dispatcher: when a role closes a task that has a worktree as done, zmina
// makes the review task for the seat the routes' review rule picks, and hands a reject back to the author, up to Rounds
// reviews of one task. Absent or off: Rounds is 0 and nothing changes. Written `auto_review: on` (the default rounds),
// `off`, or `auto_review: {rounds: 3}`. Verify (`auto_review: {verify: on}`, off by default) has the findings of a reject
// checked against the code by a second seat before the author is handed them. Plant (`auto_review: {verify: on, plant: 10}`,
// off by default, and only with verify) has one round-1 review in every Plant read a copy of the work with a known defect
// planted in it, to score the reviewers by what they catch. Sample (`auto_review: {sample: 4}`, off by default) gives the work
// of a role whose done has held one round, and draws one such task in Sample for a deep check on the full rounds
// (docs/review-sampled-depth.md).
type AutoReview struct {
	Rounds int  `yaml:"-"`
	Verify bool `yaml:"-"`
	Plant  int  `yaml:"-"`
	Sample int  `yaml:"-"`
}

// UnmarshalYAML reads on or off, or a block with rounds, verify, plant and sample, the only keys it has: another is an error, since a
// mistyped key would otherwise be a review loop that silently runs another number of times, or unverified. A plant without
// verify is an error too: the planted defect is taken out of the findings before the verify, and without one it would reach
// the author.
func (a *AutoReview) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		switch strings.ToLower(strings.TrimSpace(n.Value)) {
		case "on", "true", "yes":
			*a = AutoReview{Rounds: DefaultAutoReviewRounds}
		case "off", "false", "no", "":
			*a = AutoReview{}
		default:
			return fmt.Errorf("auto_review: %q: want on, off or {rounds: N}", n.Value)
		}

		return nil
	case yaml.MappingNode:
		rounds, verify, plant, plantLine, sample := DefaultAutoReviewRounds, false, 0, 0, 0

		for i := 0; i+1 < len(n.Content); i += 2 {
			key, value := n.Content[i], n.Content[i+1]

			switch key.Value {
			case "rounds":
			case "verify":
				on, ok := onOff(value.Value)
				if !ok {
					return fmt.Errorf("line %d: auto_review verify is on or off, not %q", value.Line, value.Value)
				}

				verify = on

				continue
			case "plant":
				v, err := readPlant(value)
				if err != nil {
					return err
				}

				plant, plantLine = v, key.Line

				continue
			case "sample":
				v, err := readSample(value)
				if err != nil {
					return err
				}

				sample = v

				continue
			default:
				return fmt.Errorf("line %d: auto_review has no key %q (rounds, verify, plant, sample)", key.Line, key.Value)
			}

			v, err := strconv.Atoi(strings.TrimSpace(value.Value))
			if err != nil || v < 1 || v > MaxAutoReviewRounds {
				return fmt.Errorf("line %d: auto_review rounds is a number from 1 to %d, not %q", value.Line, MaxAutoReviewRounds, value.Value)
			}

			rounds = v
		}

		if plant > 0 && !verify {
			return fmt.Errorf("line %d: auto_review plant needs verify: on (the planted defect is taken out of the findings by the verify)",
				plantLine)
		}

		*a = AutoReview{Rounds: rounds, Verify: verify, Plant: plant, Sample: sample}

		return nil
	}

	return fmt.Errorf("auto_review: want on, off or {rounds: N}")
}

// readPlant reads auto_review's plant: off, or a number from MinAutoReviewPlant to MaxAutoReviewPlant.
func readPlant(value *yaml.Node) (int, error) {
	if on, ok := onOff(value.Value); ok && !on {
		return 0, nil
	}

	v, err := strconv.Atoi(strings.TrimSpace(value.Value))
	if err != nil || v < MinAutoReviewPlant || v > MaxAutoReviewPlant {
		return 0, fmt.Errorf("line %d: auto_review plant is off or a number from %d to %d (one review in that many), not %q", value.Line,
			MinAutoReviewPlant, MaxAutoReviewPlant, value.Value)
	}

	return v, nil
}

// readSample reads auto_review's sample: off, or a number from MinAutoReviewSample to MaxAutoReviewSample.
func readSample(value *yaml.Node) (int, error) {
	if on, ok := onOff(value.Value); ok && !on {
		return 0, nil
	}

	v, err := strconv.Atoi(strings.TrimSpace(value.Value))
	if err != nil || v < MinAutoReviewSample || v > MaxAutoReviewSample {
		return 0, fmt.Errorf("line %d: auto_review sample is off or a number from %d to %d (one trusted task in that many is a deep check), not %q",
			value.Line, MinAutoReviewSample, MaxAutoReviewSample, value.Value)
	}

	return v, nil
}

// onOff reads a yes/no word of the crew file; ok is false for anything else.
func onOff(v string) (on, ok bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "on", "true", "yes":
		return true, true
	case "off", "false", "no":
		return false, true
	}

	return false, false
}

// AutoReviewVerify reports whether the findings of a reject are verified before they reach the author: the loop is on (a
// review rule and rounds) and the block says verify: on.
func (c *Crew) AutoReviewVerify() bool {
	return c.AutoReviewRounds() > 0 && c.AutoReview.Verify
}

// AutoReviewPlant is one in how many round-1 reviews read a copy of the work with a planted defect: 0 unless the loop verifies
// findings (AutoReviewVerify) and the block names a plant.
func (c *Crew) AutoReviewPlant() int {
	if !c.AutoReviewVerify() {
		return 0
	}

	return c.AutoReview.Plant
}

// AutoReviewSample is one in how many tasks of a trusted role is drawn for a deep check: 0 unless the loop is on (a review rule
// and rounds) and the block names a sample, and then every role is on the crew's rounds.
func (c *Crew) AutoReviewSample() int {
	if c.AutoReviewRounds() == 0 {
		return 0
	}

	return c.AutoReview.Sample
}

// AutoReviewRounds is how many reviews of one task zmina makes by itself: 0 when auto_review is off, and when the routes
// have no review rule, which picks the reviewer (the key does nothing then, and zmina doctor says so).
func (c *Crew) AutoReviewRounds() int {
	if _, ok := c.ReviewRule(); !ok {
		return 0
	}

	return c.AutoReview.Rounds
}

// ReviewRule is the routes' review rule, which says who reviews; ok is false when they have none.
func (c *Crew) ReviewRule() (rule route.Rule, ok bool) {
	for _, r := range c.routes.Rules {
		if r.Kind == route.Review {
			return r, true
		}
	}

	return route.Rule{}, false
}
