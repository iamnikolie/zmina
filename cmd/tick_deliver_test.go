package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/shift"
)

// A pass gives what waits to a role that can take it, saves, and is no beat.
func TestTickDeliverGivesAWaitingLine(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	n := &nowRoles{Status: "idle"}
	beat := time.Now().Add(-30 * time.Second).UTC().Truncate(time.Second)
	n.Up(t, file, beat)
	n.QueueFor(t, file, "[dispatcher] look at T-1")

	out, errs, _, err := n.Pass(t, file)
	require.NoError(t, err)
	assert.Empty(t, out)
	assert.Empty(t, errs)
	require.Len(t, n.Posts, 1)
	assert.Contains(t, n.Posts[0], "[dispatcher] look at T-1")

	st := stateOf(t, file)
	assert.Empty(t, st.Role("dev").Inbox)
	assert.Len(t, st.Role("dev").Posted, 1)
	assert.True(t, st.Role("dev").Up)
	assert.Equal(t, beat, st.LastTick.UTC(), "the pass is no beat")

	// Again: what went is not given twice.
	_, _, _, err = n.Pass(t, file)
	require.NoError(t, err)
	assert.Len(t, n.Posts, 1)
}

// Nothing waiting: not a tmux or registry call, not a byte written, no event, nothing said.
func TestTickDeliverWithNothingWaitingTouchesNothing(t *testing.T) {
	file := testCrew(t, "  dev:\n  qa:\n")
	n := &nowRoles{Status: "idle"}
	n.Up(t, file, time.Now().Add(-30*time.Second).UTC().Truncate(time.Second))

	// A line for a role that is down waits for the beat, which starts roles; the pass never does.
	_, err := n.Zm(t, file, "send", "--when-idle", "qa", "for the beat")
	require.NoError(t, err)

	dir := filepath.Dir(file)
	before := kept(t, dir)
	require.Contains(t, before, "state.json")
	require.Contains(t, before, "events.jsonl", "the event log is among what is compared")

	raw, err := os.ReadFile(filepath.Join(dir, "state.json"))
	require.NoError(t, err)

	out, errs, calls, err := n.Pass(t, file)
	require.NoError(t, err)
	assert.Empty(t, out)
	assert.Empty(t, errs)
	assert.Empty(t, calls.List, "no tmux or registry call")
	assert.Empty(t, n.Posts)
	assert.Equal(t, before, kept(t, dir), "no file written: not the state, not the event log")

	again, err := os.ReadFile(filepath.Join(dir, "state.json"))
	require.NoError(t, err)
	assert.Equal(t, raw, again)
}

// A line that cannot go yet (the role is busy) is asked about, and the state, unchanged, is not saved.
func TestTickDeliverThatGivesNothingSavesNothing(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	n := &nowRoles{Status: "busy"}
	n.Up(t, file, time.Time{})

	_, err := n.Zm(t, file, "send", "--when-idle", "dev", "[dispatcher] hi")
	require.NoError(t, err)

	dir := filepath.Dir(file)
	before := kept(t, dir)

	_, _, calls, err := n.Pass(t, file)
	require.NoError(t, err)
	assert.NotEmpty(t, calls.List, "it looked at the busy role")
	assert.Empty(t, n.Posts)
	assert.Equal(t, before, kept(t, dir), "nothing changed, nothing saved")
	assert.Len(t, stateOf(t, file).Role("dev").Inbox, 1)
}

// The lock is held (the beat, a command): the pass ends at once with nothing done, nothing read, nothing written.
func TestTickDeliverWhileTheLockIsHeldDoesNothing(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	n := &nowRoles{Status: "idle"}
	n.Up(t, file, time.Time{})
	n.QueueFor(t, file, "[dispatcher] hi")

	dir := filepath.Dir(file)
	before := kept(t, dir)

	// A pass that waited would give up with an error after this, and the test would say so.
	old := shift.LockWait
	shift.LockWait = 300 * time.Millisecond

	t.Cleanup(func() { shift.LockWait = old })

	holder, err := shift.LockAs(dir, shift.LockOpts{Verb: "tick"})
	require.NoError(t, err)

	out, errs, calls, err := n.Pass(t, file)
	require.NoError(t, err, "a held lock is exit 0")
	assert.Empty(t, out)
	assert.Empty(t, errs)
	assert.Empty(t, calls.List)
	assert.Empty(t, n.Posts)

	holder.Release()
	assert.Equal(t, before, kept(t, dir), "the state is as it was")
	assert.Len(t, stateOf(t, file).Role("dev").Inbox, 1)

	// Free again: the same pass gives the line.
	_, _, _, err = n.Pass(t, file)
	require.NoError(t, err)
	assert.Len(t, n.Posts, 1)
}

// A state that does not read is an error with exit 1, as for every command, and is left as it was.
func TestTickDeliverFailsOnAStateThatDoesNotRead(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	n := &nowRoles{Status: "idle"}
	n.Up(t, file, time.Time{})

	path := filepath.Join(filepath.Dir(file), "state.json")
	require.NoError(t, os.WriteFile(path, []byte("{broken"), 0o600))

	_, _, _, err := n.Pass(t, file)
	require.Error(t, err)

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "{broken", string(raw))
}

// The flag is for the delivery process, not for a person: it is not in the help.
func TestTickDeliverIsHiddenFromHelp(t *testing.T) {
	var out bytes.Buffer

	root := NewRoot(&out, &out)
	root.SetArgs([]string{"tick", "--help"})
	require.NoError(t, root.Execute())
	assert.NotContains(t, out.String(), "--deliver")

	tick, _, err := NewRoot(&out, &out).Find([]string{"sys", "tick"})
	require.NoError(t, err)

	flag := tick.Flags().Lookup("deliver")
	require.NotNil(t, flag)
	assert.True(t, flag.Hidden)
}
