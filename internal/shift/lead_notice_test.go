package shift

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/task"
)

// leadYAML is a crew where researcher (with two instances) works under research-lead.
const leadYAML = `namespace: /ns
claude: claude
roles:
  dispatcher:
    boot: read d and boot
  research-lead:
  researcher:
    lead: research-lead
    instances: 2
  ops:
`

// A worker's result reaches its lead, once, and not the dispatcher; an ordinary role's result still goes
// to the dispatcher.
func TestAWorkersResultGoesToItsLead(t *testing.T) {
	f := fixtureWith(t, leadYAML)
	f.tk.list = append(f.tk.list, task.Task{ID: "T-1", Role: "researcher#2", State: task.Open, By: "research-lead",
		Created: f.now.Add(-time.Hour)}, task.Task{ID: "T-2", Role: "ops", State: task.Open, Created: f.now.Add(-time.Hour)})

	saveResult(t, f, "researcher#2", "T-1")
	f.s.NotifyRecords()
	f.s.NotifyRecords()

	inbox := f.s.State.Role("research-lead").Inbox
	require.Len(t, inbox, 1, "once")
	assert.Contains(t, inbox[0], "[zmina] researcher#2: T-1 result ready")
	assert.Contains(t, inbox[0], "Recorded (zmina task result T-1 --revision ")
	assert.Empty(t, f.s.State.Signals, "not the dispatcher")

	saveResult(t, f, "ops", "T-2")
	f.s.NotifyRecords()
	require.Len(t, f.s.State.Signals, 1)
	assert.Contains(t, f.s.State.Signals[0], "ops: T-2 result ready")
}

// One lead's full queue holds back only the results that go to it: an ordinary role's result still reaches the dispatcher, the
// dispatcher is told once that the lead's queue refused, and the held result goes to the lead once its queue has room.
func TestAFullLeadQueueHoldsOnlyItsOwnResults(t *testing.T) {
	f := fixtureWith(t, leadYAML)
	f.tk.list = append(f.tk.list, task.Task{ID: "T-1", Role: "researcher", State: task.Open, By: "research-lead",
		Created: f.now.Add(-time.Hour)}, task.Task{ID: "T-2", Role: "ops", State: task.Open, Created: f.now.Add(-time.Hour)})

	lead := f.s.State.Role("research-lead")
	for range inboxMax {
		lead.Inbox = append(lead.Inbox, "[zmina] waiting")
	}

	saveResult(t, f, "researcher", "T-1")
	saveResult(t, f, "ops", "T-2")
	f.s.NotifyRecords()
	f.s.NotifyRecords()

	signals := strings.Join(f.s.State.Signals, "\n")
	assert.Contains(t, signals, "ops: T-2 result ready", "the dispatcher's result is not held behind the lead's")
	assert.Equal(t, 1, strings.Count(signals, "research-lead's queue did not take the line of T-1's result"), "told once")
	assert.Len(t, f.s.State.Role("research-lead").Inbox, inboxMax, "nothing more on the full queue")

	lead = f.s.State.Role("research-lead")
	lead.Inbox = lead.Inbox[:0]
	f.s.NotifyRecords()

	inbox := f.s.State.Role("research-lead").Inbox
	require.Len(t, inbox, 1, "the held result goes once there is room")
	assert.Contains(t, inbox[0], "[zmina] researcher: T-1 result ready")
	assert.Equal(t, 1, strings.Count(strings.Join(f.s.State.Signals, "\n"), "T-2 result ready"), "the other result is not told again")
}

// A worker's task its lead closed is told to no one; one another role closed is told to the lead, not the dispatcher.
func TestAWorkersClosureGoesToItsLead(t *testing.T) {
	f := fixtureWith(t, leadYAML)
	for id, by := range map[string]string{"T-1": "research-lead", "T-2": "researcher"} {
		f.tk.list = append(f.tk.list, task.Task{ID: id, Role: "researcher", State: task.Done, Created: f.now.Add(-time.Hour),
			Closed: &task.Closure{By: by, At: *f.now, State: task.Done, Note: "the table is in"}})
	}

	f.s.NotifyClosed()
	f.s.NotifyClosed()

	assert.Empty(t, f.s.State.Signals)

	inbox := f.s.State.Role("research-lead").Inbox
	require.Len(t, inbox, 1)
	assert.Contains(t, inbox[0], "[zmina] researcher: T-2 done: the table is in (zmina task show T-2)")
}

// A worker's health notes of a beat go to its lead; an ordinary role's stay the dispatcher's.
func TestAWorkersHealthNotesGoToItsLead(t *testing.T) {
	f := fixtureWith(t, leadYAML)
	notes := []string{"zmina: earlier", "researcher#2: busy for 40 min on T-1"}

	kept, moved := f.s.notesToLead("researcher#2", notes, 1)
	assert.Equal(t, []string{"zmina: earlier"}, kept)
	assert.Equal(t, []string{"researcher#2: busy for 40 min on T-1"}, moved)
	assert.Equal(t, []string{"[zmina] researcher#2: busy for 40 min on T-1"}, f.s.State.Role("research-lead").Inbox)

	kept, moved = f.s.notesToLead("ops", []string{"ops: busy for 40 min"}, 0)
	assert.Equal(t, []string{"ops: busy for 40 min"}, kept)
	assert.Empty(t, moved)

	assert.Equal(t, "research-lead", f.s.LeadOf("researcher#2"))
	assert.Empty(t, f.s.LeadOf("ops"))
	assert.Empty(t, f.s.LeadOf("research-lead"))
}
