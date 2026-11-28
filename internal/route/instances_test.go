package route

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// inst is a seat of the role dev, which the crew file gives instances: n.
func inst(s Seat, n int) Seat {
	s.Instances = n

	return s
}

// devPool is a table whose pool is the one role dev, with instances.
var devPool = Table{Rules: []Rule{{Kind: Continuation, FreshOver: 80}, {Kind: Pool, Seats: []string{"dev"}}}}

func TestAnInstanceIsChosenPerTask(t *testing.T) {
	base := []Seat{claude("dispatcher", StateIdle)}

	cases := []struct {
		name   string
		seats  []Seat
		in     Input
		to     string
		action Action
		why    string
		full   bool
	}{
		{name: "the role itself when it is down", seats: with(base, inst(claude("dev", StateDown), 3)),
			to: "dev", action: ActionUpTask, why: "dev is down: a free instance of dev"},
		{name: "a free idle one is reused before a down one is started",
			seats: with(base, inst(claude("dev", StateDown), 3), inst(claude("dev#2", StateIdle), 3)),
			to:    "dev#2", action: ActionTask, why: "dev#2 is idle: a free instance of dev"},
		{name: "a new one when every one is busy, up to the key",
			seats: with(base, inst(claude("dev", StateBusy, "T-1"), 3), inst(claude("dev#2", StateBusy, "T-2"), 3)),
			to:    "dev#3", action: ActionCopy, why: "no instance of dev is free: a new one, dev#3 (3 of 3)"},
		{name: "the lowest number not taken", seats: with(base, inst(claude("dev", StateBusy, "T-1"), 4), inst(claude("dev#3", StateBusy, "T-3"), 4)),
			to: "dev#2", action: ActionCopy},
		{name: "all busy: it queues at the least loaded",
			seats: with(base, inst(claude("dev", StateBusy, "T-1", "T-4"), 3), inst(claude("dev#2", StateBusy, "T-2"), 3),
				inst(claude("dev#3", StateBusy, "T-3", "T-5"), 3)),
			to: "dev#2", action: ActionTask, why: "all 3 instances of dev are taken: it queues at the least loaded, dev#2 (busy on T-2)", full: true},
		{name: "one done with its task is not free: work queues at it for its fresh session",
			seats: with(base, inst(claude("dev", StateBusy, "T-1"), 2), inst(Seat{Name: "dev#2", Runtime: "claude", State: StateBusy,
				Note: "done with T-2: goes down for a fresh instance", Done: "T-2"}, 2)),
			to: "dev#2", action: ActionTask, full: true},
		{name: "a broken role stands aside for an instance that can work",
			seats: with(base, inst(Seat{Name: "dev", Runtime: "claude", State: StateUnavailable, Note: "broken"}, 3),
				inst(claude("dev#2", StateIdle), 3)),
			to: "dev#2", action: ActionTask, why: "dev#2 is idle: a free instance of dev"},
		{name: "a continuation of a busy instance goes to a free one",
			seats: with(base, inst(claude("dev", StateIdle), 3), inst(claude("dev#2", StateBusy, "T-9"), 3)),
			in:    Input{After: &Task{ID: "T-2", Seat: "dev#2"}}, to: "dev", action: ActionTask, why: "goes on from T-2, done by dev#2"},
		{name: "a continuation of an instance that is gone goes to a free one",
			seats: with(base, inst(claude("dev", StateBusy, "T-1"), 3)),
			in:    Input{After: &Task{ID: "T-2", Seat: "dev#3"}}, to: "dev#2", action: ActionCopy},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := Decide(devPool, c.in, env(c.seats, plans(41, 50)))

			assert.Equal(t, c.to, d.To, d.Why)
			assert.Equal(t, c.action, d.Action)
			assert.Contains(t, d.Why, c.why)
			assert.Equal(t, c.full, d.Full)

			// The hand naming the role gets the same instance as the routes do.
			if c.in.After == nil {
				to, act, _, full := Instance("dev", env(c.seats, plans(41, 50)))
				assert.Equal(t, c.to, to)
				assert.Equal(t, c.action, act)
				assert.Equal(t, c.full, full)
			}
		})
	}
}

func TestARoleWithoutInstancesKeepsItsCopiesAndThePool(t *testing.T) {
	seats := with(crewSeats(), claude("dev", StateBusy, "T-12"))
	in := Input{After: &Task{ID: "T-12", Seat: "dev"}}

	d := Decide(table, in, env(seats, plans(41, 50)))

	assert.Equal(t, "dev#2", d.To, "a busy role without the key gives way to a new copy, as before")
	assert.Equal(t, ActionCopy, d.Action)
	assert.False(t, d.Full)

	tb := table
	tb.Busy = PoolOnly
	d = Decide(tb, in, env(seats, plans(41, 50)))

	assert.Equal(t, "dev2", d.To, "the pool policy is unchanged")
	assert.False(t, d.Full)
}

func TestAReopenedTaskResumesInAnInstanceThatIsNotIdle(t *testing.T) {
	base := []Seat{claude("dispatcher", StateIdle)}

	seats := with(base, inst(claude("dev", StateBusy, "T-1"), 3), inst(claude("dev#2", StateIdle), 3))
	to, act, _, full := InstanceToResume("dev", env(seats, plans(41, 50)))
	assert.Equal(t, "dev#3", to, "an idle one's conversation is another's: a new one resumes the task")
	assert.Equal(t, ActionCopy, act)
	assert.False(t, full)

	seats = with(base, inst(claude("dev", StateDown), 2), inst(claude("dev#2", StateIdle), 2))
	to, act, _, _ = InstanceToResume("dev", env(seats, plans(41, 50)))
	assert.Equal(t, "dev", to, "one that is down starts on it")
	assert.Equal(t, ActionUpTask, act)

	seats = with(base, inst(claude("dev", StateBusy, "T-1"), 2), inst(claude("dev#2", StateIdle), 2))
	to, _, _, full = InstanceToResume("dev", env(seats, plans(41, 50)))
	assert.Equal(t, "dev", to, "with none down nor new it queues at the least loaded busy one")
	assert.True(t, full)
}
