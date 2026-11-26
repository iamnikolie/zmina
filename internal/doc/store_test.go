package doc

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/fsx"
)

var t0 = time.Date(2026, 11, 26, 15, 0, 0, 0, time.UTC)

func TestSaveKeepsEveryRevisionAndRefusesAStaleBase(t *testing.T) {
	st := Store{Dir: t.TempDir()}

	r1, changed, err := st.Save("acme-plan", "# Plan\n\nfirst\n", SaveOpts{By: "dev", Task: "T-1", At: t0})
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, 1, r1.N)
	assert.Equal(t, "Plan", r1.Title)
	assert.Len(t, r1.Rev, 64)

	_, _, err = st.Save("acme-plan", "# Plan\n\nsecond\n", SaveOpts{By: "dev", At: t0})
	var stale *StaleError
	require.ErrorAs(t, err, &stale, "an existing document needs the revision the text was written from")
	assert.Contains(t, err.Error(), "--base "+r1.Short())

	r2, changed, err := st.Save("acme-plan", "# Plan\n\nsecond\n", SaveOpts{Base: r1.Short(), By: "dev2", Note: "second", At: t0.Add(time.Minute)})
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, 2, r2.N)
	assert.Equal(t, r1.Rev, r2.Parent)

	_, _, err = st.Save("acme-plan", "# Plan\n\nthird\n", SaveOpts{Base: "1", By: "dev", At: t0})
	require.ErrorAs(t, err, &stale, "written from r1 while r2 is the latest")
	assert.Contains(t, err.Error(), "latest revision is 2")

	same, changed, err := st.Save("acme-plan", "# Plan\r\n\r\nsecond", SaveOpts{Base: "2", At: t0})
	require.NoError(t, err)
	assert.False(t, changed, "the same text, line ends aside, adds nothing")
	assert.Equal(t, 2, same.N)

	back, _, err := st.Save("acme-plan", "# Plan\n\nfirst\n", SaveOpts{Base: "r2", At: t0})
	require.NoError(t, err)
	assert.Equal(t, 3, back.N, "a text brought back is a new revision")
	assert.NotEqual(t, r1.Rev, back.Rev)

	forced, _, err := st.Save("acme-plan", "# Plan\n\nforced\n", SaveOpts{Force: true, At: t0})
	require.NoError(t, err)
	assert.Equal(t, 4, forced.N)

	log, err := st.Log("acme-plan")
	require.NoError(t, err)
	assert.Len(t, log, 4)

	got, err := st.Get("acme-plan", r2.Rev[:8])
	require.NoError(t, err)
	assert.Equal(t, "second", got.Note)

	_, err = st.Get("acme-plan", "9")
	assert.ErrorContains(t, err, "has no revision 9")

	_, err = st.Get("nothing", "")
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestSaveRefusesBadNamesAndEmptyText(t *testing.T) {
	st := Store{Dir: t.TempDir()}

	for _, name := range []string{"", "Upper", "../x", "a/b", "-x", "a b"} {
		_, _, err := st.Save(name, "x", SaveOpts{At: t0})
		assert.Error(t, err, name)
	}

	_, _, err := st.Save("ok", "  \n", SaveOpts{At: t0})
	assert.ErrorContains(t, err, "needs text")
}

func TestTwoSavesFromOneBaseOneWins(t *testing.T) {
	st := Store{Dir: t.TempDir()}

	r1, _, err := st.Save("race", "one\n", SaveOpts{At: t0})
	require.NoError(t, err)

	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
	)

	for i := range 8 {
		wg.Add(1)

		go func() {
			defer wg.Done()

			_, _, err := st.Save("race", "text "+string(rune('a'+i))+"\n", SaveOpts{Base: r1.Short(), At: t0})

			mu.Lock()
			errs = append(errs, err)
			mu.Unlock()
		}()
	}

	wg.Wait()

	won := 0

	for _, err := range errs {
		var stale *StaleError
		if err == nil {
			won++
		} else {
			assert.True(t, errors.As(err, &stale), err)
		}
	}

	assert.Equal(t, 1, won)

	log, err := st.Log("race")
	require.NoError(t, err)
	assert.Len(t, log, 2)
}

