package meshing_test

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/meshing"
	"github.com/iamnikolie/zmina/internal/cli/ops/crewline"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/message"
	"github.com/iamnikolie/zmina/internal/remotereq"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
		b := over(&cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard})
		b.TaskRequestBeat(time.Now())
	})
}

// tasks are the tasks on node's ledger.
func (w *linesWorld) tasks(node string) []task.Task {
	w.t.Helper()

	var all []task.Task

	w.as(node, func(file string) {
		c, err := crew.Load(file)
		require.NoError(w.t, err)

		all, err = cli.TaskStore(c).All()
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
		all, unreadable, err = meshing.RemoteRequests(c).Scan()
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
	assert.Contains(t, out, "receipts: zmina lines receipts show "+id+" (created, with the task's id on beta, or refused, with why)")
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

	git := testgit.In(t, repo)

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
// set where the task is made, and nothing is queued.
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
		require.ErrorContains(t, err, "set them where the task is made, on beta (zmina task new analyst", flags)
		require.NotContains(t, err.Error(), "dispatcher", flags)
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
	require.NoError(w.t, crewline.CrewLineStore(c).SaveOut(message.CrewLineOut{RequestID: rid, Kind: mesh.KindTaskRequest, Envelope: e.ID,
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

// under runs fn on node under its state lock, with its store of task requests: a ticker's step done by hand, the rest of the
// beat left out (a beat cut short).
func (w *linesWorld) under(node string, fn func(b *meshing.Mesh, s *shift.Shift, store *remotereq.Store)) {
	w.t.Helper()

	w.as(node, func(file string) {
		b := over(&cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard})
		require.NoError(w.t, b.WithState(func(s *shift.Shift) error {
			fn(b, s, meshing.RemoteRequests(s.Crew))

			return nil
		}))
	})
}

// runsClaudeOnBeta gives beta's crew file a stand-in for claude, so a role started there is up.
func (w *linesWorld) runsClaudeOnBeta() {
	w.t.Helper()

	claude := filepath.Join(w.t.TempDir(), "claude")
	require.NoError(w.t, os.WriteFile(claude, []byte(fakeClaude), 0o700))

	raw, err := os.ReadFile(w.fileB)
	require.NoError(w.t, err)
	require.NoError(w.t, os.WriteFile(w.fileB, []byte(strings.Replace(string(raw), "dir: ~\n",
		"dir: ~\nclaude: "+claude+"\nremote_control: false\n", 1)), 0o600))
}

// handedTo reports whether node's task show of id names a hand-out to role.
func (w *linesWorld) handedTo(node, id, role string) bool {
	w.t.Helper()

	out, err := w.on(node, "", "task", "show", id)
	require.NoError(w.t, err)

	return strings.Contains(out, "to "+role) && strings.Contains(out, "handoff: ")
}

// TestTaskAcrossIsHandedOnALaterBeat: a beat cut short after the request was answered, before its task was handed, leaves the
// task with no hand-out; the next beat that finds analyst up hands it, once.
func TestTaskAcrossIsHandedOnALaterBeat(t *testing.T) {
	needTmux(t)

	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)
	w.runsClaudeOnBeta()

	_, err := w.on("beta", "", "up", "analyst")
	require.NoError(t, err)

	_, err = w.on("alpha", "dev", "task", "new", "analyst", "x")
	require.NoError(t, err)

	w.under("beta", func(b *meshing.Mesh, s *shift.Shift, store *remotereq.Store) {
		pending, _, err := store.Pending()
		require.NoError(t, err)

		lines, err := b.TakeUpRequests(s, store, pending)
		require.NoError(t, err)
		assert.Empty(t, lines)
	})

	recs := w.records("beta")
	require.Len(t, recs, 1)
	require.Equal(t, remotereq.Answered, recs[0].Step)

	got := w.tasks("beta")
	require.Len(t, got, 1)
	assert.Nil(t, got[0].Delivery, "answered, not handed: the beat was cut there")

	w.beat("beta")

	got = w.tasks("beta")
	require.Len(t, got, 1)
	require.NotNil(t, got[0].Delivery, "the next beat hands it")
	assert.Equal(t, "analyst", got[0].Delivery.Role)
	gen := got[0].Delivery.Gen

	w.beat("beta")
	assert.Equal(t, gen, w.tasks("beta")[0].Delivery.Gen, "handed once")
}

// TestTaskAcrossOneBadRequestLeavesTheOthersDone: a request whose reserved task file does not read waits, and the beat saves
// what it did for the others: the good one is made, answered and handed.
func TestTaskAcrossOneBadRequestLeavesTheOthersDone(t *testing.T) {
	needTmux(t)

	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)
	w.runsClaudeOnBeta()

	_, err := w.on("beta", "", "up", "analyst")
	require.NoError(t, err)

	out, err := w.on("alpha", "dev", "task", "new", "analyst", "bad")
	require.NoError(t, err)
	bad := taskRequestOf(t, out)

	out, err = w.on("alpha", "dev", "task", "new", "analyst", "good")
	require.NoError(t, err)
	good := taskRequestOf(t, out)

	// bad was reserved T-1 by a beat cut short, and its task file is damaged.
	w.under("beta", func(_ *meshing.Mesh, s *shift.Shift, store *remotereq.Store) {
		r, err := store.Get(task.RemoteFrom{Node: "alpha", Crew: "acme", Role: "dev"}, bad)
		require.NoError(t, err)

		r, err = store.Reserve(r, cli.TaskStore(s.Crew), time.Now())
		require.NoError(t, err)
		require.Equal(t, "T-1", r.Task)
		require.NoError(t, os.MkdirAll(cli.TaskStore(s.Crew).Dir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(cli.TaskStore(s.Crew).Dir, "T-1.json"), []byte("{"), 0o600))
	})

	w.beat("beta")

	byID := map[string]remotereq.Record{}
	for _, r := range w.records("beta") {
		byID[r.ID] = r
	}

	assert.Equal(t, remotereq.Reserved, byID[bad].Step, "it waits")
	require.Equal(t, remotereq.Answered, byID[good].Step)
	require.Equal(t, "T-2", byID[good].Task)
	assert.True(t, w.handedTo("beta", "T-2", "analyst"), "its hand-out is saved")
}

// TestTaskAcrossResumesATaskMadeBeforeTheRulesChanged: a beat cut short after the task was written, the record still reserved,
// then the crew file there no longer lets dev ask: the task is there, so the request is answered created, never refused.
func TestTaskAcrossResumesATaskMadeBeforeTheRulesChanged(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)

	out, err := w.on("alpha", "dev", "task", "new", "analyst", "x")
	require.NoError(t, err)
	id := taskRequestOf(t, out)

	w.under("beta", func(_ *meshing.Mesh, s *shift.Shift, store *remotereq.Store) {
		r, err := store.Get(task.RemoteFrom{Node: "alpha", Crew: "acme", Role: "dev"}, id)
		require.NoError(t, err)

		r, err = store.Reserve(r, cli.TaskStore(s.Crew), time.Now())
		require.NoError(t, err)

		_, err = cli.TaskStore(s.Crew).AddAt(task.Task{ID: r.Task, Role: "analyst", Asked: "x", By: "dev@alpha", RemoteRequest: r.Ref()},
			time.Now())
		require.NoError(t, err)
	})

	raw, err := os.ReadFile(w.fileB)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(w.fileB, []byte(strings.Replace(string(raw), "dev: {place: alpha}", "dev: {place: beta}", 1)), 0o600))

	w.beat("beta")

	recs := w.records("beta")
	require.Len(t, recs, 1)
	assert.Equal(t, remotereq.Answered, recs[0].Step)
	assert.Empty(t, recs[0].Reason, "not refused: its task is made")

	got := w.tasks("beta")
	require.Len(t, got, 1)
	assert.Equal(t, task.Open, got[0].State)

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	out, err = w.on("alpha", "", "message", "show", id)
	require.NoError(t, err)
	assert.Contains(t, out, "created beta T-1")
}

// TestTaskAcrossRecoversItsWorktree: a beat cut short while git made the task's worktree leaves the task with its path and an
// empty directory there: the next beat makes the worktree; a directory that holds something keeps the request waiting, the task
// open and what is there as it is.
func TestTaskAcrossRecoversItsWorktree(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)

	repo := filepath.Join(w.homeB, "api")
	require.NoError(t, os.MkdirAll(repo, 0o700))

	testgit.Run(t, repo, "init", "-q", "-b", "main")
	testgit.Run(t, repo, "commit", "-q", "--allow-empty", "-m", "a")

	// made is the request's task made by a beat cut short before its worktree: its path recorded, the directory made with fill.
	made := func(fill func(dir string)) (string, task.Task) {
		t.Helper()

		out, err := w.on("alpha", "dev", "task", "new", "analyst", "--repo", "api", "--worktree", "fix", "it")
		require.NoError(t, err)
		id := taskRequestOf(t, out)

		var tk task.Task

		w.under("beta", func(b *meshing.Mesh, s *shift.Shift, store *remotereq.Store) {
			r, err := store.Get(task.RemoteFrom{Node: "alpha", Crew: "acme", Role: "dev"}, id)
			require.NoError(t, err)

			var p mesh.TaskRequest
			require.NoError(t, json.Unmarshal(r.Payload, &p))

			want, why := b.RequestedTask(s, r, p)
			require.Empty(t, why)

			r, tk, err = store.Make(r, cli.TaskStore(s.Crew), want, time.Now())
			require.NoError(t, err)
			require.Equal(t, remotereq.Created, r.Step)

			tk.Worktree = filepath.Join(b.Ledger(s).Worktrees, "api-"+tk.ID)
			require.NoError(t, cli.TaskStore(s.Crew).Put(tk))
			require.NoError(t, os.MkdirAll(tk.Worktree, 0o700))
			fill(tk.Worktree)
		})

		return id, tk
	}

	emptyID, empty := made(func(string) {})

	busyID, busy := made(func(dir string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "notes"), []byte("n"), 0o600))
	})

	w.beat("beta")

	byID := map[string]remotereq.Record{}
	for _, r := range w.records("beta") {
		byID[r.ID] = r
	}

	require.Equal(t, remotereq.Answered, byID[emptyID].Step)
	assert.FileExists(t, filepath.Join(empty.Worktree, ".git"), "a worktree now")

	for _, tk := range w.tasks("beta") {
		assert.Equal(t, task.Open, tk.State, tk.ID+": "+tk.Note)
	}

	assert.Equal(t, remotereq.Created, byID[busyID].Step, "it waits")
	assert.FileExists(t, filepath.Join(busy.Worktree, "notes"))
	assert.NoFileExists(t, filepath.Join(busy.Worktree, ".git"))
}

