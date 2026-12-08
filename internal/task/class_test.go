package task

import (
	"encoding/json"
	"testing"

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
