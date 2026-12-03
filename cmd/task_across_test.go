package cmd

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/message"
	"github.com/iamnikolie/zmina/internal/remotereq"
	"github.com/iamnikolie/zmina/internal/task"
)

var taskQueuedRe = regexp.MustCompile(`(?m)^queued (\S+): a task for (\S+) on (\S+)$`)

func taskRequestOf(t *testing.T, out string) string {
	t.Helper()

	m := taskQueuedRe.FindStringSubmatch(out)
	require.NotNil(t, m, out)

	return m[1]
}

// beat is the ticker's part on node for the task requests it holds.
func (w *linesWorld) beat(node string) {
	w.t.Helper()

	w.as(node, func(file string) {
		b := &app{crew: file, out: io.Discard, err: io.Discard}
		b.taskRequestBeat(time.Now())
	})
}

// tasks are the tasks on node's ledger.
func (w *linesWorld) tasks(node string) []task.Task {
	w.t.Helper()

	var all []task.Task

	w.as(node, func(file string) {
		c, err := crew.Load(file)
		require.NoError(w.t, err)

		all, err = taskStore(c).All()
		require.NoError(w.t, err)
	})

	return all
}

// records are node's records of task requests.
func (w *linesWorld) records(node string) []remotereq.Record {
	w.t.Helper()

	var all []remotereq.Record

	w.as(node, func(file string) {
		c, err := crew.Load(file)
		require.NoError(w.t, err)

		var unreadable map[string]string
		all, unreadable, err = remoteRequests(c).Scan()
		require.NoError(w.t, err)
		require.Empty(w.t, unreadable)
	})

	return all
}

// TestTaskAcrossNodesIsMadeByTheTickerThere: dev on alpha asks analyst on beta for a task. beta's receive only keeps the
// request; beta's beat makes T-1 with the request's reference, and alpha's message show names beta T-1 once alpha synced.
func TestTaskAcrossNodesIsMadeByTheTickerThere(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)

	out, err := w.on("alpha", "dev", "task", "new", "analyst", "pull", "the", "numbers", "--title", "Numbers",
		"--criteria", "a table", "--note", "by friday")
	require.NoError(t, err)

	id := taskRequestOf(t, out)
	assert.Contains(t, out, "queued "+id+": a task for analyst on beta\nhanded over to beta: no receipt yet\n")
	assert.Contains(t, out, "receipts: zmina message show "+id+" (created, with the task's id on beta, or refused, with why)")
	assert.Empty(t, w.tasks("alpha"), "nothing is made on alpha's own ledger")

	// The receive kept the request and made nothing.
	assert.Empty(t, w.tasks("beta"))

	recs := w.records("beta")
	require.Len(t, recs, 1)
	assert.Equal(t, remotereq.Received, recs[0].Step)
	assert.Equal(t, task.RemoteFrom{Node: "alpha", Crew: "acme", Role: "dev"}, recs[0].From)

	// beta's ticker makes it, once, however often it beats.
	w.beat("beta")
	w.beat("beta")

	got := w.tasks("beta")
	require.Len(t, got, 1)
	tk := got[0]
	assert.Equal(t, "T-1", tk.ID)
	assert.Equal(t, "analyst", tk.Role)
	assert.Equal(t, "pull the numbers", tk.Asked)
	assert.Equal(t, "Numbers", tk.Title)
	assert.Equal(t, "by friday", tk.Note)
	assert.Equal(t, []string{"a table"}, tk.Criteria)
	assert.Equal(t, "dev@alpha", tk.By, "a request is by its role there, never the owner's hand, the ticker or the dispatcher")
	require.NotNil(t, tk.RemoteRequest)
	assert.Equal(t, id, tk.RemoteRequest.ID)
	assert.Equal(t, task.RemoteFrom{Node: "alpha", Crew: "acme", Role: "dev"}, tk.RemoteRequest.From)
	assert.Empty(t, tk.Origin, "origin stays the move's")

	recs = w.records("beta")
	require.Len(t, recs, 1)
	assert.Equal(t, remotereq.Answered, recs[0].Step)
	assert.Equal(t, "T-1", recs[0].Task)

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	out, err = w.on("alpha", "", "message", "ls")
	require.NoError(t, err)
	assert.Regexp(t, `(?m)^`+regexp.QuoteMeta(id)+` · task · created beta T-1 \d\d:\d\d:\d\d · dev@alpha/acme → analyst@beta/acme · sent .* · Numbers$`, out)

	out, err = w.on("alpha", "", "message", "show", id)
	require.NoError(t, err)
	assert.Contains(t, out, id+" · task · created beta T-1 ")
	assert.Contains(t, out, "created by destination: beta T-1 at ")
	assert.NotContains(t, out, "pending:")
	assert.NotContains(t, out, "reported by destination", "a task request has no delivery stages")

	// beta's task show names who asked.
	out, err = w.on("beta", "", "task", "show", "T-1")
	require.NoError(t, err)
	assert.Contains(t, out, id)
	assert.Contains(t, out, "alpha")
}

