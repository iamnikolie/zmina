package asks

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// Spent counts the budgeted questions a role's sessions put to the owner in the last 7 days, its instances' with it,
// whatever became of them, under whatever role they were filed; apart from them, those that lapsed unanswered in the
// same 7 days, by when they lapsed: a question lapses at the shelf, a week after it was asked by default.
func TestSpent(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	base := func(n string) string {
		r, _, _ := strings.Cut(n, "#")

		return r
	}

	lapsed := func(a Ask, at time.Time) Ask {
		a.State, a.Answer, a.Updated = Ignored, "lapsed after 7d unanswered", at

		return a
	}

	all := []Ask{
		{ID: "A-1", Role: "dev", By: "dev", Budgeted: true, State: Open, Created: now.Add(-time.Hour)},
		{ID: "A-2", Role: "dev#2", By: "dev#2", Budgeted: true, State: Answered, ClosedBy: "owner", Answer: "no", Created: now.Add(-2 * day)},
		lapsed(Ask{ID: "A-3", Role: "dev", By: "dev", Budgeted: true, Created: now.Add(-7*day - time.Hour)}, now.Add(-time.Hour)),
		{ID: "A-4", Role: "dev", By: "dev", Budgeted: true, State: Yes, Passed: now.Add(-time.Hour), Created: now.Add(-3 * time.Hour)},
		{ID: "A-5", Role: "dev", By: "dev", Budgeted: true, State: Open, Created: now.Add(-BudgetWeek)},
		{ID: "A-6", Role: "dev", By: "dev", State: Open, Created: now.Add(-time.Hour)},
		{ID: "A-7", Role: "planner", By: "planner", Budgeted: true, State: Open, Created: now.Add(-time.Hour)},
		lapsed(Ask{ID: "A-8", Role: "dev", By: "dev", Budgeted: true, Created: now.Add(-15 * day)}, now.Add(-8*day)),
		{ID: "A-9", Role: "dev", By: "planner", Budgeted: true, State: Open, Created: now.Add(-time.Hour)},
	}

	asked, wasted := Spent(all, "dev", now, base)
	assert.Equal(t, 3, asked, "A-1, A-2 and A-4: A-3 and A-5 were asked a week ago, A-6 was never budgeted, A-7 and A-9 are planner's")
	assert.Equal(t, 2, wasted, "A-3 at the shelf an hour ago, A-4 past its until; A-8 lapsed 8 days ago")

	asked, wasted = Spent(all, "planner", now, base)
	assert.Equal(t, 2, asked, "A-9 filed in dev's name from a planner session is planner's")
	assert.Zero(t, wasted)
}

// A lapse is dated by its close: Passed past an until, else the Updated the close wrote.
func TestLapsedAt(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	assert.Equal(t, now, Ask{Passed: now, Updated: now.Add(time.Hour)}.LapsedAt())
	assert.Equal(t, now, Ask{Updated: now}.LapsedAt())
}

// Only a close zmina made because nobody answered is a lapse: an answer, a twin closed, an open ask are not.
func TestLapsedUnanswered(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	assert.True(t, Ask{State: Ignored, Answer: "lapsed after 7d unanswered"}.LapsedUnanswered())
	assert.True(t, Ask{State: Yes, Answer: "lapsed after 7d unanswered: the recommendation is taken"}.LapsedUnanswered())
	assert.True(t, Ask{State: Yes, Passed: now}.LapsedUnanswered())
	assert.False(t, Ask{State: Open, Passed: now}.LapsedUnanswered(), "open past its until, no recommendation to take")
	assert.False(t, Ask{State: Yes, ClosedBy: "owner"}.LapsedUnanswered())
	assert.False(t, Ask{State: Ignored, Answer: "closed with its twin L-3"}.LapsedUnanswered())
}
