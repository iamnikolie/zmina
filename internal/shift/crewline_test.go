package shift

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestCrewLineStages: a line from a role on another node is queued, then submitted once it went to its role, and
// read only on the role's own ack: the owner's ack on its behalf records no read.
func TestCrewLineStages(t *testing.T) {
	f, _ := nativeFixture(t, crewYAML)
	upNative(t, f, "designer")
	upNative(t, f, "dispatcher")

	queue := func(marker string) string {
		id, err := f.s.QueueTrackedFrom("designer", "from dev@alpha: q", Facts{From: "dev@alpha"})
		require.NoError(t, err)
		require.NotEmpty(t, id)
		f.s.BindMessage(marker, id)
		f.s.MessageStage(marker, "queued")

		return id
	}

	first := queue(CrewPrefix + "alpha-1")
	assert.Contains(t, f.s.State.MessageStages[CrewPrefix+"alpha-1"], "queued")
	assert.NotContains(t, f.s.State.MessageStages[CrewPrefix+"alpha-1"], "submitted", "still queued")

	f.s.DeliverTo("designer")
	assert.Contains(t, f.s.State.MessageStages[CrewPrefix+"alpha-1"], "submitted", "it went to its role")

	acked, _ := f.s.AckLines([]string{first}, false, "designer", "hand")
	assert.Equal(t, []string{first}, acked)
	assert.NotContains(t, f.s.State.MessageStages[CrewPrefix+"alpha-1"], "read", "the owner's ack is not the role's read")

	second := queue(CrewPrefix + "alpha-2")
	f.s.DeliverTo("designer")

	acked, _ = f.s.AckLines([]string{second}, false, "designer", "designer")
	assert.Equal(t, []string{second}, acked)
	assert.Contains(t, f.s.State.MessageStages[CrewPrefix+"alpha-2"], "read")
	assert.NotContains(t, f.s.State.MessageStages, TellPrefix+"alpha-2")
}

// TestAcksSaysWhetherALineCarriesAnAckID: a role on its own channel acks; one up from an earlier zmina acks only once
// restarted; a role whose lines are typed never does.
func TestAcksSaysWhetherALineCarriesAnAckID(t *testing.T) {
	f, _ := nativeFixture(t, crewYAML)
	upNative(t, f, "designer")

	now, ever := f.s.Acks("designer")
	assert.True(t, now)
	assert.True(t, ever)

	f.s.State.Role("designer").Inbound = false
	now, ever = f.s.Acks("designer")
	assert.False(t, now, "up from an earlier zmina")
	assert.True(t, ever, "restarted, it acks")

	f.s.Crew.Delivery = "tmux"
	_, ever = f.s.Acks("designer")
	assert.False(t, ever, "its lines are typed")

	now, ever = f.s.Acks("nobody")
	assert.False(t, now || ever)
}
