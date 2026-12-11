package coord

import (
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/stretchr/testify/require"
)

var instant = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

func twoPlaces(a, b Snapshot) Scope {
	var scope Scope
	for _, s := range []Snapshot{a, b} {
		scope.Add(s.Place, "new", instant, s, nil)
	}
	return scope
}

func TestCoordConfirmsOnlyCurrentEdges(t *testing.T) {
	a := Ledger("east/app", "new", instant, []task.Task{{ID: "T-1", State: task.Waiting, On: "west/app/T-1"}}, nil)
	other := func(on string) Snapshot {
		return Ledger("west/app", "new", instant, []task.Task{{ID: "T-1", State: task.Waiting, On: on}}, nil)
	}
	b := other("east/app/T-1")
	s := twoPlaces(a, b)
	g := s.Graph()
	s.ConfirmCycles(&g, twoPlaces(a, b))
	require.Equal(t, [][]string{{"east/app/T-1", "west/app/T-1", "east/app/T-1"}}, g.Cycles)
	for _, alter := range []func(*Snapshot){
		func(b *Snapshot) { b.At = instant.Add(-Fresh - time.Second) },
		func(b *Snapshot) { b.At = instant.Add(ClockSkew + time.Second) },
		func(b *Snapshot) { b.Probe = "cached" },
		func(b *Snapshot) { b.Format++ },
		func(b *Snapshot) { b.Problems = []string{"unreadable task"} },
		func(b *Snapshot) { *b = other("east/app/T-2") },
		func(b *Snapshot) { b.Items = map[string]Item{} },
	} {
		changed := b
		alter(&changed)
		partial := twoPlaces(a, changed)
		probe := partial.Graph()
		require.Empty(t, probe.Cycles)
		require.NotEmpty(t, probe.Problems)
		reread := s.Graph()
		s.ConfirmCycles(&reread, partial)
		require.Empty(t, reread.Cycles)
		require.NotEmpty(t, reread.Problems)
	}
	require.Error(t, b.Validate(a.Place, "new", instant))
}

func TestCoordEdgesReportTransitionsAndNoIdentityGuessing(t *testing.T) {
	src := Ledger("east/app", "new", instant, []task.Task{
		{ID: "T-1", State: task.Waiting, On: "build/t-2"},
		{ID: "T-2", State: task.Waiting, On: "lena"},
		{ID: "T-3", State: task.Waiting, On: "42"},
	}, nil)
	for _, state := range []task.State{task.Done, task.Dropped, task.Parked, task.Open} {
		provider := Ledger("east/build", "new", instant, []task.Task{{ID: "T-2", State: state}}, nil)
		g := twoPlaces(src, provider).Graph()
		require.Empty(t, g.Problems)
		want := string(state)
		if state == task.Open {
			want = "waiting"
		}
		require.Equal(t, []Edge{{"east/app/T-1", "east/build/T-2", "wait", want}}, g.Edges)
	}
}

func TestCoordPartCycleAndNodeImpact(t *testing.T) {
	a := Ledger("east/app", "new", instant, nil, []work.Work{{ID: "W-1", State: work.Going}})
	b := Ledger("west/api", "new", instant, []task.Task{{ID: "T-4", Role: "dev", State: task.Open, Works: []string{"W-2"}}}, []work.Work{
		{ID: "W-2", State: work.Waiting, Parents: []string{"east/app/W-1"}, Wait: &work.Wait{On: work.OnWork, What: "east/app/W-1"}},
	})
	s := twoPlaces(a, b)
	g := s.Graph()
	require.Len(t, g.Cycles, 1)
	i, err := s.Impact(a.Place, "", "west", instant)
	require.NoError(t, err)
	require.Equal(t, []string{"west/api/T-4", "west/api/W-2"}, i.Held)
	require.Equal(t, []Edge{{"east/app/W-1", "west/api/W-2", "part", "waiting"}}, i.Dependents)
}

