package spending

import (
	"bytes"
	"testing"

	"github.com/iamnikolie/zmina/internal/review"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/usage"
	"github.com/stretchr/testify/assert"
)

// zmina usage says how many planted defects were caught, by seat and by model, and counts an unread one apart.
func TestUsageSaysThePlantScores(t *testing.T) {
	var out bytes.Buffer

	printPlants(&out, []usage.Plant{
		{Crew: "acme", Seat: "reviewer", Model: "gpt-6", Outcome: review.PlantCaught},
		{Crew: "acme", Seat: "reviewer", Model: "gpt-6", Outcome: review.PlantMissed},
		{Crew: "acme", Seat: "dev2", Model: "opus", Outcome: review.PlantCaught},
		{Crew: "acme", Seat: "dev2", Model: "opus", Outcome: review.PlantUnread},
	}, false)
	assert.Equal(t, "\nPlanted defects: 2 caught of 3 (66%), 1 unread (the findings did not split); by seat: dev2 1/1 (1 unread), "+
		"reviewer 1/2; by model: gpt-6 1/2, opus 1/1 (1 unread).\n", out.String())

	out.Reset()
	printPlants(&out, nil, false)
	assert.Empty(t, out.String(), "nothing planted, nothing said")

}

// usage says the findings held back over the window, by verdict and by reviewer, and the rejects that went unverified.
func TestUsageSaysTheFindingsHeldBack(t *testing.T) {
	var out bytes.Buffer

	printFindings(&out, []usage.Review{
		{Crew: "acme", Reviewer: "reviewer", Outcome: task.VerifyReopen, Findings: 3, Sent: 1, Held: map[string]int{"cosmetic": 1, "fixed": 1}},
		{Crew: "acme", Reviewer: "reviewer", Outcome: task.VerifyPass, Findings: 2, Held: map[string]int{"unconfirmed": 2}},
		{Crew: "acme", Reviewer: "dev2", Outcome: task.VerifyReopen, Findings: 3, Sent: 3},
		{Crew: "acme", Reviewer: "dev2", Outcome: task.VerifyUnverified, Findings: 0},
	}, false)
	assert.Equal(t, "\nReview findings: 8 in 3 verified rejects, 4 held back (50%): unconfirmed 2, cosmetic 1, fixed 1; "+
		"unverified 1 reject (0 findings sent as written); held back by reviewer: dev2 0/3, reviewer 4/5.\n", out.String())

	out.Reset()
	printFindings(&out, nil, false)
	assert.Empty(t, out.String(), "nothing verified, nothing said")

}
