package space

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func putOp(paths ...string) (Operation, map[string][]byte) {
	op := Operation{V: Version, OpID: NewOpID(), Org: "acme"}
	blobs := map[string][]byte{}

	for _, p := range paths {
		b := []byte("content of " + p)
		blobs[Sum(b)] = b
		op.Items = append(op.Items, Item{Action: ActionPut, Path: p, SHA256: Sum(b), Size: int64(len(b))})
	}

	return op, blobs
}

func TestOperationRoundTripsStrictly(t *testing.T) {
	op, _ := putOp("web/a.csv")
	op.Items = append(op.Items, Item{Action: ActionMv, From: "web/b", Path: "common/b"}, Item{Action: ActionRm, Path: "web/c"})

	raw, err := op.Encode()
	require.NoError(t, err)

	back, err := Decode(raw)
	require.NoError(t, err)
	assert.Equal(t, op, back)

	for name, bad := range map[string]string{
		"other v":       `{"v":2,"op_id":"` + op.OpID + `","org":"acme","base_rev":"","items":[]}`,
		"no v":          `{"op_id":"` + op.OpID + `"}`,
		"unknown field": strings.Replace(string(raw), `"v":1,`, `"v":1,"role":"dev",`, 1),
		"no base_rev":   strings.Replace(string(raw), `"base_rev":"",`, ``, 1),
		"trailing":      string(raw) + "{}",
		"bad path":      strings.Replace(string(raw), "web/a.csv", "web/../a.csv", 1),
	} {
		_, err := Decode([]byte(bad))
		assert.Error(t, err, name)
	}
}

func TestOperationCheck(t *testing.T) {
	op, _ := putOp("web/a", "web/A")
	assert.ErrorContains(t, op.Check(), "same path")

	op, _ = putOp("web/a")
	op.Items = append(op.Items, Item{Action: ActionMv, From: "web/a", Path: "web/b"})
	assert.ErrorContains(t, op.Check(), "same path")

	op, _ = putOp("web/a")
	op.Items[0].SHA256 = "nothex"
	assert.ErrorContains(t, op.Check(), "sha256")

	op, _ = putOp("web/a")
	op.Items[0].Size = MaxFile + 1
	assert.ErrorContains(t, op.Check(), "at most 20 MiB")

	op, _ = putOp("web/a")
	op.OpID = "../x"
	assert.ErrorContains(t, op.Check(), "32 hex")

	op, _ = putOp("web/a")
	op.BaseRev = "main"
	assert.ErrorContains(t, op.Check(), "not a revision")

	op.BaseRev = strings.Repeat("a", 40)
	assert.NoError(t, op.Check())

	assert.ErrorContains(t, Operation{V: 1, OpID: NewOpID(), Org: "acme"}.Check(), "no items")
}

func TestJournalAddReplaysTheSameAndRefusesAnother(t *testing.T) {
	j := Journal{Dir: filepath.Join(t.TempDir(), "pending")}
	op, blobs := putOp("web/a.csv", "common/b.md")

	e, replayed, err := j.Add(op, Meta{Crew: "web", Node: "alpha", Role: "dev"}, blobs)
	require.NoError(t, err)
	assert.False(t, replayed)
	assert.Equal(t, op, e.Op)
	assert.Equal(t, "dev", e.Meta.Role)

	for sum, want := range blobs {
		got, err := j.Blob(e, sum)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}

	again, replayed, err := j.Add(op, Meta{Crew: "web", Node: "alpha", Role: "dev"}, blobs)
	require.NoError(t, err)
	assert.True(t, replayed, "the same id and hash is one publication")
	assert.Equal(t, e.Meta.Hash, again.Meta.Hash)

	changed := op
	changed.Items = op.Items[:1]
	_, _, err = j.Add(changed, Meta{}, blobs)
	require.ErrorIs(t, err, ErrOpConflict)

	list, err := j.List()
	require.NoError(t, err)
	assert.Len(t, list, 1)
}

func TestJournalAddChecksContentAndWritesWhole(t *testing.T) {
	j := Journal{Dir: filepath.Join(t.TempDir(), "pending")}
	op, blobs := putOp("web/a.csv")

	for sum := range blobs {
		blobs[sum] = []byte("other bytes")
	}

	_, _, err := j.Add(op, Meta{}, blobs)
	require.ErrorContains(t, err, "is not the")

	_, _, err = j.Add(op, Meta{}, nil)
	require.ErrorContains(t, err, "no content")

	names, _ := os.ReadDir(j.Dir)
	assert.Empty(t, names, "a refused add leaves nothing, not even its staging")
}

