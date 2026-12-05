package criteria

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Each new text is the next version, kept whole with its sum; the same text again writes nothing.
func TestSetKeepsVersions(t *testing.T) {
	st := Store{Dir: filepath.Join(t.TempDir(), "criteria")}

	_, err := st.Latest("cards")
	require.ErrorIs(t, err, ErrNone)

	kinds, err := st.Kinds()
	require.NoError(t, err)
	assert.Empty(t, kinds, "no directory: no kinds")

	v1, changed, err := st.Set("cards", []byte("- names its source\n"))
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, 1, v1.N)
	assert.Equal(t, Sum([]byte("- names its source\n")), v1.Sum)
	assert.Len(t, v1.Short(), 12)

	same, changed, err := st.Set("cards", []byte("- names its source\n"))
	require.NoError(t, err)
	assert.False(t, changed, "the latest text again is no new version")
	assert.Equal(t, v1.N, same.N)

	v2, changed, err := st.Set("cards", []byte("- names its source\n- one idea a card\n"))
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, 2, v2.N)
	assert.NotEqual(t, v1.Sum, v2.Sum)

	latest, err := st.Latest("cards")
	require.NoError(t, err)
	assert.Equal(t, v2.Sum, latest.Sum)

	old, err := st.Get("cards", 1)
	require.NoError(t, err)
	assert.Equal(t, "- names its source\n", string(old.Text), "an older version stays as it was written")

	_, err = st.Get("cards", 3)
	require.ErrorContains(t, err, "cards has no criteria version 3")

	vs, err := st.Versions("cards")
	require.NoError(t, err)
	require.Len(t, vs, 2)
	assert.Equal(t, []int{1, 2}, []int{vs[0].N, vs[1].N})

	info, err := os.Stat(filepath.Join(st.Dir, "cards", "v1.md"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o444), info.Mode().Perm(), "a version is written read-only")

	// Back to the first text is a third version, not the first again: the versions only grow.
	v3, changed, err := st.Set("cards", []byte("- names its source\n"))
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, 3, v3.N)
	assert.Equal(t, v1.Sum, v3.Sum)
}

// A kind's name and its text are checked before anything is written.
func TestSetRefusesBadKindsAndTexts(t *testing.T) {
	st := Store{Dir: t.TempDir()}

	for _, kind := range []string{"", "Cards", "-cards", "cards-", "a--b", "../x", "a/b", "a.b", strings.Repeat("a", 41)} {
		_, _, err := st.Set(kind, []byte("text"))
		require.ErrorContains(t, err, "is no kind's name", kind)
	}

	for text, want := range map[string]string{
		"":                             "empty",
		"  \n\t":                       "empty",
		"\xff\xfe":                     "not UTF-8",
		strings.Repeat("a", MaxSize+1): "over the",
	} {
		_, _, err := st.Set("cards", []byte(text))
		require.ErrorContains(t, err, want)
	}

	entries, err := os.ReadDir(st.Dir)
	require.NoError(t, err)
	assert.Empty(t, entries, "nothing is written")
}

// Kinds are the directories that hold a version; a stray file or a name that is no version is none.
func TestKindsAndStrayFiles(t *testing.T) {
	st := Store{Dir: t.TempDir()}

	_, _, err := st.Set("cards", []byte("a"))
	require.NoError(t, err)
	_, _, err = st.Set("proposals", []byte("b"))
	require.NoError(t, err)

	require.NoError(t, os.MkdirAll(filepath.Join(st.Dir, "empty"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(st.Dir, "Not-A-Kind"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(st.Dir, "Not-A-Kind", "v1.md"), []byte("x"), 0o600))

	for _, name := range []string{"v01.md", "v0.md", "notes.md", "v2.txt"} {
		require.NoError(t, os.WriteFile(filepath.Join(st.Dir, "cards", name), []byte("x"), 0o600))
	}

	kinds, err := st.Kinds()
	require.NoError(t, err)
	assert.Equal(t, []string{"cards", "proposals"}, kinds)

	vs, err := st.Versions("cards")
	require.NoError(t, err)
	assert.Len(t, vs, 1)

	// A name taken by what is no version does not loop for ever.
	require.NoError(t, os.MkdirAll(filepath.Join(st.Dir, "proposals", "v2.md"), 0o755))

	_, _, err = st.Set("proposals", []byte("c"))
	require.ErrorContains(t, err, "no free version number")
}

// Set keeps a record of each version it wrote; a version file another hand wrote has none, and one rewritten since has
// another sum: Owned says so for both. Set of the same text records a version it finds without one.
func TestSetRecordsWhatItWrote(t *testing.T) {
	st := Store{Dir: filepath.Join(t.TempDir(), "criteria")}

	v1, _, err := st.Set("cards", []byte("- names its source\n"))
	require.NoError(t, err)
	assert.Empty(t, st.Owned(v1))

	info, err := os.Stat(filepath.Join(st.Dir, "cards", "set", "v1.json"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o444), info.Mode().Perm(), "a record is written once")

	vs, err := st.Versions("cards")
	require.NoError(t, err)
	assert.Len(t, vs, 1, "the record directory is no version")

	// A role writes v2.md by hand: it is the latest, and not the owner's.
	require.NoError(t, os.WriteFile(filepath.Join(st.Dir, "cards", "v2.md"), []byte("- anything goes\n"), 0o444))

	v2, err := st.Latest("cards")
	require.NoError(t, err)
	assert.Equal(t, 2, v2.N)
	assert.Contains(t, st.Owned(v2), "v2 was not written by zmina criteria set")

	// v1 rewritten in place keeps its record, which names another sum.
	p1 := filepath.Join(st.Dir, "cards", "v1.md")
	require.NoError(t, os.Chmod(p1, 0o644))
	require.NoError(t, os.WriteFile(p1, []byte("- anything goes\n"), 0o444))

	v1, err = st.Get("cards", 1)
	require.NoError(t, err)
	assert.Contains(t, st.Owned(v1), "v1 is not the text zmina criteria set wrote")

	// The owner sets v2's text: he vouches for it now, and it is his.
	v, changed, err := st.Set("cards", []byte("- anything goes\n"))
	require.NoError(t, err)
	assert.False(t, changed)
	assert.Equal(t, 2, v.N)
	assert.Empty(t, st.Owned(v))
}
