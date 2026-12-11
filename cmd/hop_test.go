package cmd

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/transcript"
)

// hopWorld is a roamWorld whose role roam has roam: true, and whose beta keeps its conversations in a namespace of its own
// (nodes: beta: {namespace: ...}): the crew file is still one file on both nodes. roam last ran on alpha, on the conversation
// roamWorld wrote there, and is down.
func hopWorld(t *testing.T) *moveWorld {
	t.Helper()

	w := roamWorld(t)

	for _, node := range []string{"alpha", "beta"} {
		raw, err := os.ReadFile(w.file(node))
		require.NoError(t, err)

		body := strings.Replace(string(raw), "roam: {place: [alpha, beta], dir: ~/work/acme}", "roam: {place: [alpha, beta], dir: ~/work/acme, roam: true}", 1)
		body = strings.Replace(body, "beta: {prefix: be-}", "beta: {prefix: be-, namespace: ~/nsb, has: the local code}", 1)
		body = strings.Replace(body, "alpha: {prefix: al-}", "alpha: {prefix: al-, has: the build farm}", 1)
		require.NotEqual(t, string(raw), body)
		require.NoError(t, os.WriteFile(w.file(node), []byte(body), 0o600))
	}

	w.as("alpha", func() {
		withRole(t, w.file("alpha"), "roam", func(rs *shift.RoleState) {
			rs.LastSession, rs.LastDir = transcriptSID, transcript.RealDir(w.repo("alpha"))
		})
	})

	return w
}

// hop runs zmina seat hop as the owner on alpha, over the world's pipes.
func (w *moveWorld) hop(args ...string) (string, error) {
	w.t.Helper()

	var out, errb bytes.Buffer

	root := newRoot(w.ownerApp(&out, &errb))
	root.SetArgs(append([]string{"--crew", w.file("alpha"), "seat", "hop"}, args...))

	var err error

	w.as("alpha", func() { err = root.Execute() })

	return out.String() + errb.String(), err
}

// hopToEnd asks the hop and takes it on step by step until a step says it ended, as the ticker's beats would.
func (w *moveWorld) hopToEnd() (id, last string) {
	w.t.Helper()

	out, err := w.hop("roam", "beta")
	require.NoError(w.t, err, out)

	id = w.idOf(out)

	for range 20 {
		out, err = w.hop("roam", "beta", "--resume", id)
		last = out

		if err != nil {
			last += err.Error()
		}

		if strings.Contains(last, "went to beta") || strings.Contains(last, "called off") {
			return id, last
		}
	}

	w.t.Fatalf("hop %s did not end: %s", id, last)

	return id, last
}

func (w *moveWorld) holder(node, role string) (h crew.Holder) {
	w.t.Helper()

	w.as(node, func() {
		a := &app{out: io.Discard, err: io.Discard, crew: w.file(node)}
		require.NoError(w.t, a.readState(func(s *shift.Shift) error {
			var err error

			h, _, err = s.Holder(role)

			return err
		}))
	})

	return h
}

func (w *moveWorld) screen(node, role string) (out string) {
	w.t.Helper()

	w.as(node, func() {
		a := &app{out: io.Discard, err: io.Discard, crew: w.file(node)}
		require.NoError(w.t, a.readState(func(s *shift.Shift) error {
			deadline := time.Now().Add(5 * time.Second)

			for time.Now().Before(deadline) {
				out, _ = s.Tmux.Capture(role, 50)
				if strings.Contains(out, "claude ") {
					return nil
				}

				time.Sleep(20 * time.Millisecond)
			}

			return nil
		}))
	})

	return out
}

// A roaming role goes from alpha to beta on the owner's word: its conversation is placed under beta's own namespace for beta's
// directory, the role is resumed there on it, both nodes say beta holds it, and alpha keeps its copy of the conversation.
func TestHopTakesTheRoleWithItsConversation(t *testing.T) {
	w := hopWorld(t)

	id, last := w.hopToEnd()
	assert.Contains(t, last, "roam went to beta (hop "+id+")")

	assert.True(t, w.up("beta", "roam"), "resumed on beta")
	assert.False(t, w.up("alpha", "roam"))
	assert.Contains(t, w.screen("beta", "roam"), "--resume "+transcriptSID)

	// Its first line on beta says where it is, what beta has, and the way back.
	var arrival string

	w.as("beta", func() {
		for _, l := range inboxOf(t, w.file("beta"), "roam") {
			if strings.Contains(l, "You hopped here") {
				arrival = l
			}
		}
	})
	assert.Contains(t, arrival, "You hopped here from alpha (hop "+id+"): you are on beta now")
	assert.Contains(t, arrival, "beta has: the local code.")
	assert.Contains(t, arrival, "Back: zmina seat hop alpha.")

	for _, node := range []string{"alpha", "beta"} {
		h := w.holder(node, "roam")
		assert.Equal(t, "beta", h.Node, node)
		assert.Equal(t, id, h.Hop, node)
		assert.EqualValues(t, 1, h.Epoch, node)
		assert.False(t, w.journal(node, "roam"), node)
	}

	proj, err := transcript.ProjectDir(filepath.Join(w.homes["beta"], "nsb"), transcript.RealDir(w.repo("beta")))
	require.NoError(t, err)

	placed, err := os.ReadFile(filepath.Join(proj, transcriptSID+".jsonl"))
	require.NoError(t, err)
	assert.NotContains(t, string(placed), "alpha-home")

	src, err := transcript.ProjectDir(filepath.Join(w.homes["alpha"], "ns"), transcript.RealDir(w.repo("alpha")))
	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(src, transcriptSID+".jsonl"), "alpha keeps its copy")

	// Back again: beta holds it now, so a hop starts on beta, never on alpha.
	out, err := w.hop("roam", "beta")
	require.Error(t, err, out)
	assert.Contains(t, err.Error(), "held by beta")
}

