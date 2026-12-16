package cmd

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A command that queues a line leaves its card, written with the state under the lock it holds, and queue ls shows who
// wrote the line and when.
func TestSendWhenIdleWritesACardAndQueueLsShowsIt(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	_, _, err := zm(t, file, "send", "dev", "--when-idle", "look at the build")
	require.NoError(t, err)

	c, err := crew.Load(file)
	require.NoError(t, err)

	cards := shift.ReadCards(c.Layout(), "dev")
	require.Len(t, cards, 1)
	assert.Equal(t, "owner", cards[0].From, "the hand at a shell is the owner")
	assert.False(t, cards[0].Written.IsZero())
	assert.Contains(t, cards[0].Head, "look at the build")

	out, _, err := zm(t, file, "queue", "ls")
	require.NoError(t, err)
	assert.Regexp(t, `(?m)^  inbox +look at the build.*\n {6}from owner \d\d-\d\d \d\d:\d\d$`, out)
}

// The daily retention pass prunes the cards of a role nothing has written to lately: a card finished more than a week ago
// goes, one in play stays; a dry run lists it and writes nothing.
func TestRetentionPrunesTheDeliveryCards(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	now := time.Now()

	writeCards(t, file, "dev",
		shift.Card{ID: "in-000000000001", Closed: &shift.CardClosed{At: now.Add(-8 * 24 * time.Hour), How: shift.ClosedLanded}},
		shift.Card{ID: "in-000000000002", Written: now.Add(-time.Hour)})

	c, err := crew.Load(file)
	require.NoError(t, err)

	out, _, err := zm(t, file, "retention", "--dry-run")
	require.NoError(t, err)
	assert.Contains(t, out, "delivery cards (1 cards, fetches or set-aside files past their keep or over the cap)")
	assert.Len(t, shift.ReadCards(c.Layout(), "dev"), 2, "a dry run writes nothing")

	out, _, err = zm(t, file, "retention")
	require.NoError(t, err)
	assert.Contains(t, out, "delivery cards 1")

	cards := shift.ReadCards(c.Layout(), "dev")
	require.Len(t, cards, 1)
	assert.Equal(t, "in-000000000002", cards[0].ID)
}

// The pass also removes the card files moved aside as corrupt once they are over a week old, and the card file of a role
// that is no longer in the crew once every card in it is past its keep; a copy of a role in the crew (dev#2) is in it.
func TestRetentionRemovesAsideCardFilesAndFilesOfRolesGone(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	now := time.Now()

	c, err := crew.Load(file)
	require.NoError(t, err)

	old := now.Add(-9 * 24 * time.Hour)
	closed := shift.Card{ID: "in-000000000001", Closed: &shift.CardClosed{At: old, How: shift.ClosedLanded}}

	writeCards(t, file, "ghost", closed)
	writeCards(t, file, "dev#2", shift.Card{ID: "in-000000000002", Written: old})
	writeCards(t, file, "dev", shift.Card{ID: "in-000000000003", Written: now})

	dir := c.Layout().Delivery()
	aside := filepath.Join(dir, "dev.json.broken-"+old.Format("20060102-150405"))
	fresh := filepath.Join(dir, "dev.json.broken-"+now.Format("20060102-150405"))
	require.NoError(t, os.WriteFile(aside, []byte("{"), 0o600))
	require.NoError(t, os.WriteFile(fresh, []byte("{"), 0o600))

	out, _, err := zm(t, file, "retention", "--dry-run")
	require.NoError(t, err)
	assert.Contains(t, out, "delivery cards (2 cards, fetches or set-aside files past their keep or over the cap)")
	assert.FileExists(t, aside, "a dry run removes nothing")

	_, _, err = zm(t, file, "retention")
	require.NoError(t, err)

	assert.NoFileExists(t, aside)
	assert.FileExists(t, fresh)
	assert.NoFileExists(t, c.Layout().DeliveryCards("ghost"), "a role gone, every card past its keep")
	assert.FileExists(t, c.Layout().DeliveryCards("dev#2"), "a copy of a role in the crew")
	assert.FileExists(t, c.Layout().DeliveryCards("dev"))
}
