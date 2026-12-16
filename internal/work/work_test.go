package work

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/task"
)

var t0 = time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)

func TestStoreNumbersAndNeverWritesOver(t *testing.T) {
	s := &Store{Dir: t.TempDir()}

	a, err := s.Add(Work{Title: "A new release of the tool is out", Why: "alex asked", DoneWhen: "the release page lists it"}, t0)
	require.NoError(t, err)
	assert.Equal(t, "W-1", a.ID)
	assert.Equal(t, Going, a.State)

	// A damaged file still holds its number.
	require.NoError(t, os.WriteFile(filepath.Join(s.Dir, "W-7.json"), []byte("{"), 0o600))

	b, err := s.Add(Work{Title: "b"}, t0)
	require.NoError(t, err)
	assert.Equal(t, "W-8", b.ID)

	got, err := s.Get("w-1")
	require.NoError(t, err)
	assert.Equal(t, "alex asked", got.Why)

	_, err = s.Get("W-99")
	require.ErrorIs(t, err, ErrNotFound)

	_, err = s.Get("../x")
	require.ErrorIs(t, err, ErrNotFound)

	all, problems, err := s.Scan()
	require.NoError(t, err)
	assert.Len(t, all, 2)
	assert.Len(t, problems, 1)

	c, err := s.Close("1", Done, "hand", "shipped", t0.Add(time.Hour))
	require.NoError(t, err)
	assert.Equal(t, Done, c.State)
	assert.Equal(t, "hand", c.Closed.By)

	_, err = s.Close("1", Going, "hand", "", t0)
	require.Error(t, err)
}

func TestRefs(t *testing.T) {
	for in, want := range map[string]Ref{
		"w-3":             {ID: "W-3"},
		"acme/W-3":        {Crew: "acme", ID: "W-3"},
		"beta/acme/W-3":   {Node: "beta", Crew: "acme", ID: "W-3"},
		" beta/acme/w-3 ": {Node: "beta", Crew: "acme", ID: "W-3"},
	} {
		got, err := ParseRef(in)
		require.NoError(t, err, in)
		assert.Equal(t, want, got, in)
	}

	for _, bad := range []string{"", "T-3", "a/b/c/W-3", "../W-3", "acme/W-x"} {
		_, err := ParseRef(bad)
		assert.Error(t, err, bad)
	}

	r, _ := ParseRef("acme/W-3")
	assert.True(t, r.Local("alpha", "acme"))
	assert.False(t, r.Local("alpha", "ops"))
	assert.True(t, SameRef("acme/w-3", "acme/W-3"))

	w := Work{Parents: []string{"acme/W-3"}}
	assert.True(t, w.Has("acme/w-3"))
	assert.False(t, w.Has("W-3"))
}

func step(id, role string, st task.State, at time.Time) task.Task {
	return task.Task{ID: id, Role: role, Title: role + " work", State: st, Created: at, Updated: at}
}

func TestDeriveWalksTheWorkThroughItsSteps(t *testing.T) {
	w := Work{ID: "W-1", Title: "x", State: Going, Created: t0, Updated: t0}

	st := Derive(w, nil, nil, t0)
	assert.Equal(t, Going, st.State)
	assert.False(t, st.Ready, "a work with nothing in it is not done")

	make1 := step("T-1", "dev", task.Open, t0.Add(time.Minute))
	st = Derive(w, []task.Task{make1}, nil, t0)
	assert.Equal(t, Going, st.State)
	assert.Equal(t, "dev: dev work", st.Now)

	// Closed with its review still to come: not finished.
	make1.State = task.Done
	make1.Closed = &task.Closure{By: "dev", State: task.Done, Review: &task.ReviewDue{Round: 1}}
	st = Derive(w, []task.Task{make1}, nil, t0)
	assert.False(t, st.Ready)
	assert.Contains(t, st.Now, "review of dev's step to come")

	make1.Closed.Review.Task = "T-2"
	rev := step("T-2", "reviewer", task.Open, t0.Add(2*time.Minute))
	rev.Review = &task.Review{Of: "T-1", Round: 1}
	st = Derive(w, []task.Task{make1, rev}, nil, t0)
	assert.Equal(t, "reviewer reviews (round 1)", st.Now)

	rev.State = task.Done
	st = Derive(w, []task.Task{make1, rev}, nil, t0)
	assert.True(t, st.Ready)
	assert.Equal(t, 2, st.StepsDone)
}