func TestCoordMissingOwnerAndStaleTicks(t *testing.T) {
	a := Ledger("east/app", "new", instant, nil, nil)
	a.Duties = []Duty{{a.Place, "project docs", []string{"west/app/writer"}}}
	b := Ledger("west/app", "new", instant, nil, nil)
	b.Tick = instant
	rows := twoPlaces(a, b).Coverage(instant)
	require.Equal(t, "uncovered", rows[0].Status)
	b.Seats["writer"] = Seat{Ref: "west/app/writer", State: "up"}
	require.Equal(t, "covered", twoPlaces(a, b).Coverage(instant)[0].Status)
	b.Tick = instant.Add(-time.Hour)
	require.Equal(t, "unknown", twoPlaces(a, b).Coverage(instant)[0].Status)
}

func TestCoordWaitRequiresTheMatchingReviewAndItsVerdict(t *testing.T) {
	a := Ledger("east/app", "new", instant, []task.Task{{ID: "T-1", State: task.Waiting, On: "west/api/T-1"}}, nil)
	author := task.Task{ID: "T-1", State: task.Done, Closed: &task.Closure{State: task.Done, Review: &task.ReviewDue{Task: "T-2", Round: 1, Head: "head"}}}
	verdict := &task.Review{Of: "T-1", Round: 1, Head: "head", Verdict: task.VerdictAccept}
	rev := task.Task{ID: "T-2", State: task.Done, Review: verdict, Closed: &task.Closure{State: task.Done}}
	check := func(want string, extra ...task.Task) string {
		t.Helper()
		tasks := append([]task.Task{author}, extra...)
		require.Equal(t, want == "done", ReviewsOf(tasks).Cleared(author))
		b := Ledger("west/api", "new", instant, tasks, nil)
		g := twoPlaces(a, b).Graph()
		require.Empty(t, g.Problems)
		require.Equal(t, want, g.Edges[0].Status)
		return b.Items[author.ID].Revision
	}
	check("review unavailable")
	check("review unavailable", task.Task{ID: "T-2", State: task.Dropped})
	verdict.Head = "other"
	check("review unavailable", rev)
	verdict.Head = "head"
	verdict.Of = "T-3"
	check("review unavailable", rev)
	verdict.Of = "T-1"
	verdict.Round = 2
	check("review unavailable", rev)
	verdict.Round = 1
	verdict.Verdict = ""
	check("review unavailable", rev)
	verdict.Verdict = task.VerdictAccept
	direct := check("done", rev)
	verdict.Verdict = task.VerdictReject
	check("review rejected", rev)
	verdict.Verify = &task.ReviewVerify{Task: "T-3"}
	check("review pending", rev)
	verdict.Verify.Outcome = task.VerifyPass
	verified := check("done", rev)
	require.NotEqual(t, direct, verified)
	verdict.Verify.Outcome = "reopen"
	check("review rejected", rev)
	b := Ledger("west/api", "new", instant, []task.Task{author, rev}, nil)
	b.Format = 1
	require.ErrorContains(t, b.Validate(b.Place, "new", instant), "unsupported")
}

func TestCoordCycleThroughTheAssignedReview(t *testing.T) {
	a := Ledger("east/app", "new", instant, []task.Task{{ID: "T-1", State: task.Waiting, On: "west/api/T-1"}}, nil)
	b := Ledger("west/api", "new", instant, []task.Task{
		{ID: "T-1", State: task.Done, Closed: &task.Closure{State: task.Done, Review: &task.ReviewDue{Task: "T-2", Round: 1}}},
		{ID: "T-2", State: task.Waiting, On: "east/app/T-1", Review: &task.Review{Of: "T-1", Round: 1}},
	}, nil)
	scope := twoPlaces(a, b)
	g := scope.Graph()
	scope.ConfirmCycles(&g, twoPlaces(a, b))
	require.Equal(t, [][]string{{"east/app/T-1", "west/api/T-1", "west/api/T-2", "east/app/T-1"}}, g.Cycles)
}