// recoveredOnce checks, on node, that its one task's hand-out reached analyst once (its line was submitted, or waits in
// the queue once) and returns its hand-out number.
func (w *linesWorld) recoveredOnce(node string) int {
	w.t.Helper()

	got := w.tasks(node)
	require.Len(w.t, got, 1)
	require.NotNil(w.t, got[0].Delivery)

	var queued int

	w.as(node, func(file string) {
		st, err := shift.Read(filepath.Dir(file))
		require.NoError(w.t, err)

		for _, l := range st.Role("analyst").Inbox {
			if l == got[0].Delivery.Line {
				queued++
			}
		}
	})

	assert.LessOrEqual(w.t, queued, 1, "never queued twice")
	assert.True(w.t, !got[0].Delivery.SentAt.IsZero() || queued == 1, "handed: submitted, or its line waits")

	return got[0].Delivery.Gen
}

// TestTaskAcrossHandsADeliveryWhoseStateWasNotSaved: a hand-out writes the task's delivery before its line is queued in the
// state; a beat cut short between the two (a crash, a state that did not save) leaves a delivery nothing shows reached the
// role. The next beat hands it, as the same hand-out, and the one after hands nothing more.
func TestTaskAcrossHandsADeliveryWhoseStateWasNotSaved(t *testing.T) {
	needTmux(t)

	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)
	w.runsClaudeOnBeta()

	_, err := w.on("beta", "", "up", "analyst")
	require.NoError(t, err)

	_, err = w.on("alpha", "dev", "task", "new", "analyst", "x")
	require.NoError(t, err)

	w.under("beta", func(b *meshing.Mesh, s *shift.Shift, store *remotereq.Store) {
		pending, _, err := store.Pending()
		require.NoError(t, err)

		_, err = b.TakeUpRequests(s, store, pending)
		require.NoError(t, err)
	})

	// The hand-out, its state never saved: only the task's delivery is on disk.
	w.as("beta", func(file string) {
		b := over(&cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard})
		s, err := b.NewShift()
		require.NoError(t, err)

		s.State, err = shift.Read(filepath.Dir(file))
		require.NoError(t, err)

		tasks, err := cli.TaskStore(s.Crew).All()
		require.NoError(t, err)
		require.Len(t, tasks, 1)

		_, err = s.HandTask("analyst", tasks[0])
		require.NoError(t, err)
	})

	lost := w.tasks("beta")[0].Delivery
	require.NotNil(t, lost)
	require.True(t, lost.SentAt.IsZero())

	w.beat("beta")

	gen := w.recoveredOnce("beta")
	assert.Equal(t, lost.Gen, gen, "the same hand-out, not a new one")

	w.beat("beta")
	assert.Equal(t, gen, w.recoveredOnce("beta"), "handed once")
}

