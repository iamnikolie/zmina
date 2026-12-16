package crewing

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSeatRemoteRefusesACopy(t *testing.T) {
	file := testCrew(t, "  dev:\n    remote_control: false\n")
	before := mustRead(t, file)
	_, _, err := zm(t, file, "seat", "remote", "dev#2", "on")
	assert.Error(t, err, "a copy name must not silently opt its whole role family in")
	assert.Equal(t, string(before), string(mustRead(t, file)))
}
func TestSeatRemoteKeepsCommentsAndWritesNothingOnError(t *testing.T) {
	file := testCrew(t, "  dev: # role comment\n    boot: hi # boot comment\n    remote_control: false # remote comment\n  cx:\n    runtime: codex\n")
	before := string(mustRead(t, file))
	_, _, err := zm(t, file, "seat", "remote", "dev", "on")
	require.NoError(t, err)
	after := string(mustRead(t, file))
	assert.Equal(t, strings.Replace(before, "remote_control: false # remote comment", "remote_control: true # remote comment", 1), after)
	_, _, err = zm(t, file, "seat", "remote", "dev", "on")
	require.NoError(t, err)
	assert.Equal(t, after, string(mustRead(t, file)))
	for _, args := range [][]string{{"missing", "on"}, {"cx", "on"}, {"dev", "wrong"}, {"dev#10", "on"}} {
		_, _, err = zm(t, file, append([]string{"seat", "remote"}, args...)...)
		require.Error(t, err)
		assert.Equal(t, after, string(mustRead(t, file)))
	}
	// Strict validation must refuse a crew containing an absent role working directory without writing any bytes.
	bad := strings.Replace(after, "    boot: hi # boot comment", "    boot: hi # boot comment\n    dir: "+t.TempDir()+"/absent", 1)
	require.NoError(t, os.WriteFile(file, []byte(bad), 0600))
	_, _, err = zm(t, file, "seat", "remote", "dev", "off")
	require.Error(t, err)
	assert.Equal(t, bad, string(mustRead(t, file)))
}
