package space

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseRefs(t *testing.T) {
	rev := strings.Repeat("3f", 20)

	refs, err := ParseRefs("figures in space:acme@" + rev + ":web/analysis/x.csv. And again (space:acme@" + rev +
		":web/analysis/x.csv), plus `space:acme@3f2a9c1:common/b c` and a workspace:acme@" + rev + ":web/y.csv")
	require.NoError(t, err)
	require.Len(t, refs, 2, "each once; workspace: names nothing; a path ends at a blank")
	assert.Equal(t, Ref{Org: "acme", Rev: rev, Path: "web/analysis/x.csv"}, refs[0])
	assert.True(t, refs[0].Full())
	assert.Equal(t, Ref{Org: "acme", Rev: "3f2a9c1", Path: "common/b"}, refs[1])
	assert.False(t, refs[1].Full())
	assert.Equal(t, "space:acme@3f2a9c1:common/b", refs[1].String())

	none, err := ParseRefs("disk space: low; space:nothing here; mail me@space:x")
	require.NoError(t, err)
	assert.Empty(t, none)

	for text, why := range map[string]string{
		"space:Acme!@" + rev + ":web/x":            "not an organization's name",
		"space:acme@xyz1234:web/x":                 "is not a revision",
		"space:acme@3f2a9c:web/x":                  "too short",
		"space:acme@" + rev + ":x":                 "a file sits on a shelf",
		"space:acme@" + rev + ":web/../x":          "no '.' or '..'",
		"space:acme@" + rev + ":web/.git/x":        ".git",
		"space:acme@" + rev + rev + rev + ":web/x": "is not a revision",
	} {
		_, err := ParseRefs("see " + text)

		var re *RefError
		require.ErrorAs(t, err, &re, text)
		assert.Contains(t, err.Error(), why, text)
	}
}

// refCopy is a copy of acme whose log holds revs, oldest first, each putting the paths given, and whose head is head.
func refCopy(t *testing.T, head string, revs ...Revision) Org {
	t.Helper()

	o := Open(t.TempDir(), "acme")
	require.NoError(t, os.MkdirAll(o.Dir, 0o700))

	var b strings.Builder

	for _, r := range revs {
		raw, err := json.Marshal(r)
		require.NoError(t, err)
		b.Write(raw)
		b.WriteByte('\n')
	}

	require.NoError(t, os.WriteFile(filepath.Join(o.Dir, logFile), []byte(b.String()), 0o600))

	if head != "" {
		require.NoError(t, o.writeHead(Head{V: 1, Rev: head}))
	}

	return o
}

func TestCopyHoldsAndFindsARevision(t *testing.T) {
	r1, r2, r3 := "aaaa111"+strings.Repeat("0", 33), "aaaa222"+strings.Repeat("0", 33), "bbbb333"+strings.Repeat("0", 33)
	revs := []Revision{
		{Rev: r1, Items: []Item{{Action: ActionPut, Path: "web/a.csv", SHA256: strings.Repeat("e", 64), Size: 3}}},
		{Rev: r2, Parent: r1, Items: []Item{{Action: ActionMv, From: "web/a.csv", Path: "web/b.csv"}}},
		{Rev: r3, Parent: r2, Items: []Item{{Action: ActionRm, Path: "web/b.csv"}}},
	}

	// The log is written before the head: a revision after the head is not the copy's yet.
	o := refCopy(t, r2, revs...)

	for rev, want := range map[string]bool{r1: true, r2: true, r3: false, "aaaa111": false} {
		ok, head, err := o.Holds(rev)
		require.NoError(t, err)
		assert.Equal(t, want, ok, rev)
		assert.Equal(t, r2, head.Rev)
	}

	got, at, err := o.Find("aaaa111", "web/a.csv")
	require.NoError(t, err)
	assert.Equal(t, r1, got.Rev)
	assert.True(t, at)

	got, at, err = o.Find(r2, "web/a.csv")
	require.NoError(t, err)
	assert.Equal(t, r2, got.Rev)
	assert.False(t, at, "moved away at r2")

	_, at, err = o.Find(r2, "web/b.csv")
	require.NoError(t, err)
	assert.True(t, at)

	// At follows the content: what was put at r1 is what r2 moved.
	f, at, err := o.At(r2, "web/b.csv")
	require.NoError(t, err)
	assert.True(t, at)
	assert.Equal(t, File{Path: "web/b.csv", Size: 3, SHA256: strings.Repeat("e", 64)}, f)

	_, at, err = o.At(r2, "web/a.csv")
	require.NoError(t, err)
	assert.False(t, at)

	_, _, err = o.At("aaaa111", "web/a.csv")
	require.ErrorIs(t, err, ErrNoRevision, "a revision named whole only")

	_, err = o.Pin(Ref{Org: "acme", Rev: r2, Path: "web/a.csv"}, DefaultBudget)
	require.ErrorIs(t, err, ErrNoFile)

	_, _, err = o.Find("aaaa", "web/a.csv")
	require.ErrorContains(t, err, "both start so")

	_, _, err = o.Find("bbbb333", "web/b.csv")
	require.ErrorIs(t, err, ErrNoRevision, "after the head")

	// Never refreshed, or a head its log does not list: no revision is held.
	for _, o := range []Org{refCopy(t, "", revs...), refCopy(t, strings.Repeat("c", 40), revs...)} {
		ok, _, err := o.Holds(r1)
		require.NoError(t, err)
		assert.False(t, ok)

		_, _, err = o.Find(r1, "web/a.csv")
		assert.True(t, errors.Is(err, ErrNoRevision))
	}
}
