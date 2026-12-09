package cmd

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A role keeps the face it was given first, its copies share it, a collision inside a crew takes the next free one, and
// the faces given are kept across runs.
func TestFacesAreGivenOnceAndKept(t *testing.T) {
	dir := t.TempDir()
	old := uiFacesPath
	uiFacesPath = func() string { return filepath.Join(dir, "faces.json") }

	t.Cleanup(func() { uiFacesPath = old })

	f := uiFaces{"office": {"lead": faceFor("dev")}}
	require.True(t, f.give([]uiSeat{{At: "office", Role: "dev#2"}, {At: "office", Role: "dev"}}))
	assert.Equal(t, faceFor("dev")%faceCount+1, f["office"]["dev"], "its own face is taken in the crew: the next free one")
	assert.Len(t, f["office"], 2, "dev#2 is dev: one face for both")
	assert.False(t, f.give([]uiSeat{{At: "office", Role: "dev#3"}}), "a new copy of a role with a face: nothing new to give")

	b := uiBoard{Seats: []uiSeat{{At: "office", Role: "lead"}}, Busy: []uiBusy{{At: "office", Role: "lead"}}}
	withFaces(&b)
	require.NotZero(t, b.Seats[0].Face)
	assert.Equal(t, b.Seats[0].Face, b.Busy[0].Face)

	again := uiBoard{Seats: []uiSeat{{At: "office", Role: "dev"}, {At: "office", Role: "lead"}, {At: "office", Role: "dev#4"}}}
	withFaces(&again)
	assert.Equal(t, b.Seats[0].Face, again.Seats[1].Face, "kept from the first run")
	assert.NotEqual(t, again.Seats[0].Face, again.Seats[1].Face)
	assert.Equal(t, again.Seats[0].Face, again.Seats[2].Face, "a copy wears its role's face")
}
