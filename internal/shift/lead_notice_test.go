package shift

import (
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
