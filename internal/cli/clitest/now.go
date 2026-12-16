package clitest

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/stretchr/testify/require"
)

// NowRoles is a crew whose roles are up and, per its status, idle or busy, in a fake tmux, registry and inbox socket:
// no process, no socket and no clock but the state's own.
type NowRoles struct {
	Status string
	Posts  []string
	// shown is whether the conversation shows what was posted.
	Shown bool
	// sid is the conversation the role runs ("sid-1" when empty): a test changes it as a /clear in the pane does.
	Sid string
	// unhooked is a crew whose roles' session-start hook never ran: up tells no session its start's tag.
	Unhooked bool
}

// Session is the conversation the roles run.
func (n *NowRoles) Session() string {
	if n.Sid == "" {
		return "sid-1"
	}

	return n.Sid
}

// NowTmux is a tmux where every pane is up, idle at its prompt and not attached.
type NowTmux struct{ shift.Tmux }

func (NowTmux) Probe(string) (tmux.Pane, error) { return tmux.Pane{State: tmux.Up, PID: 4242}, nil }

func (NowTmux) KeepScreens(string) error { return nil }

func (NowTmux) Attached(string) (bool, error) { return false, nil }

func (NowTmux) Prompt(string) (string, bool, error) { return "", true, nil }

// NowReg is a registry of the crew's sessions as N says: one session, its status N's.
type NowReg struct{ N *NowRoles }

func (r NowReg) ByPID(pid int) (*registry.Session, error) {
	return &registry.Session{PID: pid, SessionID: r.N.Session(), Status: r.N.Status, StatusUpdatedAt: time.Now().UnixMilli()}, nil
}

func (NowReg) LiveByName(string) *registry.Session { return nil }

func (r NowReg) Last(string) (registry.Turn, error) {
	return registry.Turn{Ended: r.N.Status == "idle", At: time.Now()}, nil
}

// NowPeer is the inbox socket of N: what is posted is kept in N.Posts, shown as N says.
type NowPeer struct{ N *NowRoles }

func (NowPeer) Usable(*registry.Session) bool { return true }

func (p NowPeer) Post(_ string, _ *registry.Session, text string) (string, error) {
	p.N.Posts = append(p.N.Posts, text)

	return fmt.Sprintf("m-%d", len(p.N.Posts)), nil
}

func (p NowPeer) Delivered(string, string, string) (bool, error) { return p.N.Shown, nil }

// App is the command tree over those fakes.
func (n *NowRoles) App(out, errb *bytes.Buffer) *cli.App {
	return Wired(&cli.App{Out: out, Err: errb, ShiftSeams: func(s *shift.Shift) {
		s.Tmux, s.Reg, s.Peer = NowTmux{}, NowReg{n}, NowPeer{n}
	}})
}

// Zm runs a command of the crew in file.
func (n *NowRoles) Zm(t *testing.T, file string, args ...string) (string, error) {
	t.Helper()

	var out, errb bytes.Buffer

	root := TreeOver(n.App(&out, &errb))
	root.SetArgs(append([]string{"--crew", file}, args...))
	err := root.Execute()

	return out.String(), err
}

// Hook runs a role's session-start hook as Claude Code does in its session (zmina pending --brief, the session's start
// on its stdin, ZMINA_ROLE the role's own), which tells the session its start's tag and records so. ZMINA_ROLE is as it
// was after.
func (n *NowRoles) Hook(t *testing.T, file, role, source string) {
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

	root := TreeOver(n.App(&out, &errb))
	root.SetIn(strings.NewReader(`{"session_id":"` + n.Session() + `","source":"` + source + `"}`))
	root.SetArgs([]string{"--crew", file, "pending", "--role", role, "--brief"})
	require.NoError(t, root.Execute())
	require.Contains(t, out.String(), "starts with `[zmina:", "the hook told %s its start's tag", role)
}

