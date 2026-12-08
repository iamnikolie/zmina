package asks

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// Spent counts a role's budgeted questions of the last 7 days, its instances' with it, whatever became of them; those
// zmina closed because nobody answered are counted again as lapsed.
func TestSpent(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	base := func(n string) string {
		r, _, _ := strings.Cut(n, "#")

		return r
	}

	all := []Ask{
		{ID: "A-1", Role: "dev", Budgeted: true, State: Open, Created: now.Add(-time.Hour)},
		{ID: "A-2", Role: "dev#2", Budgeted: true, State: Answered, ClosedBy: "owner", Answer: "no", Created: now.Add(-48 * time.Hour)},
		{ID: "A-3", Role: "dev", Budgeted: true, State: Ignored, Answer: "lapsed after 7d unanswered", Created: now.Add(-6 * 24 * time.Hour)},
		{ID: "A-4", Role: "dev", Budgeted: true, State: Yes, Passed: now.Add(-time.Hour), Created: now.Add(-3 * time.Hour)},
		{ID: "A-5", Role: "dev", Budgeted: true, State: Open, Created: now.Add(-BudgetWeek)},
		{ID: "A-6", Role: "dev", State: Open, Created: now.Add(-time.Hour)},
		{ID: "A-7", Role: "planner", Budgeted: true, State: Open, Created: now.Add(-time.Hour)},
	}

	asked, lapsed := Spent(all, "dev", now, base)
	assert.Equal(t, 4, asked, "A-5 is a week old, A-6 was never budgeted, A-7 is another role's")
	assert.Equal(t, 2, lapsed, "A-3 at the shelf, A-4 past its until")

	asked, lapsed = Spent(all, "planner", now, base)
	assert.Equal(t, 1, asked)
	assert.Zero(t, lapsed)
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
