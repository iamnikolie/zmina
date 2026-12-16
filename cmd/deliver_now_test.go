package cmd

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/tmux"
)

// nowRoles is a crew whose roles are up and, per its status, idle or busy, in a fake tmux, registry and inbox socket:
// no process, no socket and no clock but the state's own.
type nowRoles struct {
	status string
	posts  []string
	// shown is whether the conversation shows what was posted.
	shown bool
	// sid is the conversation the role runs ("sid-1" when empty): a test changes it as a /clear in the pane does.
	sid string
	// unhooked is a crew whose roles' session-start hook never ran: up tells no session its start's tag.
	unhooked bool
}

// session is the conversation the roles run.
func (n *nowRoles) session() string {
	if n.sid == "" {
		return "sid-1"
	}

	return n.sid
}

type nowTmux struct{ shift.Tmux }

func (nowTmux) Probe(string) (tmux.Pane, error)     { return tmux.Pane{State: tmux.Up, PID: 4242}, nil }
func (nowTmux) KeepScreens(string) error            { return nil }
func (nowTmux) Attached(string) (bool, error)       { return false, nil }
func (nowTmux) Prompt(string) (string, bool, error) { return "", true, nil }

type nowReg struct{ n *nowRoles }

func (r nowReg) ByPID(pid int) (*registry.Session, error) {
	return &registry.Session{PID: pid, SessionID: r.n.session(), Status: r.n.status, StatusUpdatedAt: time.Now().UnixMilli()}, nil
}
func (nowReg) LiveByName(string) *registry.Session { return nil }
func (r nowReg) Last(string) (registry.Turn, error) {
	return registry.Turn{Ended: r.n.status == "idle", At: time.Now()}, nil
}

type nowPeer struct{ n *nowRoles }

func (nowPeer) Usable(*registry.Session) bool { return true }
func (p nowPeer) Post(_ string, _ *registry.Session, text string) (string, error) {
	p.n.posts = append(p.n.posts, text)

	return fmt.Sprintf("m-%d", len(p.n.posts)), nil
}
func (p nowPeer) Delivered(string, string, string) (bool, error) { return p.n.shown, nil }

// app is the command tree over those fakes.
func (n *nowRoles) app(out, errb *bytes.Buffer) *app {
	return &app{App: &cli.App{Out: out, Err: errb, ShiftSeams: func(s *shift.Shift) {
		s.Tmux, s.Reg, s.Peer = nowTmux{}, nowReg{n}, nowPeer{n}
	}}}
}

// zm runs a command of the crew in file.
func (n *nowRoles) zm(t *testing.T, file string, args ...string) (string, error) {
	t.Helper()

	var out, errb bytes.Buffer

	root := newRoot(n.app(&out, &errb))
	root.SetArgs(append([]string{"--crew", file}, args...))
	err := root.Execute()

	return out.String(), err
}

// hook runs a role's session-start hook as Claude Code does in its session (zmina pending --brief, the session's start
// on its stdin, ZMINA_ROLE the role's own), which tells the session its start's tag and records so. ZMINA_ROLE is as it
// was after.
func (n *nowRoles) hook(t *testing.T, file, role, source string) {
	t.Helper()

	was, set := os.LookupEnv("ZMINA_ROLE")
	t.Setenv("ZMINA_ROLE", role)

	defer func() {
		if set {
			require.NoError(t, os.Setenv("ZMINA_ROLE", was))
		} else {
			require.NoError(t, os.Unsetenv("ZMINA_ROLE"))
		}
	}()

	var out, errb bytes.Buffer

	root := newRoot(n.app(&out, &errb))
	root.SetIn(strings.NewReader(`{"session_id":"` + n.session() + `","source":"` + source + `"}`))
	root.SetArgs([]string{"--crew", file, "pending", "--role", role, "--brief"})
	require.NoError(t, root.Execute())
	require.Contains(t, out.String(), "starts with `[zmina:", "the hook told %s its start's tag", role)
}

