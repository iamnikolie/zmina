package cmd

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/worklist"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// farWorld is the owner's node alpha (this test's HOME, crews default and ops) and box, a node of the same owner in a home of its own
// with the crew ops and the works W-1 and W-2, reached through a helper process that writes each command line it is run with to calls.
type farWorld struct {
	t            *testing.T
	homeA, homeB string
	from         string // alpha's default crew
	ops          string // box's crew ops
	calls        string
}

func newFarWorld(t *testing.T) *farWorld {
	t.Helper()

	w := &farWorld{t: t, homeA: uiHome(t), homeB: t.TempDir()}
	w.from = crewPathOf(t, "default")

	_, _, err := zm(t, w.from, "node", "init", "--name", "alpha", "--owner")
	require.NoError(t, err)

	w.ops = filepath.Join(w.homeB, ".zmina", "ops", "crew.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(w.ops), 0o700))
	require.NoError(t, os.WriteFile(w.ops, []byte("name: acme\nnamespace: "+filepath.Join(w.homeB, "ns")+"\ndir: "+w.homeB+
		"\nroles:\n  dispatcher:\n  dev:\n"), 0o600))

	r, err := mesh.Init(filepath.Join(w.homeB, ".zmina", "mesh"), "box")
	require.NoError(t, err)
	g, err := mesh.SignRequest(filepath.Join(w.homeA, ".zmina", "mesh"), r, time.Now())
	require.NoError(t, err)
	require.NoError(t, mesh.Accept(filepath.Join(w.homeB, ".zmina", "mesh"), g))

	// box's zmina runs in its own home, with nothing of the session that called it.
	w.calls = filepath.Join(t.TempDir(), "calls")
	script := filepath.Join(t.TempDir(), "box-zmina")
	require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\necho \"$*\" >> '"+w.calls+"'\nunset ZMINA_ROLE ZMINA_CREW ZMINA_SEAT\n"+
		"HOME='"+w.homeB+"' ZMINA_TELL_RECEIPTS_PROCESS=1 exec '"+os.Args[0]+"' -test.run='^TestTellReceiptsHelperProcess$' -- \"$@\"\n"), 0o700))
	_, _, err = zm(t, w.from, "node", "peer", "add", "box", "--cmd", script)
	require.NoError(t, err)

	w.onBox(func() {
		for range 2 {
			_, _, err := zm(t, w.ops, "work", "new", "--title", "Invoices go out on time", "--why", "alex asked", "--done-when", "d")
			require.NoError(t, err)
		}
	})

	return w
}

// onBox runs fn with box's home.
func (w *farWorld) onBox(fn func()) {
	w.t.Setenv("HOME", w.homeB)
	defer w.t.Setenv("HOME", w.homeA)

	fn()
}

func (w *farWorld) work(id string) work.Work {
	w.t.Helper()

	got, err := worklist.WorkStore(mustCrew(w.t, w.ops)).Get(id)
	require.NoError(w.t, err)

	return got
}

// details is what the log of a crew says under one kind of event.
func details(t *testing.T, file, kind string) []string {
	t.Helper()

	evs, err := cli.EventLog(mustCrew(t, file)).Read(events.Filter{})
	require.NoError(t, err)

	var out []string

	for _, e := range evs {
		if e.Event == kind {
			out = append(out, e.Detail)
		}
	}

	return out
}

