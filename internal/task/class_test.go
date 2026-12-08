package task

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseClass(t *testing.T) {
	for _, c := range Classes {
		got, err := ParseClass(string(c))
		require.NoError(t, err)
		assert.Equal(t, c, got)
	}

	_, err := ParseClass("low")
	assert.ErrorContains(t, err, "one of urgent, normal, background")

	_, err = ParseClass("")
	assert.Error(t, err)
}

// A task with no class has its default: background for a scout's task and a scheduled run, normal for the rest; one it keeps
// wins; one this zmina does not know is normal.
func TestClassOf(t *testing.T) {
	assert.Equal(t, Normal, Task{}.ClassOf())
	assert.Equal(t, Normal, Task{By: "dispatcher"}.ClassOf())
	assert.Equal(t, Background, Task{By: "schedule"}.ClassOf())
	assert.Equal(t, Background, Task{Scout: &Scout{Watch: "errs"}}.ClassOf())
	assert.Equal(t, Urgent, Task{Scout: &Scout{Watch: "errs"}, Class: Urgent}.ClassOf())
	assert.Equal(t, Background, Task{Class: Background}.ClassOf())
	assert.Equal(t, Normal, Task{Class: "someday", By: "schedule"}.ClassOf(), "a class of a newer zmina reads as normal")

	assert.Less(t, Urgent.Rank(), Normal.Rank())
	assert.Less(t, Normal.Rank(), Background.Rank())
	assert.Equal(t, Normal.Rank(), Class("someday").Rank())
}

// A task file with no class reads, and one written without a class keeps none: old files stay as they were.
func TestClassIsOptionalInTheFile(t *testing.T) {
	var old Task
	require.NoError(t, json.Unmarshal([]byte(`{"id":"T-1","role":"dev","asked":"x","state":"open"}`), &old))
	assert.Empty(t, old.Class)

	raw, err := json.Marshal(old)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "class")

	old.Class = Urgent
	raw, err = json.Marshal(old)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"class":"urgent"`)
}

// Paced tasks go again the most valuable class first, then the one waiting longest.
func TestPacedOrder(t *testing.T) {
	at := time.Date(2030, 1, 8, 12, 0, 0, 0, time.UTC)
	paced := func(id string, class Class, as Class, since time.Duration) Task {
		return Task{ID: id, Class: class, State: Waiting, On: PacedOn, Paced: &Paced{Since: at.Add(since), As: as}}
	}

	all := []Task{
		paced("T-1", Background, "", 0),
		paced("T-2", Normal, Background, -time.Hour),
		paced("T-3", Normal, "", time.Hour),
		paced("T-4", Urgent, Background, 2*time.Hour),
		paced("T-5", Normal, "", time.Hour),
	}
	slices.SortFunc(all, PacedOrder)

	var ids []string
	for _, x := range all {
		ids = append(ids, x.ID)
	}

	assert.Equal(t, []string{"T-4", "T-3", "T-5", "T-2", "T-1"}, ids)
}