func TestDeriveSaysWhatTheWorkWaitsOn(t *testing.T) {
	w := Work{ID: "W-1", State: Going, Created: t0, Updated: t0}

	ask := step("T-1", "office", task.Waiting, t0)
	ask.Note = "send the draft to the client?"
	st := Derive(w, []task.Task{ask, step("T-2", "dev", task.Open, t0)}, nil, t0)
	assert.Equal(t, Waiting, st.State, "a step waiting on the owner holds the work, whatever else goes")
	assert.Equal(t, OnOwner, st.WaitsOn)
	assert.Equal(t, "send the draft to the client?", st.Asked)

	other := step("T-3", "dev", task.Waiting, t0)
	other.On = "designer"
	st = Derive(w, []task.Task{other}, nil, t0)
	assert.Equal(t, Waiting, st.State)
	assert.Equal(t, "designer", st.WaitsOn)

	w.Wait = &Wait{On: OnOutside, What: "the client's answer", Until: t0.Add(72 * time.Hour), Since: t0}
	st = Derive(w, nil, nil, t0)
	assert.Equal(t, Waiting, st.State)
	assert.Equal(t, "waiting on the client's answer, follow up 2026-12-11", st.Now)

	w.Wait = &Wait{On: OnDate, Until: t0.Add(time.Hour), Since: t0}
	assert.Equal(t, Waiting, Derive(w, nil, nil, t0).State)
	assert.Equal(t, Going, Derive(w, nil, nil, t0.Add(2*time.Hour)).State, "a date that came waits no more")

	w.Wait = nil
	p := step("T-4", "dev", task.Parked, t0)
	p.Later = "L-2"
	st = Derive(w, []task.Task{p}, nil, t0)
	assert.Equal(t, "later", st.WaitsOn)
}

func TestDeriveCountsParts(t *testing.T) {
	w := Work{ID: "W-1", State: Going, Created: t0, Updated: t0}

	done := Status{State: Done, Last: t0}
	going := Status{State: Going, Now: "dev: fix", Last: t0.Add(time.Hour)}
	waiting := Status{State: Waiting, WaitsOn: OnOwner, Asked: "which one?", Now: "waiting on you: which one?", Last: t0}

	st := Derive(w, nil, []Status{done, going}, t0)
	assert.Equal(t, Going, st.State)
	assert.Equal(t, 1, st.PartsDone)
	assert.Equal(t, t0.Add(time.Hour), st.Last)

	st = Derive(w, nil, []Status{done, waiting}, t0)
	assert.Equal(t, Waiting, st.State)
	assert.Equal(t, "which one?", st.Asked)

	st = Derive(w, []task.Task{step("T-1", "dev", task.Done, t0)}, []Status{done, {State: Dropped}}, t0)
	assert.True(t, st.Ready, "a dropped part does not hold the work")
}

func TestDeriveKeepsAClosedWorkAndANewerNowLine(t *testing.T) {
	w := Work{ID: "W-1", State: Done, Closed: &Closure{State: Done, Note: "released"}}
	st := Derive(w, []task.Task{step("T-1", "dev", task.Open, t0)}, nil, t0)
	assert.Equal(t, Done, st.State)
	assert.Equal(t, "done: released", st.Now)

	w = Work{ID: "W-2", State: Going, Now: "third round of fixes, then the release", NowAt: t0.Add(time.Hour)}
	st = Derive(w, []task.Task{step("T-1", "dev", task.Open, t0)}, nil, t0)
	assert.Equal(t, "third round of fixes, then the release", st.Now)

	st = Derive(w, []task.Task{step("T-1", "dev", task.Open, t0.Add(2*time.Hour))}, nil, t0)
	assert.Equal(t, "dev: dev work", st.Now, "a now line older than the latest step gives way")
}

// A work file written before closures named the node they came from reads as it did, and one closed from another node keeps
// From, Yes and Answer; a closure made here writes none of them.
func TestWorkFileReadsWithoutFarClosure(t *testing.T) {
	s := &Store{Dir: t.TempDir()}

	old := `{"id":"W-3","title":"Invoices go out on time","why":"alex asked","done_when":"d","state":"done",` +
		`"created":"2026-12-01T09:00:00Z","updated":"2026-12-02T09:00:00Z",` +
		`"closed":{"by":"hand","at":"2026-12-02T09:00:00Z","state":"done","note":"shipped"}}`
	require.NoError(t, os.WriteFile(filepath.Join(s.Dir, "W-3.json"), []byte(old), 0o600))

	w, err := s.Get("W-3")
	require.NoError(t, err)
	require.NotNil(t, w.Closed)
	assert.Equal(t, Closure{By: "hand", At: time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC), State: Done, Note: "shipped"}, *w.Closed)

	w.Closed.From, w.Closed.Yes, w.Closed.Answer = "acme-mac", "A-12", "close it"
	require.NoError(t, s.Put(w))

	back, err := s.Get("W-3")
	require.NoError(t, err)
	assert.Equal(t, *w.Closed, *back.Closed)

	local, err := s.Add(Work{Title: "b"}, t0)
	require.NoError(t, err)

	_, err = s.Close(local.ID, Dropped, "hand", "", t0)
	require.NoError(t, err)

	raw, err := os.ReadFile(filepath.Join(s.Dir, local.ID+".json"))
	require.NoError(t, err)
	assert.NotContains(t, string(raw), `"from"`)
	assert.NotContains(t, string(raw), `"yes"`)
	assert.NotContains(t, string(raw), `"answer"`)
}

