package crew

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rank: is none unless the file writes it; a whole number from 1 is read as it is written.
func TestRankKey(t *testing.T) {
	c, err := Load(write(t, loopRoles))
	require.NoError(t, err)
	assert.Equal(t, Rank(0), c.Rank)
	assert.Equal(t, "none", c.Rank.String())

	c, err = Load(write(t, "rank: 2\n"+loopRoles))
	require.NoError(t, err)
	assert.Empty(t, c.Warnings)
	assert.Equal(t, Rank(2), c.Rank)
	assert.Equal(t, "2", c.Rank.String())
}

// A rank that is no whole number from 1 fails the load: a rank misread would put a crew where the owner did not.
func TestRankRefusesWhatItCannotRead(t *testing.T) {
	for _, body := range []string{"rank: 0\n", "rank: -1\n", "rank: high\n", "rank: 1.5\n", "rank: [1]\n", "rank: {a: 1}\n"} {
		_, err := Load(write(t, body+"\n"+loopRoles))
		assert.ErrorContains(t, err, "want a whole number from 1", body)
	}
}

// RankChange names a change of rank: between two files, and only that.
func TestRankChange(t *testing.T) {
	was := []byte("rank: 1\n" + loopRoles)

	assert.Empty(t, RankChange(was, []byte("rank: 1\nrules: {accept: shadow}\n"+loopRoles)), "another key is no change of rank")
	assert.Empty(t, RankChange([]byte(loopRoles), []byte(loopRoles)))
	assert.Equal(t, "it changes rank: 1 to 3", RankChange(was, []byte("rank: 3\n"+loopRoles)))
	assert.Equal(t, "it changes rank: none to 1", RankChange([]byte(loopRoles), was))
	assert.Equal(t, "it changes rank: 1 to none", RankChange(was, []byte(loopRoles)))
	assert.Equal(t, "it may change rank: (one of the files does not read)", RankChange(was, []byte("rank: first\n")))
}

// A seat edit naming rank: or rules: is refused before the role is looked up, so it reaches neither the crew nor a role of that name.
func TestSeatSetRefusesTheOwnersCrewKeys(t *testing.T) {
	path := write(t, "rank: 1\n"+loopRoles)

	e, err := Open(path)
	require.NoError(t, err)

	for _, key := range []string{"rank", "rules"} {
		for _, name := range []string{"dev", "acme"} {
			err := e.Set(name, map[string]string{key: "2"})
			assert.ErrorContains(t, err, key+": is a key of the crew, not of a role, and the owner's alone", name)
		}
	}

	raw, err := e.Bytes()
	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(string(raw), "rank:"))
	assert.NotContains(t, string(raw), "rank: 2")
}
