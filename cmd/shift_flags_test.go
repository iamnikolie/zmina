package cmd

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/alarm"
)

// up --shift is start and down --shift is stop: the same lines, the same effect, and the old names say what they are now.
func TestShiftUpAndDown(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("no tmux")
	}

	crewFile := testCrew(t, "  dev:\n    boot: hi dev\n")

	started, _, err := zm(t, crewFile, "up", "--shift")
	require.NoError(t, err)
	assert.Contains(t, started, "shift started")

	_, _, err = zm(t, crewFile, "up", "dev")
	require.NoError(t, err)
	atPrompt(t, crewFile, "dispatcher", "dev")

	stopped, _, err := zm(t, crewFile, "down", "--shift")
	require.NoError(t, err)
	assert.Contains(t, stopped, "shift stopped: the ticker starts nothing until 'zmina up --shift'")
	assert.Contains(t, stopped, "dev down")
	assert.Contains(t, stopped, "dispatcher down")

	out, _, err := zm(t, crewFile, "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "STOPPED")
	assert.Contains(t, out, "zmina up --shift")

	out, errOut, err := zm(t, crewFile, "start")
	require.NoError(t, err)
	assert.Equal(t, started, out)
	assert.Contains(t, errOut, "zmina start is now zmina up --shift")

	_, _, err = zm(t, crewFile, "up", "dev")
	require.NoError(t, err)
	atPrompt(t, crewFile, "dispatcher", "dev")

	out, errOut, err = zm(t, crewFile, "stop")
	require.NoError(t, err)
	assert.Equal(t, stopped, out)
	assert.Contains(t, errOut, "zmina stop is now zmina down --shift")

	out, _, err = zm(t, crewFile, "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "STOPPED")
}

// atPrompt waits until each role's screen shows its input line. A down reads the screen at once and takes a screen without
// one for an open dialog; a loaded machine draws the fake claude's first prompt later than the test asks for the down.
func atPrompt(t *testing.T, crewFile string, roles ...string) {
	t.Helper()

	for _, role := range roles {
		require.Eventually(t, func() bool {
			text, _, err := zm(t, crewFile, "peek", role)
			return err == nil && strings.Contains(text, "❯")
		}, 15*time.Second, 50*time.Millisecond, "%s draws its input line", role)
	}
}

// What makes no sense beside --shift or --until is refused with the line to type, and nothing is done.
func TestShiftAndUntilRefuseTheRest(t *testing.T) {
	crewFile := testCrew(t, "  dev:\n")

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"down", "--shift", "dev"}, "--shift takes no role: zmina down --shift [--clear]"},
		{[]string{"down", "--shift", "--all"}, "--shift takes no --all: zmina down --shift [--clear]"},
		{[]string{"down", "--shift", "--force", "--until", "09:00"}, "--shift takes no --force, --until: zmina down --shift [--clear]"},
		{[]string{"up", "--shift", "dev"}, "--shift takes no role: zmina up --shift"},
		{[]string{"up", "--shift", "--all", "--fresh"}, "--shift takes no --all, --fresh: zmina up --shift"},
		{[]string{"down", "dev", "--until", "09:00", "--all"}, "--until takes no --all: zmina down <role> --until <when> [--note <file>] [--clear]"},
		{[]string{"down", "dev", "--until", "09:00", "--as", "2"}, "--until takes no --as: zmina down <role> --until <when> [--note <file>] [--clear]"},
		{[]string{"down", "--until", "09:00"}, "--until puts one role to sleep: zmina down <role> --until <when> [--note <file>] [--clear]"},
		{[]string{"down", "dev", "--note", "x.md"}, "--note is what a role is told when it wakes: zmina down <role> --until <when> --note <file>"},
	} {
		_, _, err := zm(t, crewFile, c.args...)
		require.EqualError(t, err, c.want, "%v", c.args)
	}

	out, _, err := zm(t, crewFile, "sys", "state", "show")
	require.NoError(t, err)
	assert.NotContains(t, out, `"stopped"`, "no refusal stopped the shift")

	// The old name still refuses a sleep without --until, where down would put the role down.
	_, _, err = zm(t, crewFile, "sleep", "dev")
	require.EqualError(t, err, "--until: when it wakes")
}

// down <role> --until --note is sleep: the role is down holding what it holds, with its alarm and note.
func TestDownUntilIsSleep(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("no tmux")
	}

	crewFile := testCrew(t, "  designer:\n")
	note := filepath.Join(t.TempDir(), "wake.md")
	require.NoError(t, os.WriteFile(note, []byte("Finish the review.\n"), 0o600))

	for _, old := range []bool{false, true} {
		_, _, err := zm(t, crewFile, "up", "designer")
		require.NoError(t, err)
		require.Eventually(t, func() bool {
			out, _, _ := zm(t, crewFile, "peek", "designer")

			return strings.Contains(out, "❯")
		}, 15*time.Second, 100*time.Millisecond)

		args := []string{"down", "designer", "--until", "+1h", "--note", note}
		if old {
			args = []string{"sleep", "designer", "--until", "+1h", "--note", note}
		}

		out, errOut, err := zm(t, crewFile, args...)
		require.NoError(t, err)
		assert.Regexp(t, `^designer asleep until .* \(in (59m|1h)\) · R-1\n$`, out, "the second sleep moves the first one's alarm")
		assert.Equal(t, old, strings.Contains(errOut, "zmina sleep is now zmina down <role> --until"), errOut)

		out, _, err = zm(t, crewFile, "ls")
		require.NoError(t, err)
		assert.Regexp(t, `(?m)^down: .*designer \(asleep until \w{3} \d\d:\d\d\)`, out)
	}

	text, _, err := zm(t, crewFile, "remind", "ls", "--json")
	require.NoError(t, err)

	var list []alarm.Alarm
	require.NoError(t, json.Unmarshal([]byte(text), &list))
	require.Len(t, list, 1, "the second sleep moved the alarm of the first")
	assert.Equal(t, "Finish the review.", strings.TrimSpace(list[0].Note))
}

// A role before up, down and sleep goes where each takes it; a role before down --shift is refused, the shift not stopped.
func TestNameRoleThenUpDownSleep(t *testing.T) {
	nameWorld(t)

	for _, c := range []struct{ line, want []string }{
		{[]string{"acme", "office", "alex", "up"}, []string{"--config", "acme-office", "up", "alex"}},
		{[]string{"acme", "office", "alex", "down", "--until", "09:00", "--note", "x"}, []string{"--config", "acme-office", "down", "alex", "--until", "09:00", "--note", "x"}},
		{[]string{"acme", "office", "alex", "sleep", "--until", "09:00"}, []string{"--config", "acme-office", "sleep", "alex", "--until", "09:00"}},
	} {
		line, err := byName(NewRoot(io.Discard, io.Discard), c.line)
		require.NoError(t, err, "%v", c.line)
		assert.Equal(t, c.want, line, "%v", c.line)
	}

	_, _, err := zmLine("acme", "office", "alex", "down", "--shift")
	require.EqualError(t, err, "--shift takes no role: zmina down --shift [--clear]")

	out, _, err := zmLine("--config", "acme-office", "sys", "state", "show")
	require.NoError(t, err)
	assert.NotContains(t, out, `"stopped"`)
}