// What a page compares with comes from the one read of the log it shows: a mark recorded after that read, or one of
// another history, is no revision of it.
func TestSinceIsOfTheSameLog(t *testing.T) {
	st := Store{Dir: t.TempDir()}

	r1, _, _ := st.Save("d", "one\n", SaveOpts{At: t0})
	r2, _, _ := st.Save("d", "two\n", SaveOpts{Base: "1", At: t0})

	log, err := st.Log("d")
	require.NoError(t, err)

	cur, err := Find(log, "d", "")
	require.NoError(t, err)
	assert.Equal(t, r2, cur)

	assert.Nil(t, Since(log, cur, "", Seen{}), "never read")
	assert.Equal(t, &r1, Since(log, cur, "", Seen{N: 1, Rev: r1.Rev}))
	assert.Nil(t, Since(log, cur, "", Seen{N: 2, Rev: r2.Rev}), "read: no marks")
	assert.Nil(t, Since(log, cur, "", Seen{N: 1, Rev: "0000"}), "a mark of another history")
	assert.Equal(t, &r1, Since(log, cur, "1", Seen{N: 2, Rev: r2.Rev}), "?since names one")
	assert.Nil(t, Since(log, cur, "9", Seen{}), "?since names none")

	r3, _, _ := st.Save("d", "three\n", SaveOpts{Base: "2", At: t0})
	require.NoError(t, st.MarkSeen(r3, t0))

	seen, err := st.Seen("d")
	require.NoError(t, err)

	old, err := Find(log, "d", "1")
	require.NoError(t, err)
	assert.Nil(t, Since(log, old, "", seen), "a mark recorded after the log was read")
	assert.Nil(t, Since(log, cur, "", seen))

	_, err = Find(nil, "d", "")
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestSeenOnlyMovesForward(t *testing.T) {
	st := Store{Dir: t.TempDir()}

	r1, _, _ := st.Save("d", "one\n", SaveOpts{At: t0})
	r2, _, _ := st.Save("d", "two\n", SaveOpts{Base: "1", At: t0})

	s, err := st.Seen("d")
	require.NoError(t, err)
	assert.Zero(t, s.N)

	require.NoError(t, st.MarkSeen(r2, t0))
	require.NoError(t, st.MarkSeen(r1, t0))

	s, err = st.Seen("d")
	require.NoError(t, err)
	assert.Equal(t, 2, s.N)
}

// Two marks at once (two tabs, two processes): the older one, about to take its name when the newer one is recorded,
// does not undo it.
func TestSeenAtOnceDoesNotMoveBack(t *testing.T) {
	st := Store{Dir: t.TempDir()}

	r1, _, _ := st.Save("d", "one\n", SaveOpts{At: t0})
	r2, _, _ := st.Save("d", "two\n", SaveOpts{Base: "1", At: t0})

	paused, release := make(chan struct{}), make(chan struct{})

	fsx.BeforeCommit = func(tmp, path string) {
		if raw, _ := os.ReadFile(tmp); filepath.Base(path) == "seen.json" && strings.Contains(string(raw), `"n":1,`) {
			close(paused)
			<-release
		}
	}
	t.Cleanup(func() { fsx.BeforeCommit = nil })

	older, newer := make(chan error, 1), make(chan error, 1)

	go func() { older <- st.MarkSeen(r1, t0) }()

	<-paused

	go func() { newer <- st.MarkSeen(r2, t0) }()

	select {
	case err := <-newer:
		t.Fatalf("the newer mark was recorded while the older one held the document (%v)", err)
	case <-time.After(200 * time.Millisecond):
	}

	close(release)
	require.NoError(t, <-older)
	require.NoError(t, <-newer)

	s, err := st.Seen("d")
	require.NoError(t, err)
	assert.Equal(t, 2, s.N)
}

func TestDocsListsTheLatestFirstAndRefusesANewerFormat(t *testing.T) {
	st := Store{Dir: t.TempDir()}

	_, _, _ = st.Save("old", "old\n", SaveOpts{At: t0})
	_, _, _ = st.Save("new", "new\n", SaveOpts{At: t0.Add(time.Hour)})

	docs, err := st.Docs()
	require.NoError(t, err)
	require.Len(t, docs, 2)
	assert.Equal(t, "new", docs[0].Doc)

	raw, _ := json.Marshal(Revision{Version: recordVersion + 1, Doc: "old", N: 2})
	require.NoError(t, os.WriteFile(filepath.Join(st.Dir, "old", "revs", "0002.json"), raw, 0o600))

	_, err = st.Head("old")
	assert.ErrorContains(t, err, "newer zmina")

	none, err := Store{Dir: filepath.Join(t.TempDir(), "absent")}.Docs()
	require.NoError(t, err)
	assert.Empty(t, none)
}
