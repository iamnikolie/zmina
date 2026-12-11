package mesh

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A dispatch body queued twice under one key is one envelope, and its receiver takes it once, as a dispatch from the
// dispatcher to the dispatcher of the same crew.
func TestDispatchQueuedUnderAKeyIsOneEnvelope(t *testing.T) {
	a := newOwner(t, "alpha")
	b := enroll(t, a, "beta")
	takesCrewLines(a)
	box := takesCrewLines(b)

	p := Dispatch{Lines: []string{"[zmina] S-4 dev: idle for 25m"}}
	now := time.Now()

	e1, err := a.QueueDispatch("ops", "dispatcher", Address{Node: "beta", Crew: "ops"}, "k1", p, now)
	require.NoError(t, err)
	e2, err := a.QueueDispatch("ops", "dispatcher", Address{Node: "beta", Crew: "ops"}, "k1", p, now.Add(time.Second))
	require.NoError(t, err)

	assert.Equal(t, e1.ID, e2.ID)
	assert.Equal(t, DispatchEnvelopeID("alpha", "ops", "k1"), e1.ID)
	assert.Equal(t, []string{e1.ID}, outboxIDs(t, a))

	require.Empty(t, call(t, a, b, &inbox{}, &inbox{}))

	got := box.list()
	require.Len(t, got, 1)
	assert.Equal(t, KindDispatch, got[0].body.Kind)
	assert.Equal(t, "dispatcher", got[0].body.FromRole)
	assert.Empty(t, outboxIDs(t, a))
}

func TestDispatchValidate(t *testing.T) {
	assert.Error(t, Dispatch{}.Validate(), "nothing in it")
	assert.Error(t, Dispatch{Lines: []string{" "}}.Validate())
	assert.Error(t, Dispatch{Back: &HandBack{ID: "a b"}}.Validate())
	assert.Error(t, Dispatch{Back: &HandBack{ID: "beta-1", Owner: -1}}.Validate())
	assert.NoError(t, Dispatch{Back: &HandBack{ID: "beta-1", Owner: 1}}.Validate())
}
