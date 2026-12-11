package board

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/todolist"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/stretchr/testify/require"
)

func TestOwnerWaitNeedsPositiveEvidence(t *testing.T) {
	store := &asks.Store{Dir: t.TempDir()}
	now := time.Now()
	w := work.Work{ID: "W-1", Wait: &work.Wait{On: work.OnOwner, What: "A-7: release", Since: now}}
	require.False(t, answeredWait(w, nil, store))
	a := asks.Ask{ID: "A-7", State: asks.Answered, Updated: now.Add(time.Minute), ClosedBy: "owner"}
	save := func() {
		data, err := json.Marshal(a)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(store.Dir, "A-7.json"), data, 0600))
	}
	save()
	require.True(t, answeredWait(w, nil, store))
	parent := work.Work{ID: "W-2", State: work.Waiting}
	w.State, w.Parents = work.Waiting, []string{parent.ID}
	book := &work.Book{Works: []work.Work{parent, w}}
	require.True(t, ownerWaitAnswered(book, parent, now, store, map[string]bool{}))
	book.Owner = map[string]string{parent.ID: "Another decision"}
	require.False(t, ownerWaitAnswered(book, parent, now, store, map[string]bool{}))
	w.Wait.What = "Review notes about A-7"
	require.False(t, answeredWait(w, nil, store))
	w.Wait.What = "A-7"
	w.Wait.Since = now.Add(time.Hour)
	require.False(t, answeredWait(w, nil, store))
	w.Wait.Since = now
	a.State = asks.Open
	save()
	require.False(t, answeredWait(w, nil, store))
	w.Wait = nil
	step := task.Task{State: task.Waiting, Updated: now, Answered: now.Add(time.Minute)}
	require.True(t, answeredWait(w, []task.Task{step}, store))
	require.False(t, answeredWait(w, []task.Task{step, {State: task.Waiting}}, store))
}

func TestInboxUsesActionTypeAndKeepsOpenNeeds(t *testing.T) {
	s := Snapshot{Now: time.Now(), Crews: []CrewView{{Key: "office", Name: "office"}},
		Works: []WorkItem{{Crew: "office", Work: work.Work{ID: "W-1", State: work.Waiting}, AnsweredWait: true, Status: work.Status{State: work.Waiting, WaitsOn: work.OnOwner, Now: "waiting"}}}}
	require.Equal(t, BoardQueue, BoardOf(s, nil).Cards[0].Column)
	s.Todo = []todolist.Item{{Crew: "office", ID: "A-1", Kind: "decision", Work: "W-1"}, {Crew: "office", ID: "A-2", Kind: "check", Work: "W-1"}}
	c := BoardOf(s, nil).Cards[0]
	require.Equal(t, BoardYou, c.Column)
	require.Equal(t, "decision", c.NeedKind)
	require.Equal(t, "office", c.NeedAt)
	require.False(t, c.Decide)
	s.Todo = s.Todo[1:]
	c = BoardOf(s, nil).Cards[0]
	require.Equal(t, "check", c.NeedKind)
	require.Equal(t, "A-2", c.NeedID)
}
