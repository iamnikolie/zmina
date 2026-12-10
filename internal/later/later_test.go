package later

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStore(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)

	a, err := s.Add(Item{Text: "rotate the deploy key", Note: "all repos", State: Done}, now)
	require.NoError(t, err)
	assert.Equal(t, "L-1", a.ID)
	assert.Equal(t, Parked, a.State, "a new item is always parked")

	for range 10 {
		_, err = s.Add(Item{Text: "x"}, now)
		require.NoError(t, err)
	}

	got, err := s.Get("l-1")
	require.NoError(t, err)
	assert.Equal(t, "all repos", got.Note)

	parked := s.Parked()
	require.Len(t, parked, 11)
	assert.Equal(t, "L-11", parked[10].ID, "ordered by number, not by name")

	closed, err := s.Close("2", Dropped, "", now.Add(time.Hour))
	require.NoError(t, err)
	assert.Equal(t, Dropped, closed.State)
	assert.Equal(t, now.Add(time.Hour), closed.Updated)
	assert.Len(t, s.Parked(), 10)

	_, err = s.Close("L-2", Done, "", now)
	assert.ErrorContains(t, err, "already dropped")

	_, err = s.Get("99")
	assert.ErrorContains(t, err, "no item L-99")
}

func TestDamagedFileIsNeverWrittenOver(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)

	_, err := s.Add(Item{Text: "x"}, now)
	require.NoError(t, err)

	broken := filepath.Join(s.Dir, "L-2.json")
	require.NoError(t, os.WriteFile(broken, []byte(`{"id": "L-2", `), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(s.Dir, "L-3.json"), []byte(`{"id": "L-3", "state": "later"}`),
		0o600))

	next, err := s.Add(Item{Text: "y"}, now)
	require.NoError(t, err)
	assert.Equal(t, "L-4", next.ID, "numbered above every file, readable or not")

	raw, _ := os.ReadFile(broken)
	assert.Equal(t, `{"id": "L-2", `, string(raw), "untouched")

	items, problems, err := s.Scan()
	require.NoError(t, err)
	require.Len(t, problems, 1)
	assert.Contains(t, problems[0], "L-2")
	assert.Len(t, items, 3)
	assert.Len(t, s.Parked(), 3, "an unknown state stays on the list")
}

func TestAppendFilesIntoOneOpenItemOfAKey(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	api := Item{Text: "Minor review findings: api", Key: "k:/x/api", By: "zmina"}

	_, err := s.Add(Item{Text: "rotate the deploy key"}, now)
	require.NoError(t, err)

	it, n, err := s.Append(api, []string{"- T-1 a.go:1 — x", "- T-1 a.go:2 — y", "- T-1 a.go:1 — x"}, now)
	require.NoError(t, err)
	assert.Equal(t, 2, n, "a line twice in one call is added once")
	assert.Equal(t, "L-2", it.ID)
	assert.Equal(t, "Minor review findings: api\n- T-1 a.go:1 — x\n- T-1 a.go:2 — y", it.Text)
	assert.Equal(t, Parked, it.State)
	assert.Equal(t, "k:/x/api", it.Key)

	later := now.Add(time.Hour)
	it, n, err = s.Append(api, []string{"- T-1 a.go:2 — y", "- T-3 b.go:9 — z"}, later)
	require.NoError(t, err)
	assert.Equal(t, 1, n, "a line the item has is not added again")
	assert.Equal(t, "L-2", it.ID)
	assert.Equal(t, now, it.Created)
	assert.Equal(t, later, it.Updated)

	got, err := s.Get("L-2")
	require.NoError(t, err)
	assert.Equal(t, "Minor review findings: api\n- T-1 a.go:1 — x\n- T-1 a.go:2 — y\n- T-3 b.go:9 — z", got.Text)
	assert.Len(t, s.Parked(), 2, "one item for the key")

	_, n, err = s.Append(api, []string{"- T-3 b.go:9 — z"}, later.Add(time.Hour))
	require.NoError(t, err)
	assert.Zero(t, n)

	got, _ = s.Get("L-2")
	assert.Equal(t, later, got.Updated, "nothing added writes nothing")

	web, _, err := s.Append(Item{Text: "Minor review findings: web", Key: "k:/x/web"}, []string{"- T-5 c.go:1 — w"}, now)
	require.NoError(t, err)
	assert.Equal(t, "L-3", web.ID, "another key has an item of its own")
}

func TestAppendNeverReusesAClosedItem(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	api := Item{Text: "Minor review findings: api", Key: "k"}

	for i, st := range []State{Dropped, Done, Taken} {
		first, _, err := s.Append(api, []string{"- T-1 a.go:1 — x"}, now)
		require.NoError(t, err)

		_, err = s.Close(first.ID, st, "", now)
		require.NoError(t, err)

		again, n, err := s.Append(api, []string{"- T-1 a.go:1 — x"}, now)
		require.NoError(t, err)
		assert.Equal(t, 1, n, "the closed item has nothing to dedupe against")
		assert.NotEqual(t, first.ID, again.ID, st)
		assert.Equal(t, "L-"+strconv.Itoa(i+2), again.ID, "the next one is open, and what the next round closes")

		kept, err := s.Get(first.ID)
		require.NoError(t, err)
		assert.Equal(t, st, kept.State, "the closed item stays as it was closed")
	}

	_, _, err := s.Append(Item{Text: "t"}, []string{"x"}, now)
	assert.ErrorContains(t, err, "needs a key")
}