// TestTaskAcrossHandsADeliveryItsQueueRefused: a full queue refuses the line of a hand-out whose delivery is written; the
// beat says so, and a later one, with room in the queue, hands it.
func TestTaskAcrossHandsADeliveryItsQueueRefused(t *testing.T) {
	needTmux(t)

	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)
	w.runsClaudeOnBeta()

	_, err := w.on("beta", "", "up", "analyst")
	require.NoError(t, err)

	_, err = w.on("alpha", "dev", "task", "new", "analyst", "x")
	require.NoError(t, err)

	w.under("beta", func(b *meshing.Mesh, s *shift.Shift, store *remotereq.Store) {
		pending, _, err := store.Pending()
		require.NoError(t, err)

		_, err = b.TakeUpRequests(s, store, pending)
		require.NoError(t, err)

		for i := 0; ; i++ {
			if s.Queue("analyst", fmt.Sprintf("line %d", i)) != nil {
				break
			}
		}
	})

	w.beat("beta")

	got := w.tasks("beta")
	require.Len(t, got, 1)
	require.NotNil(t, got[0].Delivery, "the delivery is written before the queue refuses its line")

	w.as("beta", func(file string) {
		st, err := shift.Read(filepath.Dir(file))
		require.NoError(t, err)
		assert.NotContains(t, st.Role("analyst").Inbox, got[0].Delivery.Line)
	})

	_, err = w.on("beta", "", "queue", "drop", "analyst", "--all")
	require.NoError(t, err)

	w.beat("beta")

	gen := w.recoveredOnce("beta")
	assert.Equal(t, got[0].Delivery.Gen, gen)

	w.beat("beta")
	assert.Equal(t, gen, w.recoveredOnce("beta"), "handed once")
}
