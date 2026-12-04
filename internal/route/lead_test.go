package route

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// worker is a seat whose role works under lead.
func worker(s Seat, lead string) Seat {
	s.Lead = lead

	return s
}

// A worker seat takes work only from its lead: the pool passes over it for anyone else and says why, a continuation of its
// task is not given to it, a review never goes to it; for its lead (or a copy of the lead) the pool picks it as any seat.
func TestAWorkerTakesWorkOnlyFromItsLead(t *testing.T) {
	pool := Table{Rules: []Rule{{Kind: Continuation, FreshOver: 80}, {Kind: Pool, Seats: []string{"researcher", "dev"}}}}
	seats := []Seat{claude("dispatcher", StateIdle), claude("research-lead", StateIdle), worker(claude("researcher", StateIdle), "research-lead"),
		claude("dev", StateDown)}

	e := env(seats, plans(10, 10))
	e.By = "dispatcher"

	d := Decide(pool, Input{}, e)
	assert.Equal(t, "dev", d.To)
	assert.Contains(t, d.Alternatives, Alternative{To: "researcher", Why: "researcher works under research-lead: only research-lead gives it work"})

	d = Decide(pool, Input{After: &Task{ID: "T-2", Seat: "researcher"}}, e)
	assert.NotEqual(t, "researcher", d.To, "a continuation is not a way past the lead")

	for _, by := range []string{"research-lead", "research-lead#2"} {
		e.By = by
		assert.Equal(t, "researcher", Decide(pool, Input{}, e).To, by)
	}

	// The owner (his hand, his cockpit) files a worker's task as the ledger lets him, so the routes pick it for him too; another
	// role still goes through the lead.
	for _, by := range []string{"hand", "ui"} {
		e.By = by
		assert.Equal(t, "researcher", Decide(pool, Input{}, e).To, by)
	}

	e.By = "dev"
	assert.Equal(t, "dev", Decide(pool, Input{}, e).To)

	// No lead anywhere: the pool picks as before.
	plain := []Seat{claude("dispatcher", StateIdle), claude("researcher", StateIdle), claude("dev", StateDown)}
	assert.Equal(t, "researcher", Decide(pool, Input{}, env(plain, plans(10, 10))).To)
}

func TestAReviewNeverGoesToAWorker(t *testing.T) {
	reviews := Table{Rules: []Rule{{Kind: Review, First: "codex-reviewer", Again: []string{"codex-reviewer", "codex-dev"}}}}
	seats := with(crewSeats(), worker(codex("codex-reviewer", StateIdle), "dev"))

	d := Decide(reviews, Input{Kind: "review", Of: &Task{ID: "T-14", Seat: "dev"}}, env(seats, plans(10, 10)))
	assert.Equal(t, "codex-dev", d.To)

	// Not for the owner either: his exception is the work he files, not a review.
	e := env(seats, plans(10, 10))
	e.By = "hand"
	d = Decide(reviews, Input{Kind: "review", Of: &Task{ID: "T-14", Seat: "dev"}}, e)
	assert.Equal(t, "codex-dev", d.To)
}
