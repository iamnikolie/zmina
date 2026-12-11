package pass

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/crew"
)

// A batch's [zmina] line is read back into its notes: ids, FYI, sources, a url, zmina's marks dropped, and a note's own
// " · " kept inside it.
func TestPartsReadTheShiftsLines(t *testing.T) {
	batch := "[zmina] S-4 dev: idle for 25m, holding T-1 open, waiting on nothing · S-5 (still pending since Mon 1 Jan 10:00) " +
		"zmina: crew file clone has 1 unpushed commit · it waits (repeated 3 times) (zmina S-4 S-5)\n" +
		"[zmina] calls: call with acme ended https://meet.example/r/1\n" +
		"[zmina] FYI zmina: released dev#2 after 30m idle · dev#2: ended (held T-3)\n" +
		"lead asks: who has T-8? (zmina S-9)"

	ps := Parts(batch)
	require.Len(t, ps, 5)

	assert.Equal(t, Part{Raw: ps[0].Raw, ID: "S-4", Source: "dev", Text: "idle for 25m, holding T-1 open, waiting on nothing"}, ps[0])
	assert.Equal(t, "S-5", ps[1].ID)
	assert.Equal(t, "zmina", ps[1].Source)
	assert.Equal(t, "crew file clone has 1 unpushed commit · it waits", ps[1].Text)
	assert.Equal(t, "calls", ps[2].Source)
	assert.Equal(t, "https://meet.example/r/1", ps[2].URL)
	assert.Equal(t, "call with acme ended", ps[2].Text)
	assert.True(t, ps[3].Info)
	assert.Equal(t, "dev#2", ps[4].Source)
	assert.Equal(t, "ended (held T-3)", ps[4].Text)
}

func testRules() Rules {
	return Rules{Roles: []string{"dev", "dispatcher", "lead", "sales"}, Watches: []string{"calls"}, Dispatch: &crew.Dispatch{
		Orders: []crew.Order{
			{ID: "call-summaries", When: crew.OrderWhen{Watch: "calls"},
				Do: crew.OrderDo{Task: "lead", Title: "Summary of {subject}", OncePer: "url"}, Why: "owner, 30 Nov"},
			{ID: "nudge", When: crew.OrderWhen{Notice: "idle-holding", Role: "dev*"},
				Do: crew.OrderDo{Tell: "{role}, you hold {task}: go on, or say what you wait for"}},
			{ID: "housekeeping", When: crew.OrderWhen{From: "zmina", Has: "unpushed"}, Do: crew.OrderDo{None: true}},
		},
		Notes: []string{"Work that fits no seat goes to the owner's list."},
	}}
}

// Each order takes the lines it names, and only those: a family takes its copies, a notice is never a role's own line.
func TestOrdersTakeTheirLines(t *testing.T) {
	r := testRules()
	parts := Parts("[zmina] S-1 dev#2: idle for 25m, holding T-4 open, waiting on nothing · S-2 dev: idle for 5m · " +
		"S-3 zmina: crew file clone has 1 unpushed commit · S-4 zmina: T-2 waits on nothing now (zmina S-1 S-2 S-3 S-4)\n" +
		"[zmina] calls: call with acme ended https://meet.example/r/1")

	taken, rest := r.Orders(parts, Onces{}, now0)
	require.Len(t, taken, 3)
	require.Len(t, rest, 2)

	assert.Equal(t, "nudge", taken[0].Order.ID)
	assert.Equal(t, Action{Op: OpTell, Role: "dev#2", Text: "dev#2, you hold T-4: go on, or say what you wait for", Why: "order nudge"}, taken[0].Action)
	assert.Equal(t, "housekeeping", taken[1].Order.ID)
	assert.False(t, taken[1].Step)
	assert.Equal(t, Action{Op: OpTask, Role: "lead", Title: "Summary of call with acme ended",
		Text: "call with acme ended https://meet.example/r/1", Why: "order call-summaries (owner, 30 Nov)"}, taken[2].Action)

	assert.Equal(t, "dev", rest[0].Source, "idle without a task is no order's")
	assert.Equal(t, "[zmina] S-2 dev: idle for 5m · S-4 zmina: T-2 waits on nothing now",
		remaining("[zmina] whatever (zmina S-1)\nlead: hi", rest)[len("lead: hi\n"):])
}

