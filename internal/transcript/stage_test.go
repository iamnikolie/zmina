package transcript

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func transferOf(data []byte) Transfer {
	return Transfer{ID: "tr-0123456789ab", Session: sid, Sum: Sum(data), Size: int64(len(data)), From: "alpha", Role: "analyst"}
}

// Chunks gather in order; one that does not start where the copy ends writes nothing and says where it ends; the whole is read back
// checked; once finished, a chunk sent again is answered with the receipt.
func TestStageGathersChunksInOrder(t *testing.T) {
	s := Stage{Dir: t.TempDir()}
	data := bytes.Repeat([]byte("abcdefgh"), 100)
	tr := transferOf(data)

	have, done, err := s.Put(tr, 0, data[:300])
	require.NoError(t, err)
	assert.Nil(t, done)
	assert.Equal(t, int64(300), have)

	have, _, err = s.Put(tr, 500, data[500:600])
	require.NoError(t, err)
	assert.Equal(t, int64(300), have, "a chunk past the copy's end is not written")

	have, _, err = s.Put(tr, 0, data[:300])
	require.NoError(t, err)
	assert.Equal(t, int64(300), have, "a chunk sent twice is not written twice")

	have, _, err = s.Put(tr, 300, data[300:])
	require.NoError(t, err)
	assert.Equal(t, tr.Size, have)

	got, err := s.Data(tr)
	require.NoError(t, err)
	assert.Equal(t, data, got)

	_, err = s.Finish(tr, Placed{Session: sid, Path: "/ns/projects/p/" + sid + ".jsonl"}, time.Now())
	require.NoError(t, err)

	have, done, err = s.Put(tr, 0, data[:10])
	require.NoError(t, err)
	require.NotNil(t, done)
	assert.Equal(t, tr.Size, have)
	assert.Equal(t, "/ns/projects/p/"+sid+".jsonl", done.Placed.Path)

	_, err = os.Stat(filepath.Join(s.Dir, tr.ID+".part"))
	assert.ErrorIs(t, err, os.ErrNotExist, "the chunks go once it is placed")
}

// A transfer over Max, or a chunk past the size the first gave, is refused before a byte is written; a chunk that says another sum,
// size or conversation than the first is refused; a whole that does not match its sum is let go, to be sent again from the start.
func TestStageRefuses(t *testing.T) {
	s := Stage{Dir: t.TempDir()}
	data := []byte("0123456789")
	tr := transferOf(data)

	over := tr
	over.Size = Max + 1
	_, _, err := s.Put(over, 0, []byte("x"))
	require.ErrorContains(t, err, "travel")

	_, _, err = s.Put(tr, 5, []byte("0123456789"))
	require.ErrorContains(t, err, "past")

	bad := tr
	bad.ID = "../x"
	_, _, err = s.Put(bad, 0, data)
	require.ErrorContains(t, err, "tr- and twelve hex digits")

	entries, err := os.ReadDir(s.Dir)
	if err == nil {
		assert.Empty(t, entries, "nothing written for a refused chunk")
	}

	_, _, err = s.Put(tr, 0, data[:4])
	require.NoError(t, err)

	other := tr
	other.Sum = Sum([]byte("another"))
	_, _, err = s.Put(other, 4, data[4:])
	require.ErrorContains(t, err, "another conversation, sum or size")

	wrong := []byte("012345678X")
	_, _, err = s.Put(tr, 4, wrong[4:])
	require.NoError(t, err)

	_, err = s.Data(tr)
	require.ErrorContains(t, err, "do not match")

	have, _, err := s.Put(tr, 0, data)
	require.NoError(t, err)
	assert.Equal(t, tr.Size, have, "sent again from the start, it is whole")

	got, err := s.Data(tr)
	require.NoError(t, err)
	assert.Equal(t, data, got)
}

// The chunks of a transfer nobody went on with for a day go when a new transfer begins.
func TestStageClearsTransfersLeftForADay(t *testing.T) {
	s := Stage{Dir: t.TempDir()}
	old := transferOf([]byte("old one"))
	old.ID = "tr-aaaaaaaaaaaa"

	_, _, err := s.Put(old, 0, []byte("old"))
	require.NoError(t, err)

	long := time.Now().Add(-2 * partKeep)
	for _, ext := range []string{".part", ".json"} {
		require.NoError(t, os.Chtimes(filepath.Join(s.Dir, old.ID+ext), long, long))
	}

	_, _, err = s.Put(transferOf([]byte("new one")), 0, []byte("new"))
	require.NoError(t, err)

	_, err = os.Stat(filepath.Join(s.Dir, old.ID+".part"))
	assert.ErrorIs(t, err, os.ErrNotExist)
}