// up writes the state of a crew whose dev and dispatcher are up on their own channel, booted long ago, the last beat
// a marked time; each one's session-start hook has told its session its start's tag, unless the crew is unhooked.
func (n *nowRoles) up(t *testing.T, file string, beat time.Time) {
	t.Helper()

	var out, errb bytes.Buffer

	a := n.app(&out, &errb)
	a.CrewFile = file

	require.NoError(t, a.WithState(func(s *shift.Shift) error {
		for _, name := range []string{"dev", "dispatcher"} {
			rs := s.State.Role(name)
			rs.Up, rs.Inbound, rs.Tag, rs.Started = true, true, "abcdefghijkl", time.Now().Add(-time.Hour)
		}

		s.State.LastTick = beat

		return nil
	}))

	if !n.unhooked {
		for _, name := range []string{"dev", "dispatcher"} {
			n.hook(t, file, name, "startup")
		}
	}
}

func stateOf(t *testing.T, file string) *shift.State {
	t.Helper()

	st, err := shift.Read(filepath.Dir(file))
	require.NoError(t, err)

	return st
}

func TestSendWhenIdleDeliversWithinTheCommand(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	n := &nowRoles{status: "idle"}
	beat := time.Now().Add(-30 * time.Second).UTC().Truncate(time.Second)
	n.up(t, file, beat)

	out, err := n.zm(t, file, "send", "--when-idle", "dev", "[dispatcher] look at T-1")
	require.NoError(t, err)
	assert.Regexp(t, `^delivered to dev as S-1: said again until it acks\n$`, out)
	require.Len(t, n.posts, 1)
	assert.Contains(t, n.posts[0], "[dispatcher] look at T-1 (zmina S-1)")

	st := stateOf(t, file)
	assert.Empty(t, st.Role("dev").Inbox)
	assert.Len(t, st.Role("dev").Posted, 1)
	assert.True(t, st.Role("dev").Up, "the pass does not write Up")
	assert.Equal(t, beat, st.LastTick.UTC(), "the pass is no beat")

	// The first line has not shown in the conversation yet: the second waits for the beat, and the command says so.
	out, err = n.zm(t, file, "send", "--when-idle", "dev", "second line")
	require.NoError(t, err)
	assert.Equal(t, "queued for dev as S-2: delivered once it is up and between turns; said again until it acks\n", out)
	assert.Len(t, n.posts, 1)
	assert.Len(t, stateOf(t, file).Role("dev").Inbox, 1)
}

// An idle Claude role whose session-start hook has not told its session its start's tag gets nothing from the command: the
// line waits, and goes with the next command once the hook has told it.
func TestSendWhenIdleHoldsALineUntilTheHookToldTheTag(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	n := &nowRoles{status: "idle", unhooked: true}
	n.up(t, file, time.Time{})

	out, err := n.zm(t, file, "send", "--when-idle", "dev", "[dispatcher] look at T-1")
	require.NoError(t, err)
	assert.Equal(t, "queued for dev as S-1: delivered once it is up and between turns; said again until it acks\n", out)
	assert.Empty(t, n.posts, "nothing goes to a session not told its tag")
	assert.Len(t, stateOf(t, file).Role("dev").Inbox, 1)

	n.hook(t, file, "dev", "startup")

	out, err = n.zm(t, file, "send", "--when-idle", "dev", "[dispatcher] and T-2")
	require.NoError(t, err)
	assert.Regexp(t, `^delivered to dev as S-2`, out)
	require.Len(t, n.posts, 1)
	assert.Contains(t, n.posts[0], "look at T-1")
	assert.Contains(t, n.posts[0], "and T-2")
}

func TestSendWhenIdleLeavesABusyRoleToTheBeat(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	n := &nowRoles{status: "busy"}
	n.up(t, file, time.Time{})

	out, err := n.zm(t, file, "send", "--when-idle", "dev", "[dispatcher] look at T-1")
	require.NoError(t, err)
	assert.Equal(t, "queued for dev as S-1: delivered once it is up and between turns; said again until it acks\n", out)
	assert.Empty(t, n.posts)
	assert.Len(t, stateOf(t, file).Role("dev").Inbox, 1, "queued for the beat")

	// The role is a down one: nothing is started, the line waits.
	n2 := &nowRoles{status: "idle"}
	file2 := testCrew(t, "  dev:\n")
	out, err = n2.zm(t, file2, "send", "--when-idle", "dev", "hi")
	require.NoError(t, err)
	assert.Contains(t, out, "queued for dev")
	assert.Empty(t, n2.posts)
}