// A work owns a branch or a worktree once; a worktree it owns by its branch gains the directory; only what the pass over the
// ownerless put there is let go.
func TestAdoptAndRelease(t *testing.T) {
	same := func(a, b string) bool { return a == b }

	var w Work

	assert.True(t, w.Adopt(Owned{Repo: "/r", Branch: "next", How: OwnedLand}, same))
	assert.False(t, w.Adopt(Owned{Repo: "/r", Branch: "next", How: OwnedHand}, same), "owned already")
	assert.True(t, w.Adopt(Owned{Repo: "/other", Branch: "next", How: OwnedHand}, same), "another repository's")
	assert.True(t, w.Adopt(Owned{Repo: "/r", Branch: "next", Worktree: "/w", How: OwnedHand}, same), "the directory joins")
	assert.Equal(t, "/w", w.Adopted[0].Worktree)
	assert.Len(t, w.Adopted, 2)

	assert.False(t, w.Release(Owned{Repo: "/r", Branch: "next"}, same), "a landing's stays")

	assert.True(t, w.Adopt(Owned{Repo: "/r", Branch: "ui/board", How: OwnedPile}, same))
	assert.True(t, w.Release(Owned{Repo: "/r", Branch: "ui/board"}, same))
	assert.Len(t, w.Adopted, 2)
}

func TestForget(t *testing.T) {
	same := func(a, b string) bool { return a == b }
	w := Work{Adopted: []Owned{
		{Repo: "/r", Branch: "hand", How: OwnedHand},
		{Repo: "/r", Branch: "a", Worktree: "/w/a", How: OwnedHand},
		{Repo: "/r", Worktree: "/w/d", How: OwnedPile},
		{Repo: "/r", Branch: "next", How: OwnedLand},
	}}

	assert.False(t, w.Forget(Owned{Repo: "/other", Branch: "hand"}, false, same), "another repository's")
	assert.False(t, w.Forget(Owned{Repo: "/r", Branch: "a"}, false, same), "not the very item: it names a worktree too")

	assert.True(t, w.Forget(Owned{Repo: "/r", Branch: "hand", How: OwnedHand}, false, same), "by hand too")
	assert.True(t, w.Forget(Owned{Repo: "/r", Branch: "next", How: OwnedLand}, false, same), "a landing's too")
	assert.True(t, w.Forget(Owned{Repo: "/r", Branch: "a", Worktree: "/w/a", How: OwnedHand}, true, same))
	assert.True(t, w.Forget(Owned{Repo: "/r", Worktree: "/w/d", How: OwnedPile}, true, same), "a detached one goes whole")
	assert.Equal(t, []Owned{{Repo: "/r", Branch: "a", How: OwnedHand}}, w.Adopted, "the branch of a gone worktree stays")

	assert.False(t, w.Forget(Owned{Repo: "/r", Branch: "a", Worktree: "/w/a", How: OwnedHand}, true, same), "twice changes nothing")

	// A worktree gone whose branch the work owns on its own as well: the branch is listed once.
	w = Work{Adopted: []Owned{{Repo: "/r", Branch: "b", How: OwnedHand}, {Repo: "/r", Branch: "b", Worktree: "/w/b", How: OwnedPile}}}
	assert.True(t, w.Forget(Owned{Repo: "/r", Branch: "b", Worktree: "/w/b", How: OwnedPile}, true, same))
	assert.Equal(t, []Owned{{Repo: "/r", Branch: "b", How: OwnedHand}}, w.Adopted)

	w = Work{Adopted: []Owned{{Repo: "/r", Branch: "b", How: OwnedPile}, {Repo: "/r", Branch: "b", Worktree: "/w/b", How: OwnedHand}}}
	assert.True(t, w.Forget(w.Adopted[1], true, same))
	assert.Equal(t, []Owned{{Repo: "/r", Branch: "b", How: OwnedHand}}, w.Adopted, "a pile duplicate cannot weaken ownership")
}