// sessions is the command lines box's zmina was run with so far.
func (w *farWorld) sessions() []string {
	raw, err := os.ReadFile(w.calls)
	if os.IsNotExist(err) {
		return nil
	}

	require.NoError(w.t, err)

	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

// ask is an ask of alpha's default crew closed as st by by, about work (or the works of task).
func (w *farWorld) ask(about, taskID string, st asks.State, by, answer string) string {
	w.t.Helper()

	store := cli.AskStore(mustCrew(w.t, w.from))
	it, err := store.Add(asks.Ask{Kind: asks.Decision, Text: "close it?", Rec: "yes", Work: about, Task: taskID, Role: "dev"}, time.Now())
	require.NoError(w.t, err)

	if st != asks.Open {
		_, err = store.CloseBy(it.ID, st, answer, by, time.Now())
		require.NoError(w.t, err)
	}

	return it.ID
}

// asRole makes this test a session of role dev of alpha's default crew.
func (w *farWorld) asRole() {
	w.t.Setenv("ZMINA_ROLE", "dev")
	w.t.Setenv("ZMINA_CREW", w.from)
}

// The owner's terminal and his cockpit seat close, drop and reopen a work of box: box keeps who and from where in the work and its
// log, and alpha prints box's receipt and logs it.
func TestWorkDoneFarFromConsole(t *testing.T) {
	w := newFarWorld(t)

	out, _, err := zm(t, w.from, "work", "done", "box/ops/W-1", "--note", "shipped")
	require.NoError(t, err)
	assert.Equal(t, "box/ops/W-1 · done · Invoices go out on time (receipt from box)\n", out)

	got := w.work("W-1")
	assert.Equal(t, work.Done, got.State)
	require.NotNil(t, got.Closed)
	assert.Equal(t, "owner via alpha (terminal)", got.Closed.By)
	assert.Equal(t, "alpha", got.Closed.From)
	assert.Equal(t, "shipped", got.Closed.Note)

	t.Setenv("ZMINA_SEAT", "ui")

	out, _, err = zm(t, w.from, "work", "drop", "box/ops", "W-2")
	require.NoError(t, err)
	assert.Equal(t, "box/ops/W-2 · dropped · Invoices go out on time (receipt from box)\n", out, "<node>/<crew> W-n is the same call")
	assert.Equal(t, "owner via alpha (seat ui)", w.work("W-2").Closed.By)

	out, _, err = zm(t, w.from, "work", "drop", "box/ops/W-2")
	require.NoError(t, err)
	assert.Equal(t, "box/ops/W-2 · dropped already · Invoices go out on time (receipt from box)\n", out, "a retry is safe")

	_, _, err = zm(t, w.from, "work", "done", "box/ops/W-2")
	require.EqualError(t, err, "box: peer: W-2 is dropped: reopen it first")

	out, _, err = zm(t, w.from, "work", "reopen", "box/ops/w-1")
	require.NoError(t, err)
	assert.Equal(t, "box/ops/W-1 · going · Invoices go out on time (receipt from box)\n", out)
	assert.Equal(t, work.Going, w.work("W-1").State)

	assert.Equal(t, []string{
		"done, by the owner from alpha (terminal), note: shipped",
		"dropped, by the owner from alpha (seat ui)",
		"reopened, by the owner from alpha (seat ui)",
	}, details(t, w.ops, "work")[2:], "box's log, after the two works were made")
	assert.Equal(t, []string{
		"box/ops/W-1 done, receipt from box",
		"box/ops/W-2 dropped, receipt from box",
		"box/ops/W-2 dropped already, receipt from box",
		"box/ops/W-1 reopened, receipt from box",
	}, details(t, w.from, "work-far"))
}

// A role without the owner's yes is refused before anything is sent.
func TestWorkDoneFarRefusesRole(t *testing.T) {
	w := newFarWorld(t)
	w.asRole()

	_, _, err := zm(t, w.from, "work", "done", "box/ops/W-1")
	require.EqualError(t, err, "zmina work done box/ops/W-1 is the owner's: a role runs it only with his yes "+
		"(zmina todo add --decide --work box/ops/W-1 …, then --yes A-n)")

	_, _, err = zm(t, w.from, "work", "reopen", "box/ops", "W-1")
	require.ErrorContains(t, err, "zmina work reopen box/ops/W-1 is the owner's: a role runs it only with his yes")

	assert.Empty(t, w.sessions(), "nothing went to box")
	assert.Equal(t, work.Going, w.work("W-1").State)
}

// A session zmina started for a crew is no console of the owner, though it has no role.
func TestWorkDoneFarRefusesSessionOfCrew(t *testing.T) {
	w := newFarWorld(t)
	t.Setenv("ZMINA_CREW", w.from)

	_, _, err := zm(t, w.from, "work", "drop", "box/ops/W-1")
	require.EqualError(t, err, "this session is crew default's, not the owner's console: run it from the cockpit seat or a plain "+
		"terminal, or with --yes A-n")

	assert.Empty(t, w.sessions(), "nothing went to box")
	assert.Equal(t, work.Going, w.work("W-1").State)
}

// A role's --yes is an ask of its own crew about that far work, closed with a yes or his words by the owner himself; each other one is
// refused, saying why, before anything is sent. One that holds goes, and box keeps the ask and his words.
func TestWorkDoneFarYesRules(t *testing.T) {
	w := newFarWorld(t)

	other := w.ask("box/ops/W-2", "", asks.Yes, "owner", "")
	open := w.ask("box/ops/W-1", "", asks.Open, "", "")
	ignored := w.ask("box/ops/W-1", "", asks.Ignored, "owner", "")
	byRole := w.ask("box/ops/W-1", "", asks.Answered, "role dispatcher", "close it")
	entered := w.ask("box/ops/W-1", "", asks.Yes, "owner, entered by a session of crew ops", "")
	byZmina := w.ask("box/ops/W-1", "", asks.Yes, "", "")

	w.asRole()

	for id, want := range map[string]string{
		other:   other + " is not about box/ops/W-1",
		open:    open + " is not answered yet",
		ignored: ignored + " was closed as ignored, not a yes",
		byRole:  byRole + " was answered by role dispatcher, not by the owner",
		entered: entered + " was entered by a session of crew ops, not the owner's own answer",
		byZmina: byZmina + " was answered by zmina, not by the owner",
	} {
		_, _, err := zm(t, w.from, "work", "done", "box/ops/W-1", "--yes", id)
		require.EqualError(t, err, want)
	}

	_, _, err := zm(t, w.from, "work", "done", "box/ops/W-1", "--yes", "A-99")
	require.Error(t, err, "no such ask")

	assert.Empty(t, w.sessions(), "nothing went to box")

	// The ask of a step of that work, answered on the cockpit in his words.
	t.Setenv("ZMINA_ROLE", "")
	_, _, err = zm(t, w.from, "task", "new", "dev", "close the invoices work", "--work", "box/ops/W-1")
	require.NoError(t, err)
	w.asRole()

	yes := w.ask("", "T-1", asks.Answered, "owner", "close it, they are out")

	out, _, err := zm(t, w.from, "work", "done", "box/ops/W-1", "--yes", yes, "--note", "sent")
	require.NoError(t, err)
	assert.Equal(t, "box/ops/W-1 · done · Invoices go out on time (receipt from box)\n", out)

	got := w.work("W-1")
	assert.Equal(t, "owner via alpha (dev of crew default, on "+yes+")", got.Closed.By)
	assert.Equal(t, yes, got.Closed.Yes)
	assert.Equal(t, "close it, they are out", got.Closed.Answer)
	assert.Equal(t, `done, by the owner from alpha (dev of crew default, on `+yes+`: "close it, they are out"), note: sent`,
		details(t, w.ops, "work")[2])
	assert.Equal(t, []string{"box/ops/W-1 done, receipt from box, on the owner's yes (" + yes + ")"}, details(t, w.from, "work-far"))
}

// One yes buys one write: the same ask is refused the second time, whatever the verb.
func TestWorkDoneFarYesSpentOnce(t *testing.T) {
	w := newFarWorld(t)

	_, _, err := zm(t, w.from, "todo", "add", "--decide", "--work", "box/ops/W-1", "--rec", "close it", "close the invoices work?")
	require.NoError(t, err)

	got, err := cli.AskStore(mustCrew(t, w.from)).Get("A-1")
	require.NoError(t, err)
	assert.Equal(t, "box/ops/W-1", got.Work, "a far work is taken as written")

	_, _, err = zm(t, w.from, "todo", "yes", "A-1")
	require.NoError(t, err)

	w.asRole()

	_, _, err = zm(t, w.from, "work", "done", "box/ops/W-1", "--yes", "A-1")
	require.NoError(t, err)

	_, _, err = zm(t, w.from, "work", "reopen", "box/ops/W-1", "--yes", "A-1")
	require.EqualError(t, err, "A-1 was the yes for box/ops/W-1 done already: one yes, one write; ask again")

	_, _, err = zm(t, w.from, "work", "done", "box/ops", "W-1", "--yes", "A-1")
	require.EqualError(t, err, "A-1 was the yes for box/ops/W-1 done already: one yes, one write; ask again")

	assert.Equal(t, work.Done, w.work("W-1").State)
	assert.Len(t, w.sessions(), 1, "only the first went to box")
}

// A node that holds no owner key writes to no work of another node's crew; it sends nothing and says where to ask.
func TestWorkDoneFarNotOwnersNode(t *testing.T) {
	w := newFarWorld(t)

	w.onBox(func() {
		_, _, err := zm(t, w.ops, "work", "done", "alpha/default/W-1")
		require.EqualError(t, err, "a work of another node's crew is closed with the owner's key, which only the owner's node holds: "+
			"run it there, or ask that crew's dispatcher: zmina send alpha/default \"<what and why>\"")
	})
}

// This node's own name, or a crew of it, is the local verb: no mesh, and no new check.
func TestWorkDoneFarOwnNodeIsLocal(t *testing.T) {
	w := newFarWorld(t)
	ops := crewPathOf(t, "ops")

	for range 2 {
		_, _, err := zm(t, ops, "work", "new", "--title", "Payroll runs by itself", "--why", "alex asked", "--done-when", "d")
		require.NoError(t, err)
	}

	out, _, err := zm(t, w.from, "work", "done", "alpha/ops/W-1")
	require.NoError(t, err)
	assert.Equal(t, "W-1 · done · Payroll runs by itself\n", out)

	out, _, err = zm(t, w.from, "work", "drop", "ops/W-2")
	require.NoError(t, err)
	assert.Equal(t, "W-2 · dropped · Payroll runs by itself\n", out)

	out, _, err = zm(t, w.from, "work", "reopen", "alpha/ops", "W-2")
	require.NoError(t, err)
	assert.Equal(t, "W-2 · going · Payroll runs by itself\n", out)

	_, _, err = zm(t, w.from, "work", "done", "alpha/nope/W-1")
	require.ErrorContains(t, err, `alpha/nope/W-1: no crew "nope" here`)

	assert.Empty(t, w.sessions(), "nothing went to box")
	assert.Empty(t, details(t, w.from, "work-far"))
	assert.Equal(t, []string{"done", "dropped", "reopened"}, details(t, ops, "work")[2:])
}

// The far node's zmina is only ever run as the mesh session (node serve --stdio): never a zmina command line that does the write.
func TestWorkDoneFarNeverRunsRemote(t *testing.T) {
	w := newFarWorld(t)

	for _, args := range [][]string{
		{"work", "done", "box/ops/W-1", "--note", "shipped"},
		{"work", "drop", "box/ops", "W-2"},
		{"work", "reopen", "box/ops/W-1"},
	} {
		_, _, err := zm(t, w.from, args...)
		require.NoError(t, err)
	}

	assert.Equal(t, []string{"node serve --stdio", "node serve --stdio", "node serve --stdio"}, w.sessions())
	assert.Equal(t, work.Going, w.work("W-1").State)
	assert.Equal(t, work.Dropped, w.work("W-2").State)
}

// dyingLink serves box over a pipe and cuts the link once the request reached box's service, before the receipt can go back.
type dyingLink struct{ box *mesh.Node }

func (d *dyingLink) Dial(ctx context.Context, _ mesh.Addr) (io.ReadWriteCloser, error) {
	left, right := net.Pipe()

	go func() {
		defer func() { _ = right.Close() }()

		_ = d.box.ServeTerminals(ctx, right, func(string, string, string, string, time.Time) error { return nil }, time.Now,
			&mesh.TerminalServices{WorkAct: func(call mesh.WorkCall) (mesh.WorkActResult, error) {
				_ = right.Close()

				return mesh.WorkActResult{State: "done", Line: call.ID + " done"}, nil
			}}, nil)
	}()

	return left, nil
}

// A request that left and got no receipt says so, and that running it again is safe; nothing goes in this crew's log, so the yes is not
// spent and the retry goes.
func TestWorkDoneFarNoReceipt(t *testing.T) {
	w := newFarWorld(t)

	box, err := mesh.Open(filepath.Join(w.homeB, ".zmina", "mesh"))
	require.NoError(t, err)

	var out bytes.Buffer

	a := &app{App: &cli.App{CrewFile: w.from, Out: &out, Err: io.Discard, PushTransport: &dyingLink{box: box}}}

	root := newRoot(a)
	root.SetArgs([]string{"--crew", w.from, "work", "done", "box/ops/W-1"})
	err = root.Execute()
	require.ErrorContains(t, err, "sent to box, no receipt: see zmina work show box/ops W-1; running it again is safe")
	assert.Empty(t, out.String())
	assert.Empty(t, details(t, w.from, "work-far"), "no receipt, no event")

	out.Reset()

	_, _, err = zm(t, w.from, "work", "done", "box/ops/W-1")
	require.NoError(t, err, "the retry goes")
	assert.Equal(t, work.Done, w.work("W-1").State)
}
