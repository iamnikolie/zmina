package mesh

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A crew with no roaming role tells no roam key: the hello is the bytes it was.
func TestCrewHealthWithoutRoamIsTheOldBytes(t *testing.T) {
	raw, err := json.Marshal(CrewHealth{Crew: "ops", TickAge: 1, Held: []string{"dev"}})
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "roam")

	raw, err = json.Marshal(CrewHealth{Crew: "ops", TickAge: 1, Roam: []RoamHolder{{Role: "analyst", Holder: "beta", Epoch: 2, Hop: "hop-2"}}})
	require.NoError(t, err)
	assert.Equal(t, `{"crew":"ops","tick_age":1,"roam":[{"role":"analyst","holder":"beta","epoch":2,"hop":"hop-2"}]}`, string(raw))
}

// What a peer tells of its holder records is read only when plain, one record a role, heldMax at most.
func TestCrewHealthReadsRoamOnlyWhenPlain(t *testing.T) {
	got := readCrewHealth([]byte(`[{"crew":"ops","tick_age":1,"roam":[` +
		`{"role":"analyst","holder":"beta","epoch":2,"hop":"hop-2"},` +
		`{"role":"analyst","holder":"alpha","epoch":9},` +
		`{"role":"Bad Role","holder":"beta","epoch":1},` +
		`{"role":"qa","holder":"beta; rm","epoch":1},` +
		`{"role":"docs","holder":"beta","epoch":-1},` +
		`{"role":"ops","holder":"beta","epoch":1,"hop":"two words"},` +
		`{"role":"dev","holder":"gamma","epoch":0}]}]`))
	require.Len(t, got, 1)
	assert.Equal(t, []RoamHolder{{Role: "analyst", Holder: "beta", Epoch: 2, Hop: "hop-2"}, {Role: "dev", Holder: "gamma"}}, got[0].Roam)

	many := make([]RoamHolder, 0, 100)
	for i := range 100 {
		many = append(many, RoamHolder{Role: "r" + strconv.Itoa(i), Holder: "beta", Epoch: 1})
	}

	raw, err := json.Marshal([]CrewHealth{{Crew: "ops", Roam: many}})
	require.NoError(t, err)
	assert.Len(t, readCrewHealth(raw)[0].Roam, heldMax)
}

// A body may carry the writer's holder record of the role it is for, plain and of that role alone; it round-trips, and a
// body without one is the bytes it was.
func TestCrewBodyCarriesTheRecipientsHolderRecord(t *testing.T) {
	b := lineBody(t, "alpha-1", "dev", "analyst", "q")

	plain, err := EncodeCrewBody(b)
	require.NoError(t, err)
	assert.NotContains(t, plain, "roam")

	b.Roam = &RoamHolder{Role: "analyst", Holder: "beta", Epoch: 3, Hop: "hop-3"}
	require.NoError(t, b.Validate())

	body, err := EncodeCrewBody(b)
	require.NoError(t, err)

	got, err := DecodeCrewBody(body)
	require.NoError(t, err)
	require.NotNil(t, got.Roam)
	assert.Equal(t, *b.Roam, *got.Roam)

	for name, r := range map[string]RoamHolder{
		"another role":   {Role: "dev", Holder: "beta", Epoch: 3},
		"a bad holder":   {Role: "analyst", Holder: "beta/x", Epoch: 3},
		"a bad hop":      {Role: "analyst", Holder: "beta", Epoch: 3, Hop: "a b"},
		"a negative one": {Role: "analyst", Holder: "beta", Epoch: -1},
	} {
		b.Roam = &r
		require.Error(t, b.Validate(), name)

		bad, err := json.Marshal(r)
		require.NoError(t, err)

		raw := strings.Replace(body, `"roam":{"role":"analyst","holder":"beta","epoch":3,"hop":"hop-3"}`, `"roam":`+string(bad), 1)
		require.NotEqual(t, body, raw, name)

		_, err = DecodeCrewBody(raw)
		require.Error(t, err, name)
	}
}
