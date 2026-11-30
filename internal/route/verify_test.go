package route

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

var verifyTable = Table{Rules: []Rule{{Kind: Review, First: "reviewer", Again: []string{"reviewer", "checker", "alex", "dev"}}}}

// The verifier is a seat of the review rule of another family than the reviewer's, never the reviewer or the author.
func TestVerifierIsAnotherFamilyThanTheReviewer(t *testing.T) {
	seats := []Seat{codex("reviewer", StateIdle), claude("checker", StateBusy), claude("alex", StateDown), claude("dev", StateIdle)}

	s, same, why, ok := Verifier(verifyTable, env(seats, plans(10, 10)), "dev", "reviewer")
	assert.True(t, ok)
	assert.False(t, same)
	assert.Equal(t, "alex", s.Name, "down before busy; the author, idle, is never it")
	assert.Equal(t, "alex (claude) down, not the reviewer's model family (codex)", why)

	s, _, _, ok = Verifier(verifyTable, env(seats, plans(10, 10)), "dev#2", "reviewer")
	assert.True(t, ok)
	assert.Equal(t, "alex", s.Name, "a copy of the author is the author")
}

// With no seat of another family free to take it, one of the reviewer's family is, and why says so; with none at all, nobody.
func TestVerifierFallsBackToTheReviewersFamily(t *testing.T) {
	seats := []Seat{codex("reviewer", StateIdle), codex("checker", StateBusy), asleep(claude("alex", StateIdle)), claude("dev", StateIdle),
		codex("reviewer#2", StateIdle)}

	s, same, why, ok := Verifier(verifyTable, env(seats, plans(10, 10)), "dev", "reviewer")
	assert.True(t, ok)
	assert.True(t, same, "the reviewer's family: another seat of it, a fresh conversation")
	assert.Equal(t, "checker", s.Name)
	assert.Contains(t, why, "the reviewer's model family")

	away := codex("checker", StateUnavailable)
	away.Away = "box/acme"

	_, _, why, ok = Verifier(verifyTable, env([]Seat{codex("reviewer", StateIdle), away, asleep(claude("alex", StateIdle)), claude("dev", StateIdle)},
		plans(10, 10)), "dev", "reviewer")
	assert.False(t, ok, "a seat placed on another node, an asleep one, the reviewer and the author: nobody")
	assert.Contains(t, why, "names no seat")

	_, _, _, ok = Verifier(Table{Rules: []Rule{{Kind: Pool, Seats: []string{"alex"}}}}, env(seats, plans(10, 10)), "dev", "reviewer")
	assert.False(t, ok, "no review rule")
}
