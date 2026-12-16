package meshing_test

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

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/meshing"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/move"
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

	return id, w.resumeToEnd(id)
}

// resumeToEnd takes the open hop id on step by step until a step says it ended.
func (w *moveWorld) resumeToEnd(id string) (last string) {
	w.t.Helper()

	for range 20 {
		out, err := w.hop("roam", "beta", "--resume", id)
		last = out

		if err != nil {
			last += err.Error()
		}

		if strings.Contains(last, "went to beta") || strings.Contains(last, "called off") {
			return last
		}
	}

	w.t.Fatalf("hop %s did not end: %s", id, last)

	return last
}

func (w *moveWorld) holder(node, role string) (h crew.Holder) {
	w.t.Helper()

	w.as(node, func() {
		a := over(&cli.App{Out: io.Discard, Err: io.Discard, CrewFile: w.file(node)})
		require.NoError(w.t, a.ReadState(func(s *shift.Shift) error {
			var err error

			h, _, err = s.Holder(role)

			return err
		}))
	})

	return h
}

func (w *moveWorld) assertResumed(node, role string) {
	w.t.Helper()

	const want = "--resume " + transcriptSID
	var out string

	w.as(node, func() {
		a := over(&cli.App{Out: io.Discard, Err: io.Discard, CrewFile: w.file(node)})
		require.NoError(w.t, a.ReadState(func(s *shift.Shift) error {
			deadline := time.Now().Add(5 * time.Second)

			for time.Now().Before(deadline) {
				out, _ = s.Tmux.Capture(role, 50)
				// tmux may show the beginning of the command before its final arguments.
				if strings.Contains(out, want) {
					return nil
				}

				time.Sleep(20 * time.Millisecond)
			}

			return nil
		}))
	})

	assert.Contains(w.t, out, want)
}