func TestJournalSkipsStagingAndCountsIt(t *testing.T) {
	j := Journal{Dir: filepath.Join(t.TempDir(), "pending")}
	op, blobs := putOp("web/a.csv")

	_, _, err := j.Add(op, Meta{}, blobs)
	require.NoError(t, err)

	// A crash in the middle of a write leaves a hidden staging folder: never an entry, but counted.
	stage := filepath.Join(j.Dir, stagingDirPf+NewOpID()+"-1")
	require.NoError(t, os.MkdirAll(stage, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(stage, opFile), []byte("half"), 0o600))

	list, err := j.List()
	require.NoError(t, err)
	assert.Len(t, list, 1)

	journal, staging, err := j.Usage()
	require.NoError(t, err)
	assert.Equal(t, int64(4), staging)
	assert.Positive(t, journal)
}

func TestJournalRejectKeepsTheEntryAndItsOutcome(t *testing.T) {
	j := Journal{Dir: filepath.Join(t.TempDir(), "pending")}
	op, blobs := putOp("web/a.csv")

	_, _, err := j.Add(op, Meta{}, blobs)
	require.NoError(t, err)
	require.NoError(t, j.Reject(op.OpID, "shelf office/ is office's"))

	list, err := j.List()
	require.NoError(t, err)
	assert.Empty(t, list)

	rej, err := j.Rejected()
	require.NoError(t, err)
	require.Len(t, rej, 1)
	assert.Equal(t, "shelf office/ is office's", rej[0].Rejected)

	for sum := range blobs {
		_, err := j.Blob(rej[0], sum)
		assert.NoError(t, err, "a refused publication keeps its content")
	}

	// A replay of a refused publication is that outcome again, never a second publication.
	e, replayed, err := j.Add(op, Meta{}, blobs)
	require.NoError(t, err)
	assert.True(t, replayed)
	assert.NotEmpty(t, e.Rejected)
}

func TestJournalRefusesATamperedEntry(t *testing.T) {
	j := Journal{Dir: filepath.Join(t.TempDir(), "pending")}
	op, blobs := putOp("web/a.csv")

	_, _, err := j.Add(op, Meta{}, blobs)
	require.NoError(t, err)

	other, _ := putOp("web/b.csv")
	other.OpID = op.OpID
	raw, err := other.Encode()
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(j.Dir, op.OpID, opFile), raw, 0o600))

	_, err = j.Get(op.OpID)
	assert.ErrorContains(t, err, "not the one its meta names")
}

// A Reject cut short after its reason is written and before the move: the entry no longer waits, and the next Reject
// finishes the move, keeping the first reason and the content.
func TestJournalRejectCutShortIsFinished(t *testing.T) {
	j := Journal{Dir: filepath.Join(t.TempDir(), "pending")}
	op, blobs := putOp("web/a.csv")

	_, _, err := j.Add(op, Meta{}, blobs)
	require.NoError(t, err)

	// A journal folder that takes no new folder makes the move fail after the reason is written.
	require.NoError(t, os.Chmod(j.Dir, 0o500))
	require.Error(t, j.Reject(op.OpID, "first reason"))
	require.NoError(t, os.Chmod(j.Dir, 0o700))

	list, err := j.List()
	require.NoError(t, err)
	assert.Empty(t, list, "a refused publication no longer waits, moved or not")

	rej, err := j.Rejected()
	require.NoError(t, err)
	require.Len(t, rej, 1)
	assert.Equal(t, "first reason", rej[0].Rejected)

	for sum := range blobs {
		_, err := j.Blob(rej[0], sum)
		require.NoError(t, err, "its content is read where it is")
	}

	require.NoError(t, j.Reject(op.OpID, "second reason"))

	assert.NoDirExists(t, filepath.Join(j.Dir, op.OpID))
	assert.DirExists(t, filepath.Join(j.Dir, rejectedDir, op.OpID))

	e, err := j.Get(op.OpID)
	require.NoError(t, err)
	assert.Equal(t, "first reason", e.Rejected)

	for sum := range blobs {
		_, err := j.Blob(e, sum)
		require.NoError(t, err)
	}

	require.NoError(t, j.Reject(op.OpID, "again"), "a moved publication stays as it is")
}