// A take that beta refuses calls the hop off: alpha still holds the role, nothing is open on either node, and the conversation is
// where it was.
func TestHopRefusedByTheTargetStaysHome(t *testing.T) {
	w := hopWorld(t)

	// beta's file is another file: the take is refused.
	raw, err := os.ReadFile(w.file("beta"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(w.file("beta"), append(raw, []byte("# beta's own line\n")...), 0o600))

	_, last := w.hopToEnd()
	assert.Contains(t, last, "called off")

	assert.Equal(t, "alpha", w.holder("alpha", "roam").Node)
	assert.False(t, w.journal("alpha", "roam"))
	assert.False(t, w.up("beta", "roam"))
}

// One hop at a time, from the node that holds the role, to a node of its place, asked by the role itself or the owner's hand.
func TestHopRefusals(t *testing.T) {
	w := hopWorld(t)

	for _, c := range []struct {
		args []string
		says string
	}{
		{[]string{"roam", "alpha"}, "runs on alpha already"},
		{[]string{"roam", "gamma"}, "not one of them"},
		{[]string{"dev", "beta"}, "does not roam"},
		{[]string{"nobody", "beta"}, "no role"},
	} {
		out, err := w.hop(c.args...)
		require.Error(t, err, out)
		assert.Contains(t, err.Error(), c.says, c.args)
	}

	out, err := w.hop("roam", "beta")
	require.NoError(t, err, out)

	again, err := w.hop("roam", "beta")
	require.NoError(t, err)
	assert.Contains(t, again, "asked to hop to beta already")

	// Another role does not send roam.
	t.Setenv("ZMINA_ROLE", "dev")

	_, err = w.hop("roam", "beta")
	require.ErrorContains(t, err, "a role hops only itself")

	// The role itself names the node alone.
	t.Setenv("ZMINA_ROLE", "roam")

	out, err = w.hop("beta")
	require.NoError(t, err, out)
	assert.Contains(t, out, "asked to hop to beta already")
}

// A role that holds a task takes it along: it is parked on alpha, closed there as taken by the task it became on beta, and beta holds it
// open, with its origin, in the hands of the role that went on there.
func TestHopCarriesTheTasksTheRoleHolds(t *testing.T) {
	w := hopWorld(t)

	out, err := w.on("alpha", "task", "new", "roam", "Compare the two offers")
	require.NoError(t, err, out)

	// The packet's line was delivered (no beat types it here): an empty queue, as a role at work has it.
	w.as("alpha", func() { withRole(t, w.file("alpha"), "roam", func(rs *shift.RoleState) { rs.Inbox = nil }) })

	_, last := w.hopToEnd()
	require.Contains(t, last, "went to beta", last)
	assert.Contains(t, last, "T-1 → beta/T-")

	w.as("beta", func() {
		var arrival string

		for _, l := range inboxOf(t, w.file("beta"), "roam") {
			if strings.Contains(l, "You hopped here") {
				arrival = l
			}
		}

		assert.Contains(t, arrival, "(was alpha/T-1)")
	})

	var moved []string

	for _, tk := range w.tasks("beta") {
		if tk.Origin == "alpha/T-1" {
			moved = append(moved, tk.ID)
			assert.True(t, tk.State.Active(), tk.State)
			assert.Equal(t, "roam", tk.Role)
		}
	}

	assert.Len(t, moved, 1, "the task is on beta once")

	for _, tk := range w.tasks("alpha") {
		if tk.ID == "T-1" {
			assert.False(t, tk.State.Active(), "alpha's copy is no longer worked on")
		}
	}

	assert.True(t, w.up("beta", "roam"))
}

// A roaming role is told at its start where it may go, what each machine has, where it is now and how it goes.
func TestRoamRuleInTheBoot(t *testing.T) {
	w := hopWorld(t)

	var boot string

	w.as("alpha", func() {
		a := &app{out: io.Discard, err: io.Discard, crew: w.file("alpha")}
		require.NoError(t, a.readState(func(s *shift.Shift) error {
			boot = s.BootText(s.Crew.Roles["roam"])
			dev := s.BootText(s.Crew.Roles["dev"])
			assert.NotContains(t, dev, "You roam", "only a roaming role")

			return nil
		}))
	})

	assert.Contains(t, boot, "one agent over the machines alpha (the build farm), beta (the local code)")
	assert.Contains(t, boot, "you are on alpha now")
	assert.Contains(t, boot, "zmina seat hop <node>")
}