// A roaming role goes from alpha to beta on the owner's word: its conversation is placed under beta's own namespace for beta's
// directory, the role is resumed there on it, both nodes say beta holds it, and alpha keeps its copy of the conversation.
func TestHopTakesTheRoleWithItsConversation(t *testing.T) {
	w := hopWorld(t)

	id, last := w.hopToEnd()
	assert.Contains(t, last, "roam went to beta (hop "+id+")")

	assert.True(t, w.up("beta", "roam"), "resumed on beta")
	assert.False(t, w.up("alpha", "roam"))
	w.assertResumed("beta", "roam")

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
		a := over(&cli.App{Out: io.Discard, Err: io.Discard, CrewFile: w.file("alpha")})
		require.NoError(t, a.ReadState(func(s *shift.Shift) error {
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

// hopEnd is how a hop of roam from alpha to beta ended, read on both nodes: no journal open on either, roam up on at most one node,
// and when it went, beta's record on both; when it did not, alpha still the holder by its own record.
func (w *moveWorld) hopEnd(went bool) {
	w.t.Helper()

	for _, node := range []string{"alpha", "beta"} {
		assert.False(w.t, w.journal(node, "roam"), "journal open on "+node)
	}

	assert.False(w.t, w.up("alpha", "roam") && w.up("beta", "roam"), "roam up on both nodes")

	if went {
		assert.Equal(w.t, "beta", w.holder("alpha", "roam").Node)
		assert.Equal(w.t, "beta", w.holder("beta", "roam").Node)
		assert.True(w.t, w.up("beta", "roam"), "resumed on beta")

		return
	}

	assert.Equal(w.t, "alpha", w.holder("alpha", "roam").Node)
	assert.False(w.t, w.up("beta", "roam"))
}

// activeRoamTasks counts the active tasks of roam that came from alpha's T-1 or are it, on each node.
func (w *moveWorld) activeRoamTasks() (alpha, beta int) {
	w.t.Helper()

	for _, tk := range w.tasks("alpha") {
		if tk.ID == "T-1" && tk.State.Active() {
			alpha++
		}
	}

	for _, tk := range w.tasks("beta") {
		if tk.Origin == "alpha/T-1" && tk.State.Active() {
			beta++
		}
	}

	return alpha, beta
}

// A process that dies at any step of a hop, on either node, leaves it to be taken on: the hop ends, either there or back here, never
// with the role or its task on both nodes or on neither.
func TestHopCrashAtEachStepThenResume(t *testing.T) {
	for _, phase := range []string{"hop-begun", "hop-placed", "hop-taking", "hop-taken-git", "hop-taken-import", "hop-started", "hop-taken-flip",
		"hop-flip"} {
		t.Run(phase, func(t *testing.T) {
			w := hopWorld(t)

			out, err := w.on("alpha", "task", "new", "roam", "Compare the two offers")
			require.NoError(t, err, out)
			w.as("alpha", func() { withRole(t, w.file("alpha"), "roam", func(rs *shift.RoleState) { rs.Inbox = nil }) })

			w.crash(phase)

			_, last := w.hopToEnd()
			require.True(t, w.fired, "the crash at "+phase+" fired")

			went := strings.Contains(last, "went to beta")
			w.hopEnd(went)

			a, b := w.activeRoamTasks()
			assert.Equal(t, 1, a+b, "the task is active on one node: alpha %d, beta %d", a, b)

			if went {
				assert.Equal(t, 1, b)
			}
		})
	}
}

// A hop asked for and not begun is called off by its id: nothing was parked, the role stays.
func TestHopAbortBeforeItBegan(t *testing.T) {
	w := hopWorld(t)

	out, err := w.hop("roam", "beta")
	require.NoError(t, err, out)

	id := w.idOf(out)

	out, err = w.hop("roam", "beta", "--abort", id)
	require.NoError(t, err, out)
	assert.Contains(t, out, "called off before it began")

	_, err = w.hop("roam", "beta", "--resume", id)
	require.ErrorContains(t, err, "no hop "+id)
	w.hopEnd(false)
}

// A take that reached beta and whose answer was lost, with beta then out of reach, keeps the role down here until beta says what it
// did; the owner's --force calls it off without that word.
func TestHopAbortWhenTheTargetCannotBeAsked(t *testing.T) {
	w := hopWorld(t)

	w.crash("hop-taking")
	w.afterCrash = func() { w.reach = false }

	out, err := w.hop("roam", "beta")
	require.NoError(t, err, out)

	id := w.idOf(out)

	out, err = w.hop("roam", "beta", "--resume", id)
	require.Error(t, err, out)
	assert.Contains(t, err.Error(), "was not asked whether it took the role")
	assert.True(t, w.journal("alpha", "roam"), "held open until beta says")

	_, err = w.hop("roam", "beta", "--abort", id)
	require.Error(t, err, "no abort without beta's word")

	out, err = w.hop("roam", "beta", "--abort", id, "--force")
	require.NoError(t, err, out)
	assert.Contains(t, out, "called off")
	assert.False(t, w.journal("alpha", "roam"))
	assert.Equal(t, "alpha", w.holder("alpha", "roam").Node)
}

// A target out of reach before the take left this node is no take at all: the hop is called off at once, not held.
func TestHopToANodeOutOfReachIsCalledOff(t *testing.T) {
	w := hopWorld(t)

	// No conversation, so the take is the first thing that would reach beta.
	w.as("alpha", func() { withRole(t, w.file("alpha"), "roam", func(rs *shift.RoleState) { rs.LastSession = "" }) })

	w.reach = false

	_, last := w.hopToEnd()
	assert.Contains(t, last, "called off")
	assert.Contains(t, last, "was not sent")
	w.hopEnd(false)
}

// A hop that may not be begun any more (here: uncommitted work in the role's own directory) is dropped, and the role is told so.
func TestHopDroppedAtItsBeginIsSaid(t *testing.T) {
	w := hopWorld(t)

	require.NoError(t, os.WriteFile(filepath.Join(w.repo("alpha"), "draft.txt"), []byte("half\n"), 0o600))

	out, err := w.hop("roam", "beta")
	require.NoError(t, err, out)

	id := w.idOf(out)

	_, err = w.hop("roam", "beta", "--resume", id)
	require.ErrorContains(t, err, "was not begun")

	w.as("alpha", func() {
		var told bool

		for _, l := range inboxOf(t, w.file("alpha"), "roam") {
			told = told || strings.Contains(l, "hop "+id+" of roam to beta was not begun")
		}

		assert.True(t, told, "the role is told: the drop was saved")
	})

	_, err = w.hop("roam", "beta", "--resume", id)
	require.ErrorContains(t, err, "no hop "+id, "the request is gone")
	w.hopEnd(false)
}

// beta holds roam by a later record and runs it; alpha, whose record is older, asks a hop: beta refuses it before it writes anything,
// and its own roam stays up.
func TestHopRefusedForALaterRecordLeavesTheTargetsRoleUp(t *testing.T) {
	w := hopWorld(t)

	w.as("beta", func() {
		a := over(&cli.App{Out: io.Discard, Err: io.Discard, CrewFile: w.file("beta")})
		require.NoError(t, a.WithState(func(s *shift.Shift) error {
			return s.TakeHolder("roam", crew.Holder{Node: "beta", Epoch: 1, Hop: "mv-0123456789ab"})
		}))
	})

	out, err := w.on("beta", "up", "roam")
	require.NoError(t, err, out)
	require.True(t, w.up("beta", "roam"))

	_, last := w.hopToEnd()
	assert.Contains(t, last, "called off")
	assert.Contains(t, last, "later than the hop's")

	assert.True(t, w.up("beta", "roam"), "beta's own roam stays up")
	assert.False(t, w.journal("beta", "roam"))
}

// A take running on beta when alpha asks is said so ("is taking it"): alpha keeps the hop open and asks again at its next step, and
// beta, its take gone, says it took nothing: the hop ends here.
func TestHopSettleWaitsWhileTheTargetIsTaking(t *testing.T) {
	w := hopWorld(t)

	var release func()

	w.as("beta", func() {
		var err error

		release, err = move.Lock(mustCrew(t, w.file("beta")).Layout(), "roam", 0)
		require.NoError(t, err)
	})

	out, err := w.hop("roam", "beta")
	require.NoError(t, err, out)

	id := w.idOf(out)

	out, err = w.hop("roam", "beta", "--resume", id)
	require.Error(t, err, out)
	assert.Contains(t, err.Error(), "is taking it")
	assert.True(t, w.journal("alpha", "roam"), "open while beta is taking")

	release()

	last := w.resumeToEnd(id)
	assert.True(t, strings.Contains(last, "went to beta") || strings.Contains(last, "called off"), last)
	w.hopEnd(strings.Contains(last, "went to beta"))
}

// A task's repository under the source's crew directory is the same one under the target's, when the two nodes keep the crew in
// different places; any other path stays as it is.
func TestHopReposFollowTheCrewDirectory(t *testing.T) {
	b := move.Bundle{Dir: "~/work", Tasks: []move.BTask{{ID: "T-1", Repo: "~/work/acme"}, {ID: "T-2", Repo: "~/workshop/acme"},
		{ID: "T-3", Repo: "~/other/acme"}, {ID: "T-4", Repo: "~/work"}, {ID: "T-5"}}}

	got := meshing.HopRepos(b, "~/w2")

	var repos []string
	for _, bt := range got.Tasks {
		repos = append(repos, bt.Repo)
	}

	assert.Equal(t, []string{"~/w2/acme", "~/workshop/acme", "~/other/acme", "~/w2", ""}, repos)
	assert.Equal(t, "~/work/acme", b.Tasks[0].Repo, "the bundle given is left as it was")
	assert.Equal(t, b, meshing.HopRepos(b, "~/work"), "the same directory: nothing moves")
}

func TestHopRefusesLocalExecution(t *testing.T) {
	w := hopWorld(t)
	out, err := w.on("alpha", "task", "new", "roam", "Check the offer")
	require.NoError(t, err, out)
	out, err = w.on("alpha", "execution", "save", "T-1", "--cursor", "read", "--next", "compare")
	require.NoError(t, err, out)
	w.as("alpha", func() { withRole(t, w.file("alpha"), "roam", func(rs *shift.RoleState) { rs.Inbox = nil }) })
	out, err = w.hop("roam", "beta")
	require.NoError(t, err, out)
	out, err = w.hop("roam", "beta", "--resume", w.idOf(out))
	require.ErrorContains(t, err, "local execution journal", out)
	require.Equal(t, "alpha", w.holder("alpha", "roam").Node)
	require.False(t, w.journal("alpha", "roam"))
	require.Empty(t, w.tasks("beta"))
}
