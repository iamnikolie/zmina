package codex

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/registry"
)

func TestDrainInboxWaitsForIdle(t *testing.T) {
	r, wire, out := testRunner(t)
	r.rec.Inbox = InboxDir(t.TempDir(), "zm-dev")
	require.NoError(t, openInbox(r.rec.Inbox))
	r.rec.SessionID = "thread"

	id, err := Inbox{}.Post("", &registry.Session{Inbox: r.rec.Inbox}, "[zmina] T-5 result ready")
	require.NoError(t, err)

	r.rec.Status = "busy"
	require.NoError(t, r.drainInbox())
	assert.Empty(t, wire.String(), "busy: the line waits")

	r.rec.Status = "idle"
	require.NoError(t, r.drainInbox())
	assert.Contains(t, wire.String(), `"method":"turn/start"`)
	assert.Contains(t, wire.String(), `[zmina] T-5 result ready`)
	assert.Contains(t, out.String(), "› [zmina] T-5 result ready", "the console shows what zmina gave the thread")

	ok, err := Inbox{}.Delivered(r.rec.Inbox, "", id)
	require.NoError(t, err)
	assert.True(t, ok)
}

func TestDrainInboxSurvivesAFailedTake(t *testing.T) {
	r, wire, out := testRunner(t)
	r.rec.Inbox = InboxDir(t.TempDir(), "zm-dev")
	require.NoError(t, openInbox(r.rec.Inbox))
	r.rec.SessionID, r.rec.Status = "thread", "idle"

	_, err := Inbox{}.Post("", &registry.Session{Inbox: r.rec.Inbox}, "[zmina] T-5 result ready")
	require.NoError(t, err)
	require.NoError(t, os.Chmod(filepath.Join(r.rec.Inbox, "taken"), 0o500))
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(r.rec.Inbox, "taken"), 0o700) })

	require.NoError(t, r.drainInbox(), "a failed mark does not end the bridge")
	assert.Contains(t, out.String(), "zmina inbox: ")
	assert.Equal(t, 1, strings.Count(wire.String(), `"method":"turn/start"`))

	l, _, err := nextLine(r.rec.Inbox)
	require.NoError(t, err)
	assert.Nil(t, l, "set aside: never a second turn with it")

	files, _ := filepath.Glob(filepath.Join(r.rec.Inbox, "*.take-failed"))
	assert.Len(t, files, 1)
}

func TestRunSubprocessTakesItsInbox(t *testing.T) {
	t.Setenv("ZMINA_CODEX_TEST_CHILD", "1")
	bin, err := os.Executable()
	require.NoError(t, err)

	input, send := io.Pipe()
	defer func() { _ = input.Close() }()
	defer func() { _ = send.Close() }()

	reg := Registry{Dir: filepath.Join(t.TempDir(), "registry")}
	finished := make(chan error, 1)

	go func() {
		finished <- Run(Options{Bin: bin, Name: "zm-dev", Dir: t.TempDir(), Boot: "boot", Registry: reg}, input, io.Discard, io.Discard)
	}()

	var sess *registry.Session

	require.Eventually(t, func() bool {
		sess, _ = reg.ByPID(os.Getpid())
		return sess != nil && sess.Status == "idle" && sess.Inbox != ""
	}, 5*time.Second, 10*time.Millisecond)
	assert.Equal(t, InboxDir(reg.Dir, "zm-dev"), sess.Inbox, "the bridge says where its inbox is")

	id, err := Inbox{}.Post("", sess, "a line from zmina")
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		ok, _ := Inbox{}.Delivered(sess.Inbox, "", id)
		return ok
	}, 5*time.Second, 20*time.Millisecond)

	_, err = io.WriteString(send, "/exit\n")
	require.NoError(t, err)

	select {
	case err := <-finished:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("bridge did not exit")
	}
}

// A line waits in the inbox as a file until the bridge takes it; Waiting says so by the line's id, and nothing else.
// Withdraw takes a line no bridge has taken back out of the inbox, once, and never touches one the bridge took.
