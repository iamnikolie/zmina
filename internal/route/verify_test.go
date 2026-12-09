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

// The triangle: with three families, the verifier is of the one neither the reviewer nor the author runs, before one of the
// author's family; with none of it free, the author's family, then the reviewer's, as with two.
func TestVerifierTriangle(t *testing.T) {
	tri := Table{Rules: []Rule{{Kind: Review, First: "reviewer", Again: []string{"reviewer", "checker", "gem", "agy-claude", "dev"}}}}
	seats := []Seat{codex("reviewer", StateIdle), claude("checker", StateIdle), gemini("gem", StateDown), agyClaude("agy-claude", StateIdle),
		claude("dev", StateIdle)}
	l := agy(plans(10, 10), 10, 10)

	// claude's work reviewed by codex: gemini verifies, down before an idle claude seat.
	s, same, why, ok := Verifier(tri, env(seats, l), "dev", "reviewer")
	assert.True(t, ok)
	assert.False(t, same)
	assert.Equal(t, "gem", s.Name)
	assert.Equal(t, "gem (gemini) down, neither the reviewer's model family (codex) nor the author's (claude)", why)

	// gemini busy: it is still the one, as a busy seat of another family comes before the reviewer's own.
	s, _, _, ok = Verifier(tri, env(with(seats, gemini("gem", StateBusy, "T-9")), l), "dev", "reviewer")
	assert.True(t, ok)
	assert.Equal(t, "gem", s.Name, "a busy seat of the third family still comes before the author's family")

	// gemini asleep: the author's family, a seat that is not the author.
	s, _, why, ok = Verifier(tri, env(with(seats, asleep(gemini("gem", StateIdle))), l), "dev", "reviewer")
	assert.True(t, ok)
	assert.Equal(t, "checker", s.Name)
	assert.Equal(t, "checker (claude) idle, not the reviewer's model family (codex)", why)

	// gemini's work reviewed by claude: codex verifies.
	s, _, why, ok = Verifier(tri, env(seats, l), "gem", "checker")
	assert.True(t, ok)
	assert.Equal(t, "reviewer", s.Name)
	assert.Equal(t, "reviewer (codex) idle, neither the reviewer's model family (claude) nor the author's (gemini)", why)

	// codex's work reviewed by gemini: claude verifies, the claude model on agy as any.
	s, _, _, ok = Verifier(Table{Rules: []Rule{{Kind: Review, First: "gem", Again: []string{"agy-claude", "reviewer"}}}}, env(seats, l),
		"reviewer", "gem")
	assert.True(t, ok)
	assert.Equal(t, "agy-claude", s.Name)

	// A same-family review (claude by claude) has no third family: another family than the reviewer's first, as before.
	s, same, why, ok = Verifier(tri, env(seats, l), "dev", "checker")
	assert.True(t, ok)
	assert.False(t, same)
	assert.Equal(t, "reviewer", s.Name)
	assert.Equal(t, "reviewer (codex) idle, not the reviewer's model family (claude)", why)
}