// TestTaskAcrossWithItsWorktree: a repo is named as the crew there names it, under its dir; beta's ticker makes the task's
// worktree on beta's own branch.
func TestTaskAcrossWithItsWorktree(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)

	repo := filepath.Join(w.homeB, "api")
	require.NoError(t, os.MkdirAll(repo, 0o700))

	git := func(args ...string) {
		t.Helper()

		out, err := exec.Command("git", append([]string{"-C", repo, "-c", "user.email=t@t", "-c", "user.name=t"}, args...)...).CombinedOutput()
		require.NoError(t, err, string(out))
	}

	git("init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "a"), []byte("a"), 0o600))
	git("add", ".")
	git("commit", "-q", "-m", "a")

	out, err := w.on("alpha", "dev", "task", "new", "analyst", "--repo", "api", "--worktree", "fix", "it")
	require.NoError(t, err)
	id := taskRequestOf(t, out)

	w.beat("beta")

	got := w.tasks("beta")
	require.Len(t, got, 1)
	tk := got[0]
	assert.Equal(t, task.Open, tk.State, tk.Note)
	assert.NotEmpty(t, tk.Worktree)
	assert.DirExists(t, tk.Worktree)
	assert.True(t, strings.HasPrefix(tk.Branch, "zmina/beta-"), tk.Branch)
	assert.Equal(t, "main", tk.Base)

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	out, err = w.on("alpha", "", "message", "show", id)
	require.NoError(t, err)
	assert.Contains(t, out, "created beta T-1")
}

// TestTaskAcrossRefusesWhatOnlyItsNodeSets: a task across nodes carries only the fields a task there takes; the rest is
// that node's dispatcher's, and nothing is queued.
func TestTaskAcrossRefusesWhatOnlyItsNodeSets(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)

	for _, flags := range [][]string{
		{"--check", "make test"},
		{"--url", "https://example.com"},
		{"--budget", "5"},
		{"--loop"},
		{"--base", "main", "--repo", "api", "--worktree"},
	} {
		args := append([]string{"task", "new", "analyst", "x"}, flags...)
		_, err := w.on("alpha", "dev", args...)
		require.ErrorContains(t, err, "analyst is placed on beta: a task for it carries only --title, --project, --repo, --worktree, --criteria, --note", flags)
		require.ErrorContains(t, err, "ask the dispatcher on beta", flags)
		require.ErrorContains(t, err, flags[0], flags)
	}

	for _, repo := range []string{"/srv/api", "~/api", "../api", "a/../../api"} {
		_, err := w.on("alpha", "dev", "task", "new", "analyst", "--repo", repo, "x")
		require.ErrorContains(t, err, "analyst is placed on beta: repo", repo)
	}

	_, err := w.on("alpha", "dev", "task", "new", "analyst", "--worktree", "x")
	require.ErrorContains(t, err, "a worktree needs a repo")

	// The owner's hand asks no role across nodes: a role does, as itself.
	_, err = w.on("alpha", "", "task", "new", "analyst", "x")
	require.ErrorContains(t, err, "analyst is placed on beta, not on this node (alpha)")
	require.ErrorContains(t, err, "a task for it from here goes from a role of this crew placed here")

	me, err := mesh.Open(filepath.Join(w.homeA, ".zmina", "mesh"))
	require.NoError(t, err)
	outbox, err := me.Outbox()
	require.NoError(t, err)
	assert.Empty(t, outbox)
}