// Up writes the state of a crew whose dev and dispatcher are up on their own channel, booted long ago, the last beat
// a marked time; each one's session-start hook has told its session its start's tag, unless the crew is unhooked.
func (n *NowRoles) Up(t *testing.T, file string, Beat time.Time) {
	t.Helper()

	var out, errb bytes.Buffer

	a := n.App(&out, &errb)
	a.CrewFile = file

	require.NoError(t, a.WithState(func(s *shift.Shift) error {
		for _, name := range []string{"dev", "dispatcher"} {
			rs := s.State.Role(name)
			rs.Up, rs.Inbound, rs.Tag, rs.Started = true, true, "abcdefghijkl", time.Now().Add(-time.Hour)
		}

		s.State.LastTick = Beat

		return nil
	}))

	if !n.Unhooked {
		for _, name := range []string{"dev", "dispatcher"} {
			n.Hook(t, file, name, "startup")
		}
	}
}

// PassCalls is what a run of zmina tick --deliver asked of tmux and the session registry.
type PassCalls struct{ List []string }

// CountedTmux is NowTmux that counts every call in C.
type CountedTmux struct {
	NowTmux
	C *PassCalls
}

func (t CountedTmux) Probe(n string) (tmux.Pane, error) {
	t.C.List = append(t.C.List, "tmux probe")

	return t.NowTmux.Probe(n)
}

func (t CountedTmux) KeepScreens(n string) error {
	t.C.List = append(t.C.List, "tmux keep-screens")

	return t.NowTmux.KeepScreens(n)
}

func (t CountedTmux) Attached(n string) (bool, error) {
	t.C.List = append(t.C.List, "tmux attached")

	return t.NowTmux.Attached(n)
}

func (t CountedTmux) Prompt(n string) (string, bool, error) {
	t.C.List = append(t.C.List, "tmux prompt")

	return t.NowTmux.Prompt(n)
}

// CountedReg is NowReg that counts every call in C.
type CountedReg struct {
	NowReg
	C *PassCalls
}

func (r CountedReg) ByPID(pid int) (*registry.Session, error) {
	r.C.List = append(r.C.List, "registry session")

	return r.NowReg.ByPID(pid)
}

func (r CountedReg) Last(id string) (registry.Turn, error) {
	r.C.List = append(r.C.List, "registry transcript")

	return r.NowReg.Last(id)
}

// Pass runs zmina tick --deliver over the fakes, counting what it asks of tmux and the registry.
func (n *NowRoles) Pass(t *testing.T, file string) (out, errs string, calls *PassCalls, err error) {
	t.Helper()

	var o, e bytes.Buffer

	calls = &PassCalls{}
	a := Wired(&cli.App{Out: &o, Err: &e, ShiftSeams: func(s *shift.Shift) {
		s.Tmux, s.Reg, s.Peer = CountedTmux{C: calls}, CountedReg{NowReg{n}, calls}, NowPeer{n}
	}})

	root := TreeOver(a)
	root.SetArgs([]string{"--crew", file, "tick", "--deliver"})
	err = root.Execute()

	return o.String(), e.String(), calls, err
}

// Kept is every file under the crew's directory with its size and time, but the lock file, which every taker of the
// lock writes its pid into.
func Kept(t *testing.T, dir string) map[string]string {
	t.Helper()

	out := map[string]string{}

	require.NoError(t, filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() == "lock" {
			return err
		}

		info, err := d.Info()
		if err != nil {
			return err
		}

		rel, _ := filepath.Rel(dir, path)
		out[rel] = fmt.Sprintf("%s %d", info.ModTime(), info.Size())

		return nil
	}))

	return out
}

// QueueFor leaves one line waiting for a busy dev; the role is idle again when it returns.
func (n *NowRoles) QueueFor(t *testing.T, file, line string) {
	t.Helper()

	n.Status = "busy"
	out, err := n.Zm(t, file, "send", "--when-idle", "dev", line)
	require.NoError(t, err)
	require.Contains(t, out, "queued for dev")
	require.Empty(t, n.Posts)

	n.Status = "idle"
}