// once_per keeps an order to one step for the same url.
func TestOrdersOncePer(t *testing.T) {
	r := testRules()
	parts := Parts("[zmina] calls: call with acme ended https://meet.example/r/1")

	taken, _ := r.Orders(parts, Onces{"call-summaries\x00https://meet.example/r/1": now0}, now0)
	require.Len(t, taken, 1)
	assert.True(t, taken[0].Again)
	assert.False(t, taken[0].Step)
}

// Handle applies the orders in code, acks the watch's note, gives the model only the rest with the crew's notes and
// orders, and logs each step with who decided it.
func TestHandleAppliesOrdersBeforeTheModel(t *testing.T) {
	z := &fakeZmina{}
	o, prompt := options(t, z, Answer{Summary: "x", Actions: []Action{{Op: OpNone, Why: "nothing"}}}, 0.01, nil)
	o.Rules = testRules

	var logged []string
	o.Log = func(event, detail string) { logged = append(logged, event+" "+detail) }

	res := Handle(context.Background(), o, "[zmina] S-1 dev: idle for 25m, holding T-1 open, waiting on nothing · "+
		"S-2 lead: what is T-1 waiting on? (zmina S-1 S-2)\n[zmina] calls: call with acme ended https://meet.example/r/1")
	require.NoError(t, res.Err)

	assert.Len(t, z.called("send", "dev", "--when-idle"), 1)
	assert.Len(t, z.called("task", "new", "lead"), 1)
	assert.Len(t, z.called("watch", "ack", "calls", "https://meet.example/r/1"), 1)
	assert.Len(t, z.called("ack", "S-1", "S-2"), 1)

	assert.Contains(t, *prompt, "S-2 lead: what is T-1 waiting on?")
	assert.NotContains(t, *prompt, "holding T-1 open", "a line an order took is not the model's")
	assert.Contains(t, *prompt, "Work that fits no seat goes to the owner's list.")
	assert.Contains(t, *prompt, "call-summaries: a note of watch calls → file a task for lead, once per url")

	assert.Contains(t, strings.Join(logged, "\n"), "pass-step order nudge: tell dev")

	// The same call again is not filed twice.
	z2 := &fakeZmina{}
	o.Zmina = z2.run
	Handle(context.Background(), o, "[zmina] calls: call with acme ended https://meet.example/r/1")
	assert.Empty(t, z2.called("task", "new"))
}

// A batch the orders take whole needs no run.
func TestHandleNoRunWhenOrdersTakeAll(t *testing.T) {
	z := &fakeZmina{}
	o, _ := options(t, z, Answer{}, 0.01, nil)
	o.Rules = testRules

	ran := false
	o.Seat = func(context.Context, string, string, float64, any) (float64, error) { ran = true; return 0, nil }

	res := Handle(context.Background(), o, "[zmina] S-3 zmina: crew file clone has 1 unpushed commit (zmina S-3)")
	require.NoError(t, res.Err)
	assert.False(t, ran)
	assert.Equal(t, []string{"order housekeeping: seen, nothing to do"}, res.Done)
	assert.Len(t, z.called("ack", "S-3"), 1)
}

// A task the dispatcher itself holds is handed on without the ladder.
func TestReassignFromTheDispatcher(t *testing.T) {
	z := &fakeZmina{}
	o, _ := options(t, z, Answer{Summary: "x", Actions: []Action{
		{Op: OpReassign, Task: "T-1", Subject: "dispatcher", Role: "dev", Why: "routed to me"}}}, 0.01, nil)

	res := Handle(context.Background(), o, "[zmina] S-1 zmina: T-1 was routed to dispatcher (zmina S-1)")
	require.NoError(t, res.Err)
	assert.Empty(t, res.Refused)
	assert.Len(t, z.called("task", "set", "T-1", "--role", "dev"), 1)
}