// TestTaskAcrossRefusedByTheTickerThere: a repo the crew there does not hold is refused by beta's ticker; the refusal comes
// back with its reason, dev is told, and no task is made.
func TestTaskAcrossRefusedByTheTickerThere(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)

	out, err := w.on("alpha", "dev", "task", "new", "analyst", "--repo", "nope", "x")
	require.NoError(t, err)
	id := taskRequestOf(t, out)

	w.beat("beta")
	assert.Empty(t, w.tasks("beta"))

	recs := w.records("beta")
	require.Len(t, recs, 1)
	assert.Equal(t, remotereq.Answered, recs[0].Step)
	assert.Contains(t, recs[0].Reason, "no repository nope of crew acme on beta")

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	out, err = w.on("alpha", "", "message", "show", id)
	require.NoError(t, err)
	assert.Contains(t, out, id+" · task · refused: no repository nope of crew acme on beta")

	in := w.inbox("alpha", "dev")
	require.NotEmpty(t, in)
	assert.Contains(t, in[len(in)-1], "your task request "+id+" for analyst on beta was refused there, no task was made: ")
}

// TestTaskAcrossRefusedAtTheReceive: the receive's checks are a line's; a role not placed on beta is refused there at once.
func TestTaskAcrossRefusedAtTheReceive(t *testing.T) {
	w := newLinesWorld(t, linesCrew("%s", linesNodes, linesRoles),
		linesCrew("%s", linesNodes, "  dev: {place: alpha}\n  analyst: {place: alpha}\n"))

	out, err := w.on("alpha", "dev", "task", "new", "analyst", "x")
	require.NoError(t, err)
	id := taskRequestOf(t, out)
	assert.Contains(t, out, "handed over to beta: refused: analyst is placed on alpha, not on beta: a task for it is not carried on")
	assert.Empty(t, w.records("beta"))

	out, err = w.on("alpha", "", "message", "show", id)
	require.NoError(t, err)
	assert.Contains(t, out, "rejected by destination: ")
}

// forgeTask queues a task request from dev on alpha with a payload alpha's task new would not write, and hands it to beta.
func (w *linesWorld) forgeTask(payload string) string {
	w.t.Helper()

	me, err := mesh.Open(filepath.Join(w.homeA, ".zmina", "mesh"))
	require.NoError(w.t, err)

	now := time.Now()
	rid, err := mesh.NewRequestID(me.Name, now)
	require.NoError(w.t, err)

	b := mesh.CrewBody{V: mesh.CrewBodyVersion, Kind: mesh.KindTaskRequest, RequestID: rid, FromRole: "dev", ToRole: "analyst",
		Payload: json.RawMessage(payload)}
	to := mesh.Address{Node: "beta", Crew: "acme"}
	e, err := me.NewCrewEnvelope("acme", to, b, now)
	require.NoError(w.t, err)

	c, err := crew.Load(w.fileA)
	require.NoError(w.t, err)
	require.NoError(w.t, crewLineStore(c).SaveOut(message.CrewLineOut{RequestID: rid, Kind: mesh.KindTaskRequest, Envelope: e.ID,
		From: mesh.Address{Node: "alpha", Crew: "acme"}.String(), FromRole: "dev", To: to.String(), ToRole: "analyst", Head: "forged",
		Sent: now}))
	require.NoError(w.t, me.Queue(e))

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(w.t, err)

	return rid
}

// TestTaskAcrossReceiverChecksTheFieldsItself: beta checks what it takes whatever alpha's command did: a path for a repo, a
// worktree with none, a path out through .. are refused at the receive (a field a task across does not carry does not decode:
// internal/mesh).
func TestTaskAcrossReceiverChecksTheFieldsItself(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)

	for payload, reason := range map[string]string{
		`{"asked":"x","repo":"/etc"}`:      "repository of the crew there is named by its directory under the crew's dir, never by a path",
		`{"asked":"x","worktree":true}`:    "a worktree needs a repo",
		`{"asked":"x","repo":"a/../../b"}`: "plainly",
	} {
		id := w.forgeTask(payload)

		out, err := w.on("alpha", "", "message", "show", id)
		require.NoError(t, err)
		assert.Contains(t, out, "rejected by destination: ", payload)
		assert.Contains(t, out, reason, payload)
	}

	assert.Empty(t, w.records("beta"))
}