func TestTaskHandoffGoesOutWithTheCommandAndOnlyOnce(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	n := &nowRoles{status: "idle"}
	beat := time.Now().Add(-30 * time.Second).UTC().Truncate(time.Second)
	n.up(t, file, beat)

	_, err := n.zm(t, file, "task", "new", "dev", "Review the change")
	require.NoError(t, err)
	require.Len(t, n.posts, 1, "posted as the command ends")
	assert.Contains(t, n.posts[0], "[zmina T-1] Read handoff packet ")
	assert.Empty(t, stateOf(t, file).Role("dev").Inbox)

	_, err = n.zm(t, file, "task", "handoff", "1", "--queue")
	require.NoError(t, err)
	assert.Len(t, n.posts, 1, "the same packet is not posted again while the first is on its way")
	assert.Empty(t, stateOf(t, file).Role("dev").Inbox)
	assert.Equal(t, beat, stateOf(t, file).LastTick.UTC())
	assert.True(t, stateOf(t, file).Role("dev").Up)
}

func TestTaskSetRoleHandoffGoesOutWithTheCommand(t *testing.T) {
	file := testCrew(t, "  dev:\n  qa:\n")
	n := &nowRoles{status: "idle"}
	n.up(t, file, time.Time{})

	var out, errb bytes.Buffer

	a := n.app(&out, &errb)
	a.CrewFile = file

	require.NoError(t, a.WithState(func(s *shift.Shift) error {
		rs := s.State.Role("qa")
		rs.Up, rs.Inbound, rs.Tag, rs.Started = true, true, "mnopqrstuvwx", time.Now().Add(-time.Hour)

		return nil
	}))
	n.hook(t, file, "qa", "startup")

	_, err := n.zm(t, file, "task", "new", "dev", "Review the change")
	require.NoError(t, err)
	n.posts = nil

	_, err = n.zm(t, file, "task", "set", "T-1", "--role", "qa")
	require.NoError(t, err)
	require.Len(t, n.posts, 1)
	assert.Contains(t, n.posts[0], "--role 'qa'")
}

func TestReportAndTodoAnswerReachTheDispatcherWithTheCommand(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	n := &nowRoles{status: "idle"}
	beat := time.Now().Add(-30 * time.Second).UTC().Truncate(time.Second)
	n.up(t, file, beat)

	out, err := n.zm(t, file, "report", "Ready", "--key", "T-1/review")
	require.NoError(t, err)
	assert.Equal(t, "report T-1/review · queued: true\n", out)
	require.Len(t, n.posts, 1)
	assert.Contains(t, n.posts[0], "report T-1/review: Ready")
	assert.Empty(t, stateOf(t, file).Signals, "told: nothing waits")

	// The same report again is a count, not news.
	_, err = n.zm(t, file, "report", "Ready", "--key", "T-1/review")
	require.NoError(t, err)
	assert.Len(t, n.posts, 1)

	n.shown = true // the report showed in its conversation

	_, err = n.zm(t, file, "todo", "add", "--rec", "keep the name", "rename the flag?")
	require.NoError(t, err)
	out, err = n.zm(t, file, "todo", "yes", "1")
	require.NoError(t, err)
	assert.Equal(t, "A-1 · yes · queued for the dispatcher\n", out)
	require.Len(t, n.posts, 2, "the answer is posted as the command ends")
	assert.True(t, strings.Contains(n.posts[1], "A-1 · yes: keep the name"), n.posts[1])
	assert.Equal(t, beat, stateOf(t, file).LastTick.UTC())
}

func TestReportToADispatcherWithADialogWaitsForTheBeat(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	n := &nowRoles{status: "waiting"}
	n.up(t, file, time.Time{})

	_, err := n.zm(t, file, "report", "Ready", "--key", "T-1/review")
	require.NoError(t, err)
	assert.Empty(t, n.posts, "never into a dialog")
	assert.Len(t, stateOf(t, file).Signals, 1, "queued for the beat")
}

func TestLaterTakeHandoffGoesOutWithTheCommand(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	n := &nowRoles{status: "idle"}
	n.up(t, file, time.Time{})

	_, err := n.zm(t, file, "later", "add", "rotate the deploy key")
	require.NoError(t, err)
	out, err := n.zm(t, file, "later", "take", "L-1", "dev")
	require.NoError(t, err)
	assert.Contains(t, out, "L-1 taken")
	require.Len(t, n.posts, 1)
	assert.Contains(t, n.posts[0], "[zmina T-1] Read handoff packet ")
}
