package coord

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/stretchr/testify/require"
)

func TestCoordWorkOfferDeadlineAndRecovery(t *testing.T) {
	a := Ledger("east/app", "new", instant, nil, []work.Work{{ID: "W-1", State: work.Waiting, Wait: &work.Wait{On: work.OnWork, What: "west/api/W-1"}}})
	b := Ledger("west/api", "new", instant, nil, []work.Work{{ID: "W-1", State: work.Going}})
	scope := twoPlaces(a, b)
	offer := Action{Kind: "offer", Key: "notes", Local: a.Place, Other: b.Place, Source: "W-1", Deliver: "release notes", Criterion: "release listed", By: instant.Add(time.Hour)}
	entry, fresh, err := scope.Plan(offer, instant)
	require.NoError(t, err)
	require.True(t, fresh)
	dir := t.TempDir()
	require.False(t, crew.NewCrewKey("agreements"))
	require.NoError(t, entry.Save(dir, a.Place))
	require.ErrorIs(t, entry.Save(dir, a.Place), os.ErrExist)
	// Restart with only the files on disk.
	a.Agreements, err = Entries(dir, a.Place)
	require.NoError(t, err)
	scope = twoPlaces(a, b)
	old, fresh, err := scope.Plan(offer, instant)
	require.NoError(t, err)
	require.False(t, fresh)
	require.Equal(t, entry, old)
	require.True(t, scope.Agreements(instant.Add(2 * time.Hour))[0].Overdue)
	sign := Action{Kind: "sign", Key: offer.Key, Local: b.Place, Other: a.Place, Digest: entry.Digest}
	_, _, err = scope.Plan(sign, instant.Add(Fresh+time.Second))
	require.ErrorContains(t, err, "stale")
	b.Problems = []string{"unreadable"}
	_, _, err = twoPlaces(a, b).Plan(sign, instant)
	require.Error(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "agreements", entry.file()), []byte("{"), 0600))
	_, err = Entries(dir, a.Place)
	require.ErrorContains(t, err, "unreadable")
	link := t.TempDir()
	require.NoError(t, os.Symlink(dir, filepath.Join(link, "agreements")))
	require.Error(t, entry.Save(link, a.Place))
}
