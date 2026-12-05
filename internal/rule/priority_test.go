package rule

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var priorityNow = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

func waiting(name string, rank int, task string, ago time.Duration) PriorityCrew {
	c := PriorityCrew{Crew: name, Rank: rank, Task: task}
	if task != "" {
		c.Since = priorityNow.Add(-ago)
	}

	return c
}

// The owner's order: ranked crews before unranked ones, the lower rank first, a tie and the unranked ones by the older waiting
// task, a crew with none waiting after one with, then the name.
func TestComparePriority(t *testing.T) {
	crews := []PriorityCrew{
		waiting("lab", 0, "", 0),
		waiting("ops", 0, "T-4", 5*time.Minute),
		waiting("office", 2, "T-2", 10*time.Minute),
		waiting("beta", 0, "T-7", 50*time.Minute),
		waiting("acme", 2, "T-1", 30*time.Minute),
		waiting("zeta", 1, "", 0),
		waiting("alpha", 0, "", 0),
	}

	slices.SortFunc(crews, ComparePriority)

	var got []string
	for _, c := range crews {
		got = append(got, c.Crew)
	}

	assert.Equal(t, []string{"zeta", "acme", "office", "beta", "ops", "alpha", "lab"}, got)
}

func TestPriority(t *testing.T) {
	self := waiting("acme-office", 2, "T-9", 40*time.Minute)

	cases := map[string]struct {
		f      PriorityFacts
		answer Answer
		failed []string
		ahead  string
	}{
		"a lower rank goes first": {
			f:      PriorityFacts{Self: self, Others: []PriorityCrew{waiting("acme", 1, "T-3", 2*time.Minute)}},
			answer: Yes,
			ahead:  "acme (rank 1, T-3 waiting 2m) before acme-office (rank 2, T-9 waiting 40m)",
		},
		"a tie goes to the older task": {
			f:      PriorityFacts{Self: self, Others: []PriorityCrew{waiting("acme", 2, "T-3", 2*time.Hour)}},
			answer: Yes,
		},
		"an unranked crew after a ranked one": {
			f:      PriorityFacts{Self: waiting("acme-lab", 0, "T-5", 3*time.Hour), Others: []PriorityCrew{self}},
			answer: Yes,
		},
		"this crew first": {
			f:      PriorityFacts{Self: self, Others: []PriorityCrew{waiting("acme-lab", 0, "T-5", 3*time.Hour)}},
			answer: Owner,
			failed: []string{"ahead"},
			ahead:  "none: acme-office (rank 2, T-9 waiting 40m) goes first of 2 (acme-lab (rank none, T-5 waiting 3h) next)",
		},
		"no other crew holds a start": {
			f:      PriorityFacts{Self: self},
			answer: Owner,
			failed: []string{"ahead"},
			ahead:  "no other crew holds a start",
		},
		"no rank anywhere": {
			f: PriorityFacts{Self: waiting("acme", 0, "T-1", time.Hour),
				Others: []PriorityCrew{waiting("acme-lab", 0, "T-5", 3*time.Hour)}},
			answer: Owner,
			failed: []string{"ranked"},
		},
		"a crew not read": {
			f: PriorityFacts{Self: self, Others: []PriorityCrew{waiting("acme", 1, "T-3", 0)},
				Unread: []string{"acme-lab: state.json: unexpected end of JSON input"}},
			answer: Owner,
			failed: []string{"crews read"},
		},
		"waited long enough": {
			f:      PriorityFacts{Self: self, Others: []PriorityCrew{waiting("acme", 1, "T-3", 0)}, Waited: PriorityWaitMax},
			answer: Owner,
			failed: []string{"wait"},
		},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			c.f.Now = priorityNow
			v := Priority(c.f)

			assert.Equal(t, KindPriority, v.Kind)
			assert.Equal(t, "rule priority v1", v.By())
			assert.Equal(t, c.answer, v.Answer, "%+v", v.Facts)
			require.Len(t, v.Facts, 4, "every fact is kept")

			var failed []string
			for _, f := range v.Failed() {
				failed = append(failed, f.Name)
			}

			assert.Equal(t, c.failed, failed)

			if c.ahead != "" {
				i := slices.IndexFunc(v.Facts, func(f Fact) bool { return f.Name == "ahead" })
				assert.Equal(t, c.ahead, v.Facts[i].Got)
			}
		})
	}
}

// The first crew is the one both crews would name, whichever of them asks.
func TestPriorityFirstIsTheSameFromEitherSide(t *testing.T) {
	a, b := waiting("acme", 0, "T-1", time.Hour), waiting("acme-lab", 3, "", 0)

	one := PriorityFirst(PriorityFacts{Self: a, Others: []PriorityCrew{b}})
	two := PriorityFirst(PriorityFacts{Self: b, Others: []PriorityCrew{a}})

	assert.Equal(t, "acme-lab", one.Crew)
	assert.Equal(t, one, two)
	assert.True(t, strings.HasPrefix(Priority(PriorityFacts{Self: a, Others: []PriorityCrew{b}, Now: priorityNow}).Facts[2].Got,
		"acme-lab (rank 3, no task waiting) before acme"))
}
