package work

import (
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/stretchr/testify/require"
)

func TestStallDistinguishesParkedStepsFromMixedWaits(t *testing.T) {
	w := Work{ID: "W-1", State: Going, Created: t0}
	parked := step("T-1", "dev", task.Parked, t0)
	deferred := Derive(w, []task.Task{parked}, nil, t0)
	require.Empty(t, StuckKey(w, deferred))
	require.Empty(t, StuckKey(w, Derive(w, nil, []Status{deferred, deferred}, t0)))
	live := step("T-2", "dev", task.Waiting, t0)
	live.On = "later"
	waiting := Derive(w, []task.Task{live}, nil, t0)
	for _, st := range []Status{waiting, Derive(w, nil, []Status{deferred, waiting}, t0), Derive(w, []task.Task{live, parked}, nil, t0)} {
		require.NotEmpty(t, StuckKey(w, st))
	}
	w.Wait = &Wait{On: OnOutside, Until: t0.Add(time.Hour)}
	st := Derive(w, []task.Task{parked}, nil, t0)
	require.False(t, st.ParkedOnly)
	require.Equal(t, OnOutside, st.WaitsOn)
}

func TestDeliveryProofUsesCurrentAuthorOnly(t *testing.T) {
	author := task.Task{ID: "T-1", State: task.Done, Closed: &task.Closure{Gen: 2}, Result: &record.Ref{Task: "T-1", Revision: "abc", Gen: 1}}
	require.Empty(t, ResultRevision(author))
	author.Result.Gen = 2
	require.Equal(t, "abc", ResultRevision(author))
	author.Verify = &task.Verify{}
	require.Empty(t, Proof([]task.Task{author}))
}

func TestCheckDependencyUsesLocalNames(t *testing.T) {
	b := Book{Node: "alpha", Crew: "acme", Works: []Work{
		{ID: "W-1", State: Waiting, Wait: &Wait{On: OnWork, What: "alpha/acme/w-2"}},
		{ID: "W-2", State: Waiting, Wait: &Wait{On: OnWork, What: "acme/3"}},
		{ID: "W-3", State: Going},
	}}
	require.ErrorContains(t, b.CheckDependency("W-3", "W-1"), "W-3 -> W-1 -> W-2 -> W-3")
	b.Works[1].Wait.What = "beta/acme/W-3"
	require.NoError(t, b.CheckDependency("W-3", "W-1"))
}
