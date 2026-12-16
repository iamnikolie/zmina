package messaging

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/alarm"
)

func TestRemindMoveOff(t *testing.T) {
	crewFile := testCrew(t, "")

	_, _, err := zm(t, crewFile, "remind", "tomorrow", "standup")
	require.NoError(t, err)

	out, _, err := zm(t, crewFile, "remind", "move", "1", "tomorrow", "11:30")
	require.NoError(t, err)
	assert.Contains(t, out, "R-1 · you · ")
	assert.Contains(t, out, "11:30")

	out, _, err = zm(t, crewFile, "remind", "off", "r-1")
	require.NoError(t, err)
	assert.Equal(t, "R-1 · off\n", out)

	_, _, err = zm(t, crewFile, "remind", "move", "1", "+1h")
	require.ErrorContains(t, err, "R-1 already off")
}

// remind ls leads with the alarm's words, clipped, and puts the id after them; --full keeps them whole; --json is the
// stored alarms as before.
func TestRemindLsWordsBeforeIds(t *testing.T) {
	crewFile := testCrew(t, "")
	long := "check the rollout " + strings.Repeat("and then look again ", 8) + "at the very end"

	_, _, err := zm(t, crewFile, "remind", "tomorrow", long)
	require.NoError(t, err)

	out, _, err := zm(t, crewFile, "remind", "ls")
	require.NoError(t, err)
	assert.Regexp(t, `^check the rollout and then look again[^\n]{20,}…\s+R-1\s+\w{3} \d+ \w{3} \d\d:\d\d \(in \d+h\)\s+you\s+remind\n$`, out)

	out, _, err = zm(t, crewFile, "remind", "ls", "--full")
	require.NoError(t, err)
	assert.Contains(t, out, "at the very end  ", "the whole text, the id after it")
	assert.Regexp(t, `at the very end\s+R-1\s`, out)

	text, _, err := zm(t, crewFile, "remind", "ls", "--json")
	require.NoError(t, err)

	var list []alarm.Alarm
	require.NoError(t, json.Unmarshal([]byte(text), &list))
	require.Len(t, list, 1)
	assert.Equal(t, "R-1", list[0].ID)
	assert.Equal(t, long, list[0].Text, "JSON keeps the stored text whole")
}
