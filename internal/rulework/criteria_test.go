package rulework

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/iamnikolie/zmina/internal/asks"
)

// The first ten accepted since the kind's start or its last resume are samples, then one of each five, drawn as they come: the
// count alone tells no role which draft goes to the owner.
func TestCriteriaRuleSamples(t *testing.T) {
	// The draw picks the given place in each five (1 to 5); the samples follow it, one a five.
	for _, at := range []int{1, 3, 5} {
		var got []int

		samples := 0

		for n := 1; n <= 25; n++ {
			place := (n-SampleFirst-1)%SampleEvery + 1
			draw := func(k int) int {
				assert.Equal(t, SampleEvery-place+1, k, "n %d: one chance in the drafts left in its five", n)

				if place == at {
					return 0
				}

				return 1 % k
			}

			if Sampled(n, SampleTaken(n, samples), draw) {
				got = append(got, n)
				samples++
			}
		}

		want := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
		for first := SampleFirst + 1; first <= 25; first += SampleEvery {
			want = append(want, first+at-1)
		}

		assert.Equal(t, want, got, "drawn at place %d", at)
	}

	// The last of a five with none drawn yet is sure; a five that had its sample takes no other.
	never := func(k int) int { return k - 1 }
	assert.True(t, Sampled(15, SampleTaken(15, 10), never))
	assert.False(t, Sampled(15, SampleTaken(15, 11), func(int) int { return 0 }))
	assert.False(t, SampleTaken(16, 11), "a new five")
	assert.True(t, SampleTaken(16, 12))

	now := time.Now()
	item := func(kind string, k asks.Kind, sample bool, at time.Time) asks.Ask {
		return asks.Ask{Kind: k, Created: at, Rule: &asks.Rule{Kind: kind, Mode: asks.RuleOn, Of: "A-1", Sample: sample}}
	}

	items := []asks.Ask{
		item("criteria:card", asks.Decided, false, now.Add(-3*time.Hour)),
		item("criteria:card", asks.Decision, true, now.Add(-2*time.Hour)),
		item("criteria:card", asks.Decision, false, now.Add(-time.Hour)), // a shadow look on a disagreement: no accepted draft
		item("criteria:spec", asks.Decided, false, now.Add(-time.Hour)),
		item("criteria:card", asks.Decided, false, now),
	}

	n, samples := AcceptedSince(items, "criteria:card", time.Time{})
	assert.Equal(t, 3, n)
	assert.Equal(t, 1, samples)

	n, samples = AcceptedSince(items, "criteria:card", now.Add(-90*time.Minute))
	assert.Equal(t, 1, n, "counted again from the resume")
	assert.Zero(t, samples)

	items[1].Class = asks.Decide
	assert.Equal(t, 1, SamplesAtOnce(items, now))
	assert.Equal(t, 0, SamplesAtOnce(items, now.Add(25*time.Hour)), "a day later the cap starts again")
}
