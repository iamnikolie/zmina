package cmd

import (
	"io"
	"os"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/cockpit"
	"github.com/iamnikolie/zmina/internal/cli/ops/worklist"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// farWorks is a node with the crews default and ops, and n works in ops (W-1 … W-n), all going.
func farWorks(t *testing.T, n int) (ops string, svc *mesh.TerminalServices) {
	t.Helper()

	_, ops = peerCrews(t)

	for range n {
		_, _, err := zm(t, ops, "work", "new", "--title", "Invoices go out on time", "--why", "alex asked", "--done-when", "d")
		require.NoError(t, err)
	}

	return ops, cockpit.Services(&cli.App{Out: io.Discard, Err: io.Discard})
}

func farCall(id, action string) mesh.WorkCall {
	return mesh.WorkCall{Crew: "ops", ID: id, Action: action, Session: "seat ui", From: "acme-mac"}
}

// Done, drop and reopen from another node: the closure says who and from where, with the yes a role wrote on, and the crew's log
// says it in the work event, as the local verbs' events read.
func TestWorkActServeDoneDropReopen(t *testing.T) {
	ops, svc := farWorks(t, 2)

	call := farCall("W-1", mesh.WorkDone)
	call.Note = "shipped"

	res, err := svc.WorkAct(call)
	require.NoError(t, err)
	assert.Equal(t, mesh.WorkActResult{State: "done", Title: "Invoices go out on time",
		Line: "W-1 done, by the owner from acme-mac (seat ui), note: shipped"}, res)

	w := getWork(t, ops, "W-1")
	assert.Equal(t, work.Done, w.State)
	require.NotNil(t, w.Closed)
	assert.Equal(t, "owner via acme-mac (seat ui)", w.Closed.By)
	assert.Equal(t, "acme-mac", w.Closed.From)
	assert.Equal(t, "shipped", w.Closed.Note)
	assert.Empty(t, w.Closed.Yes)

	call = farCall("W-2", mesh.WorkDrop)
	call.Session, call.Yes, call.Answer = "role dispatcher of crew default", "A-12", "drop it"

	res, err = svc.WorkAct(call)
	require.NoError(t, err)
	assert.Equal(t, "dropped", res.State)
	assert.False(t, res.Already)

	w = getWork(t, ops, "W-2")
	assert.Equal(t, work.Dropped, w.State)
	assert.Equal(t, "owner via acme-mac (dispatcher of crew default, on A-12)", w.Closed.By)
	assert.Equal(t, "A-12", w.Closed.Yes)
	assert.Equal(t, "drop it", w.Closed.Answer)

	call = farCall("W-2", mesh.WorkReopen)
	call.Session = "terminal"

	res, err = svc.WorkAct(call)
	require.NoError(t, err)
	assert.Equal(t, "going", res.State)

	w = getWork(t, ops, "W-2")
	assert.Equal(t, work.Going, w.State)
	assert.Nil(t, w.Closed, "a reopen clears the closure, as the local verb does")

	out, _, err := zm(t, ops, "log")
	require.NoError(t, err)
	// The log shows each as: work W-n, who ran it (the owner via that node), and the event's words.
	assert.Contains(t, out, "work W-1  by owner via acme-mac  done, by the owner from acme-mac (seat ui), note: shipped")
	assert.Contains(t, out, `work W-2  by owner via acme-mac  dropped, by the owner from acme-mac (dispatcher of crew default, on A-12: "drop it")`)
	assert.Contains(t, out, "work W-2  by owner via acme-mac  reopened, by the owner from acme-mac (terminal)")

	out, _, err = zm(t, ops, "work", "show", "W-1")
	require.NoError(t, err)
	assert.Contains(t, out, "done")
}

// The same verb on a work already in that state is a no-op: the receipt says so and nothing is written, so a retry is safe.
func TestWorkActServeAlreadyIsNoop(t *testing.T) {
	ops, svc := farWorks(t, 1)

	_, err := svc.WorkAct(farCall("W-1", mesh.WorkDone))
	require.NoError(t, err)

	closed := getWork(t, ops, "W-1").Closed

	again := farCall("W-1", mesh.WorkDone)
	again.Session = "terminal"

	res, err := svc.WorkAct(again)
	require.NoError(t, err)
	assert.Equal(t, mesh.WorkActResult{State: "done", Already: true, Title: "Invoices go out on time", Line: "W-1 done already"}, res)
	assert.Equal(t, closed, getWork(t, ops, "W-1").Closed, "the first close stands")

	_, err = svc.WorkAct(farCall("W-1", mesh.WorkReopen))
	require.NoError(t, err)

	res, err = svc.WorkAct(farCall("W-1", mesh.WorkReopen))
	require.NoError(t, err)
	assert.True(t, res.Already)
	assert.Equal(t, "going", res.State)
	assert.Equal(t, "W-1 is going already", res.Line)
}

// Done on a dropped work, and drop on a done one, are refused: it is reopened first, as the local verbs say.
func TestWorkActServeClosedNeedsReopen(t *testing.T) {
	ops, svc := farWorks(t, 2)

	_, err := svc.WorkAct(farCall("W-1", mesh.WorkDrop))
	require.NoError(t, err)

	_, err = svc.WorkAct(farCall("W-1", mesh.WorkDone))
	require.EqualError(t, err, "W-1 is dropped: reopen it first")
	assert.Equal(t, work.Dropped, getWork(t, ops, "W-1").State)

	_, err = svc.WorkAct(farCall("W-2", mesh.WorkDone))
	require.NoError(t, err)

	_, err = svc.WorkAct(farCall("W-2", mesh.WorkDrop))
	require.EqualError(t, err, "W-2 is done: reopen it first")
	assert.Equal(t, work.Done, getWork(t, ops, "W-2").State)
}

func TestWorkActServeUnknownCrewOrWork(t *testing.T) {
	_, svc := farWorks(t, 1)

	call := farCall("W-1", mesh.WorkDone)
	call.Crew = "lab"

	_, err := svc.WorkAct(call)
	require.EqualError(t, err, `no crew "lab" on this node (crews: default, ops)`)

	_, err = svc.WorkAct(farCall("W-9", mesh.WorkDone))
	require.EqualError(t, err, "no work W-9 in crew ops")

	// A call the mesh would have refused is refused here too: the service is no way around the checks.
	call = farCall("W-1", mesh.WorkDone)
	call.Crew = "../ops"

	_, err = svc.WorkAct(call)
	require.ErrorContains(t, err, "crew is not what it claims to be")
}

// A refusal, for each cause, leaves every file of the node as it was: the checks come before the one write.
func TestWorkActServeRefusalWritesNothing(t *testing.T) {
	ops, svc := farWorks(t, 2)

	_, err := svc.WorkAct(farCall("W-2", mesh.WorkDrop))
	require.NoError(t, err)

	home := os.Getenv("HOME")

	// A first refusal, then the tree: a lock file the shift takes is no write of the work.
	_, err = svc.WorkAct(farCall("W-2", mesh.WorkDone))
	require.Error(t, err)

	before := treeOf(t, home, "")

	lab := farCall("W-1", mesh.WorkDone)
	lab.Crew = "lab"
	bad := farCall("W-1", "set")

	for _, call := range []mesh.WorkCall{farCall("W-2", mesh.WorkDone), lab, farCall("W-9", mesh.WorkDrop), bad} {
		_, err := svc.WorkAct(call)
		require.Error(t, err)
	}

	assert.Equal(t, before, treeOf(t, home, ""))
	assert.Equal(t, work.Going, getWork(t, ops, "W-1").State)
}

// A reopen from another node is the local reopen: the branches the first close as done looked at are forgotten, so a second
// close as done has them looked at again.
func TestWorkActServeReopenForgetsTheTrees(t *testing.T) {
	ops, svc := farWorks(t, 1)

	_, err := svc.WorkAct(farCall("W-1", mesh.WorkDone))
	require.NoError(t, err)

	// The close's look at its branches: one kept.
	c, err := crew.Load(ops)
	require.NoError(t, err)

	w := getWork(t, ops, "W-1")
	w.Trees = []work.Tree{{Task: "T-1", Repo: "/r", Branch: "next", State: "kept", Why: "not landed"}}
	w.TreesAt = time.Now()
	require.NoError(t, worklist.WorkStore(c).Put(w))
	require.False(t, work.TreesDue(getWork(t, ops, "W-1"), time.Now()), "looked at just now")

	_, err = svc.WorkAct(farCall("W-1", mesh.WorkReopen))
	require.NoError(t, err)

	w = getWork(t, ops, "W-1")
	assert.Empty(t, w.Trees)
	assert.True(t, w.TreesAt.IsZero())

	_, err = svc.WorkAct(farCall("W-1", mesh.WorkDone))
	require.NoError(t, err)
	assert.True(t, work.TreesDue(getWork(t, ops, "W-1"), time.Now()), "the second close as done looks at its branches again")
}
