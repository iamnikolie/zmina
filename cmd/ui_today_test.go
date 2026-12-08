package cmd

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestOutputsOfReadsWhatAHandoffNames(t *testing.T) {
	out := outputsOf("MR !174 on branch zmina/t-1 (3da8251, 28930f5); see https://example.com/docs/x and ~/notes/plan.md; PR #12")

	assert.Equal(t, []uiOut{
		{"mr", "!174"}, {"mr", "#12"}, {"link", "https://example.com/docs/x"}, {"branch", "zmina/t-1"},
		{"file", "plan.md"}, {"commit", "3da8251"}, {"commit", "28930f5"},
	}, out)
	assert.Empty(t, outputsOf("nothing new, all done"))
}

func TestProjectOfADoneTask(t *testing.T) {
	assert.Equal(t, "web", projectOfDone(uiDone{Project: "web", Title: "x: y"}))
	assert.Equal(t, "shop", projectOfDone(uiDone{Title: "shop: security fixes"}))
	assert.Equal(t, "notes", projectOfDone(uiDone{Title: "review: notes: security fixes"}))
	assert.Equal(t, "billing", projectOfDone(uiDone{Title: "Review of T-12: billing: security fixes"}))
	assert.Empty(t, projectOfDone(uiDone{Title: "Quick re-check of the whole thing"}))
}

func TestTheDaysMapJoinsRolesProjectsAndOutputs(t *testing.T) {
	now := time.Date(2026, 12, 8, 18, 0, 0, 0, time.UTC)
	s := uiSnapshot{Now: now, Crews: []uiCrewView{{Key: "home", Name: "home", Roles: []uiRole{{Role: "designer", State: "up", Status: "busy"}},
		Done: []uiDone{
			{ID: "T-1", Title: "shop: fixes", Role: "dev", At: now.Add(-3 * time.Hour), Did: "fixed the login", Out: []uiOut{{"mr", "!1"}}},
			{ID: "T-2", Title: "review: shop: fixes", Role: "reviewer", At: now.Add(-2 * time.Hour), Did: "ship", Review: true},
			{ID: "T-3", Title: "billing: fixes", Role: "dev#2", At: now.Add(-time.Hour), Out: []uiOut{{"commit", "abc1234"}}},
		}}}}

	day := todayOf(s, nil, "")

	assert.Len(t, day.Projects, 2)
	w := day.Projects[0]
	assert.Equal(t, "shop", w.Name)
	assert.Equal(t, 2, w.Done)
	assert.Equal(t, []string{"home/dev", "home/reviewer"}, w.Marks)
	assert.Equal(t, "dev", w.Last.Role, "a review does not hide the step it checked")
	assert.Equal(t, "fixed the login", w.Last.Text)
	assert.Equal(t, now.Add(-2*time.Hour), w.At)
	assert.Equal(t, []uiOut{{"mr", "!1"}}, w.Out)

	var keys []string
	for _, r := range day.Roles {
		keys = append(keys, r.Key)
	}

	assert.Equal(t, []string{"home/dev", "home/reviewer", "home/designer"}, keys, "busiest first; a role at work now in no project too")
}
