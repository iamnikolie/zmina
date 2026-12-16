package cockpit_test

import (
	"testing"

	"github.com/iamnikolie/zmina/internal/cli/cockpit"
	"github.com/iamnikolie/zmina/internal/plain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTheOwnersTextIsMadeOnceForEachVersionOfARecord(t *testing.T) {
	path, c := cockpit.PlainCrew(t)

	_, _, err := zm(t, path, "work", "new", "--title", "Old branches go away", "--why", "the owner asked",
		"--done-when", "a closed work leaves no branch")
	require.NoError(t, err)

	var prompts []string
	cockpit.FakePlainSeat(t, &prompts, true)

	out, _, err := zm(t, path, "plain", "index", "--dry-run")
	require.NoError(t, err)
	assert.Contains(t, out, "work W-1")
	assert.Empty(t, prompts, "a dry run runs no model")

	out, _, err = zm(t, path, "plain", "index")
	require.NoError(t, err)
	assert.Contains(t, out, "work W-1: made")

	e, ok := cockpit.PlainStore(c).Get(plain.Work, "W-1")
	require.True(t, ok)
	assert.Equal(t, "Старые ветки убираются сами", e.Gets, "the answer with an id was refused and asked again")
	assert.Equal(t, "ru", e.Lang, "the crew's owner_lang")
	require.Len(t, e.Checks, 1)
	assert.Contains(t, e.Checks[0].EARS, "shall")
	require.GreaterOrEqual(t, len(prompts), 2)
	assert.Contains(t, prompts[1], "Your last answer was refused: gets: it names an id (T-12)")
	assert.Contains(t, prompts[0], `"ru"`)
	assert.Contains(t, prompts[0], "are teams, not servers")
	assert.NotContains(t, prompts[0], "%!", "the head is filled")

	n := len(prompts)
	out, _, err = zm(t, path, "plain", "index")
	require.NoError(t, err)
	assert.Contains(t, out, "nothing to say")
	assert.Len(t, prompts, n, "made once")

	_, _, err = zm(t, path, "work", "set", "W-1", "--done-when", "every branch has a work")
	require.NoError(t, err)

	out, _, err = zm(t, path, "plain", "index")
	require.NoError(t, err)
	assert.Contains(t, out, "work W-1: made", "the record changed: made again")

	require.NoError(t, cockpit.WriteUISettings(cockpit.UISettings{Lang: "en"}))
	out, _, err = zm(t, path, "plain", "index", "--dry-run")
	require.NoError(t, err)
	assert.Contains(t, out, "work W-1", "another language: made again")
	assert.Contains(t, out, "to make in en")

	out, _, err = zm(t, path, "plain", "index", "--dry-run", "W-9")
	require.NoError(t, err)
	assert.Contains(t, out, "nothing to say", "only the records named")

	show, _, err := zm(t, path, "plain", "show", "w-1")
	require.NoError(t, err)
	assert.Contains(t, show, `"gets"`)
}

func TestThePlainTextStopsAtTheDaysCap(t *testing.T) {
	path, _ := cockpit.PlainCrew(t)

	for _, title := range []string{"One", "Two", "Three"} {
		_, _, err := zm(t, path, "work", "new", "--title", title, "--why", "asked", "--done-when", "it is there")
		require.NoError(t, err)
	}

	limit := 0.015
	require.NoError(t, cockpit.WriteUISettings(cockpit.UISettings{PlainCap: &limit}))

	var prompts []string
	cockpit.FakePlainSeat(t, &prompts, false)

	out, _, err := zm(t, path, "plain", "index")
	require.NoError(t, err)
	assert.Contains(t, out, "the day's cap is reached")
	assert.Len(t, prompts, 2, "two calls of a cent each reach a cap of a cent and a half")
}
