package cockpit

import (
	"io"
	"strconv"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/verdict"
	"github.com/iamnikolie/zmina/internal/cli/ops/worklist"
	"github.com/iamnikolie/zmina/internal/plain"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBoardShowsDeliveryWaitOverCachedActivity(t *testing.T) {
	const reason = "waiting for delivery of main"
	snap := board.Snapshot{
		Crews: []board.CrewView{{Key: "office", Name: "office"}},
		Works: []board.WorkItem{{Crew: "office", Work: work.Work{ID: "W-1", Title: "Ship"},
			Status:   work.Status{State: work.Waiting, WaitsOn: "delivery", WaitsWhat: "main", Now: reason},
			PlainNow: "still writing code"}},
	}
	b := board.BoardOf(snap, []board.MapOrg{{Name: "acme", Crews: []string{"office"}}})
	require.Len(t, b.Cards, 1)
	assert.Equal(t, reason, b.Cards[0].Now)
	assert.Equal(t, "delivery", b.Cards[0].Waits)
}

func TestDeliveredWorkKeepsItsAuthorResult(t *testing.T) {
	path, c := plainCrew(t)
	a := over(&cli.App{CrewFile: path, Out: io.Discard, Err: io.Discard})
	now := time.Now()
	w, err := worklist.WorkStore(c).Add(work.Work{Title: "Publish", DoneWhen: "Public"}, now)
	require.NoError(t, err)
	legacy, err := worklist.WorkStore(c).Add(work.Work{Title: "Legacy", DoneWhen: "Shared"}, now)
	require.NoError(t, err)
	tk, err := cli.TaskStore(c).Add(task.Task{Role: "dev", Asked: "Publish", State: task.Done,
		Works: []string{w.ID, legacy.ID}, Closed: &task.Closure{State: task.Done, At: now}}, now)
	require.NoError(t, err)
	save := func(url string) {
		shape := c.HandoffFor(c.Roles["dev"])
		values := map[string]string{}
		for _, sec := range shape.Sections {
			values[sec.Name] = url
		}
		ref, err := record.Save(c.StateDir(), record.Document{Version: 1, Kind: "result", Task: tk.ID, Role: tk.Role, Shape: shape, Values: values})
		require.NoError(t, err)
		tk.Result = &ref
		require.NoError(t, cli.TaskStore(c).Put(tk))
	}
	const delivered, latest = "https://example.org/delivered", "https://example.org/latest"
	save(delivered)
	w.State, w.Closed = work.Done, &work.Closure{State: work.Done, At: now, Proof: work.Proof([]task.Task{tk})}
	legacy.State, legacy.Closed = work.Done, &work.Closure{State: work.Done, At: now}
	for _, parent := range []work.Work{w, legacy} {
		require.NoError(t, worklist.WorkStore(c).Put(parent))
		require.NoError(t, plainStore(c).Put(plain.Entry{Kind: plain.Work, ID: parent.ID, Lang: "ru",
			Print: plainWorkPrint("ru", parent), DoneWhen: parent.DoneWhen, Checks: []plain.Check{{EARS: "published"}}}))
	}
	save(latest)
	var prompts []string
	fakePlainSeat(t, &prompts, false)
	_, _, err = zm(t, path, "plain", "index")
	require.NoError(t, err)
	require.Len(t, prompts, 2)
	assert.Contains(t, prompts[0], delivered)
	assert.NotContains(t, prompts[0], latest)
	assert.Contains(t, prompts[1], latest)
	page := func(parent work.Work) board.WorkPage {
		p, err := a.workPage("office", parent.ID, nil)
		require.NoError(t, err)
		require.Len(t, p.Steps, 1)
		return p
	}
	p := page(w)
	assert.Equal(t, []string{delivered}, p.Links)
	assert.Equal(t, delivered, p.Steps[0].Handoff["summary"])
	assert.Equal(t, []int{0}, p.Met)
	assert.Equal(t, []string{latest}, page(legacy).Links)
	// A peer without result provenance cannot overwrite the closure's evidence.
	p.Steps[0].ResultRevision = ""
	p.MetAndLinks()
	assert.Empty(t, p.Links)
	assert.Empty(t, p.Met)
	assert.Nil(t, p.Steps[0].Plain)
	assert.Empty(t, p.Steps[0].Handoff)
	// A stale entry for the same work and checklist can describe the new task result.
	e, ok := plainStore(c).ForWork(w.ID).Get(plain.Step, tk.ID)
	require.True(t, ok)
	e.Did, e.Print = "Later text", plainStepPrint("ru", tk, w.ID, e.Checklist)
	require.NoError(t, plainStore(c).ForWork(w.ID).Put(e))
	p = page(w)
	assert.Nil(t, p.Steps[0].Plain)
	assert.Empty(t, p.Met)
	_, _, err = zm(t, path, "plain", "show", tk.ID, "--work", w.ID)
	require.Error(t, err)
	// A missing immutable revision cannot fall back to the current handoff.
	w.Closed.Proof[0].Revision = "missing"
	require.NoError(t, worklist.WorkStore(c).Put(w))
	p = page(w)
	assert.Empty(t, p.Steps[0].Handoff)
	assert.Empty(t, p.Links)
	assert.Empty(t, p.Met)
	// An author without a result at closure cannot gain one after delivery.
	w.Closed.Proof[0].Revision = ""
	require.NoError(t, worklist.WorkStore(c).Put(w))
	assert.Empty(t, page(w).Links)
	// Review and verification carry their own records.
	review, verify := tk, tk
	review.Review = &task.Review{Of: "T-2"}
	verify.Verify = &task.Verify{Of: "T-2"}
	for _, step := range []task.Task{review, verify} {
		got, pinned := board.DeliveredStep(w, step)
		assert.False(t, pinned)
		assert.Equal(t, tk.Result, got.Result)
	}
}

func TestSharedStepChecksStayWithTheWorkAndItsRevision(t *testing.T) {
	path, c := plainCrew(t)
	a := over(&cli.App{CrewFile: path, Out: io.Discard, Err: io.Discard})
	now := time.Now()
	w1, err := worklist.WorkStore(c).Add(work.Work{Title: "Build", DoneWhen: "Binary built"}, now)
	require.NoError(t, err)
	w2, err := worklist.WorkStore(c).Add(work.Work{Title: "Ship", DoneWhen: "Binary installed"}, now)
	require.NoError(t, err)
	seed := func(w work.Work, line string) {
		require.NoError(t, plainStore(c).Put(plain.Entry{Kind: plain.Work, ID: w.ID, Lang: "ru",
			Print: plainWorkPrint("ru", w), DoneWhen: w.DoneWhen, Checks: []plain.Check{{EARS: line}}}))
	}
	seed(w1, "build")
	seed(w2, "ship")
	tk, err := cli.TaskStore(c).Add(task.Task{Role: "dev", Asked: "Build and ship", State: task.Done,
		Works: []string{w1.ID, w2.ID}, Closed: &task.Closure{State: task.Done, At: now}}, now)
	require.NoError(t, err)
	var prompts []string
	fakePlainSeat(t, &prompts, false)
	index := func(max int) {
		_, _, err := zm(t, path, "plain", "index", "--max", strconv.Itoa(max))
		require.NoError(t, err)
	}
	get := func(w work.Work) []int {
		p, err := a.workPage("office", w.ID, nil)
		require.NoError(t, err)
		return p.Met
	}
	index(1)
	assert.Equal(t, []int{0}, get(w1))
	assert.Empty(t, get(w2), "the first parent's checks cannot satisfy a different parent")
	index(2)
	assert.Equal(t, []int{0}, get(w2))
	show := func() string {
		out, _, err := zm(t, path, "plain", "show", tk.ID, "--work", w2.ID)
		require.NoError(t, err)
		return out
	}
	assert.Contains(t, show(), `"work_id": "W-2"`)
	assert.Contains(t, show(), `"met"`)
	_, _, err = zm(t, path, "plain", "show", tk.ID, "--work", "W-99")
	require.Error(t, err)
	seed(w2, "different line at index zero")
	assert.NotContains(t, show(), `"met"`)
	assert.Empty(t, get(w2), "regenerating a checklist invalidates old indexes")
	assert.Equal(t, []int{0}, get(w1))
	w1.DoneWhen = "new check"
	require.NoError(t, worklist.WorkStore(c).Put(w1))
	assert.Empty(t, get(w1), "the work changed before its new plain text was made")
	index(3)
	assert.Equal(t, []int{0}, get(w2))
	tk.State, tk.Closed = task.Open, nil
	require.NoError(t, cli.TaskStore(c).Put(tk))
	assert.Empty(t, get(w2), "a reopened step no longer checks off lines")
}

// Completion receipts are results on the board: in its result column, not counted as waiting, one plain entry to make (the
// to-do's part is cmd's).
func TestCompletionReceiptsAreBoardResults(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	c := mustCrew(t, file)
	a := over(&cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard})
	old := time.Now().Add(-48 * time.Hour)
	for _, quiet := range []bool{false, true} {
		_, err := cli.AskStore(c).Add(asks.Ask{Kind: asks.Check, Class: asks.Look, Role: "zmina", By: "zmina work",
			Work: "W-1", Title: "Published", Text: "Details are here", Quiet: quiet}, old)
		require.NoError(t, err)
	}

	_, err := cli.AskStore(c).Add(asks.Ask{Kind: asks.Check, Class: asks.Look, By: "dev", Work: "W-1",
		Title: "Done: sign off", Text: "Please sign off"}, old)
	require.NoError(t, err)
	cv := board.CrewView{Key: "office", Name: "office"}
	var snap board.Snapshot
	require.NoError(t, a.ReadState(func(s *shift.Shift) error {
		board.ReadCrew(s, "office", &cv, &snap)
		assert.Len(t, plainQueue(s, "en", time.Now()), 1)
		return nil
	}))
	assert.Equal(t, 1, cv.Waiting)
	require.Len(t, snap.Todo, 3)
	assert.Len(t, verdict.OpenAsks(snap.Todo), 1)
	assert.Equal(t, "A-3", snap.Todo[0].ID)
	assert.True(t, snap.Todo[0].Overdue)
	assert.False(t, snap.Todo[1].Overdue)
	snap.Crews = []board.CrewView{cv}
	b := board.BoardOf(snap, []board.MapOrg{{Name: "acme", Crews: []string{"office"}}})
	columns := map[string]string{}
	for _, card := range b.Cards {
		columns[card.ID] = card.Column
	}
	assert.Equal(t, map[string]string{"A-1": "result", "A-2": "result", "A-3": "you"}, columns)
	// A peer may still send the old counter and overdue flags.
	snap.Crews[0].Waiting, snap.Todo[1].Overdue = 3, true
	var merged board.Snapshot
	board.MergePeer(&merged, snap, "far", false)
	assert.Equal(t, 1, merged.Crews[0].Waiting)
	assert.False(t, merged.Todo[1].Overdue)
	assert.Equal(t, 3, snap.Crews[0].Waiting)
}