func TestForgetSkipsAReplacementOnTheSamePath(t *testing.T) {
	same := func(a, b string) bool { return a == b }
	piled := Owned{Repo: "/repo", Worktree: "/slot", How: OwnedPile, At: t0}
	w := Work{Adopted: []Owned{piled}}
	byHand := Owned{Repo: "/repo", Worktree: "/slot", How: OwnedHand, At: t0, By: "alex"}
	require.True(t, w.Adopt(byHand, same))
	assert.False(t, w.Adopt(byHand, same))
	assert.False(t, w.Forget(piled, false, same), "the old scan may not release the explicit adoption")
	assert.Equal(t, []Owned{byHand}, w.Adopted)

	w.Adopted[0].At = t0.Add(time.Hour)
	assert.False(t, w.Forget(byHand, false, same), "a new adoption by the same hand")
	assert.Len(t, w.Adopted, 1)
}

// A work nothing holds and nothing moves is idle: with no step yet, or with its parts done and its own step to come. A step
// at work, one done, a part open, a wait, or a question to the owner is no idle work.
func TestDeriveSaysWhenAWorkIsIdle(t *testing.T) {
	w := Work{ID: "W-1", State: Going, Created: t0, Updated: t0}

	assert.True(t, Derive(w, nil, nil, t0).Idle, "no step yet")
	assert.True(t, Derive(w, nil, []Status{{State: Done}}, t0).Idle, "its parts done, its own step to come")

	assert.False(t, Derive(w, []task.Task{step("T-1", "dev", task.Open, t0)}, nil, t0).Idle)
	assert.False(t, Derive(w, nil, []Status{{State: Going}}, t0).Idle)

	st := Derive(w, []task.Task{step("T-1", "dev", task.Done, t0)}, nil, t0)
	assert.True(t, st.Ready)
	assert.False(t, st.Idle, "ready is closed by the sweep, not told")

	p := step("T-2", "dev", task.Parked, t0)
	p.Later = "L-1"
	assert.False(t, Derive(w, []task.Task{p}, nil, t0).Idle)

	w.Wait = &Wait{On: OnDate, Until: t0.Add(time.Hour), Since: t0}
	assert.False(t, Derive(w, nil, nil, t0).Idle)

	b := &Book{Works: []Work{{ID: "W-2", State: Going, Created: t0, Updated: t0}}, Owner: map[string]string{"W-2": "go on?"}}
	assert.False(t, b.Status("W-2", t0).Idle, "a question to the owner holds it")
}

// An idle stretch is named by the newest step and part, so a new one starts a stretch of its own; a work not idle has none.
func TestIdleKey(t *testing.T) {
	idle := Status{State: Going, Idle: true}

	assert.Empty(t, IdleKey(Status{State: Going}, nil, nil))
	assert.Empty(t, IdleKey(Status{State: Done, Idle: true}, nil, nil))
	assert.Equal(t, "idle:-/-", IdleKey(idle, nil, nil))

	steps := []task.Task{step("T-9", "dev", task.Dropped, t0), step("T-10", "dev", task.Dropped, t0)}
	parts := []Work{{ID: "W-12"}, {ID: "W-3"}}
	assert.Equal(t, "idle:T-10/W-12", IdleKey(idle, steps, parts), "by number, not by text")
	assert.NotEqual(t, IdleKey(idle, steps[:1], parts), IdleKey(idle, steps, parts))
}

// A reopen forgets the idle stretches told before the close, and keeps what else was told.
func TestReopenClearsIdleTold(t *testing.T) {
	w := Work{ID: "W-1", State: Done, Closed: &Closure{State: Done}, Told: []string{"budget", "idle:-/-", "idle:T-3/-"}}
	w.Reopen(t0)

	assert.Equal(t, []string{"budget"}, w.Told)
	assert.Equal(t, Going, w.State)
}

// A work whose every step is done and that only its own wait holds open is held; one with anything else open is not.
func TestDeriveSaysWhenAWaitHoldsADoneWork(t *testing.T) {
	w := Work{ID: "W-1", State: Going, Created: t0, Updated: t0, Wait: &Wait{On: OnWork, What: "beta/acme/W-5", Since: t0}}
	done := step("T-1", "dev", task.Done, t0)

	st := Derive(w, []task.Task{done}, nil, t0)
	assert.Equal(t, Waiting, st.State)
	assert.True(t, st.Held)
	assert.False(t, st.Ready)
	assert.Equal(t, "held:T-1/-", IdleKey(st, []task.Task{done}, nil))

	assert.False(t, Derive(w, nil, nil, t0).Held, "nothing done yet")
	assert.False(t, Derive(w, []task.Task{done, step("T-2", "dev", task.Open, t0)}, nil, t0).Held)
	assert.False(t, Derive(w, []task.Task{done}, []Status{{State: Going}}, t0).Held)

	w.Wait = nil
	assert.False(t, Derive(w, []task.Task{done}, nil, t0).Held, "no wait: ready")

	r := Work{ID: "W-1", State: Done, Closed: &Closure{State: Done}, Told: []string{"held:T-1/-", "stuck:x"}}
	r.Reopen(t0)
	assert.Equal(t, []string{"stuck:x"}, r.Told)
}
