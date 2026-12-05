package task

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/record"
)

func TestStore(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)

	a, err := s.Add(Task{Role: "dev", Asked: "fix the login"}, now)
	require.NoError(t, err)
	assert.Equal(t, "T-1", a.ID)
	assert.Equal(t, Open, a.State)

	for range 9 {
		_, err = s.Add(Task{Role: "designer", Asked: "x"}, now)
		require.NoError(t, err)
	}

	all, err := s.All()
	require.NoError(t, err)
	require.Len(t, all, 10)
	assert.Equal(t, "T-10", all[9].ID, "ordered by number, not by name")

	got, err := s.Get("t-1")
	require.NoError(t, err)
	assert.Equal(t, "fix the login", got.Asked)

	got.State = Done
	require.NoError(t, s.Put(got))
	assert.Len(t, s.Active(), 9)

	_, err = s.Get("99")
	assert.Error(t, err)

	_, err = ParseState("finished")
	assert.Error(t, err)
}

func TestLegacyWaitingIsWaiting(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)

	a, err := s.Add(Task{Role: "dev", Asked: "x"}, now)
	require.NoError(t, err)

	a.State = "waiting-alex"
	require.NoError(t, s.Put(a))

	got, err := s.Get(a.ID)
	require.NoError(t, err)
	assert.Equal(t, Waiting, got.State, "a file written under the old name reads as waiting")
	assert.Len(t, s.Active(), 1)

	st, err := ParseState("waiting-alex")
	require.NoError(t, err)
	assert.Equal(t, Waiting, st)
}

func TestDamagedFileIsNeverWrittenOver(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)

	for range 2 {
		_, err := s.Add(Task{Role: "dev", Asked: "x"}, now)
		require.NoError(t, err)
	}

	broken := filepath.Join(s.Dir, "T-3.json")
	require.NoError(t, os.WriteFile(broken, []byte(`{"id": "T-3", "state": `), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(s.Dir, "T-4.json"), []byte(`{"id": "T-9", "state": "open"}`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(s.Dir, "T-5.json"), []byte(`{"id": "T-5", "state": "paused"}`), 0o600))

	next, err := s.Add(Task{Role: "dev", Asked: "y"}, now)
	require.NoError(t, err)
	assert.Equal(t, "T-6", next.ID, "numbered above every file, readable or not")

	raw, _ := os.ReadFile(broken)
	assert.Equal(t, `{"id": "T-3", "state": `, string(raw), "untouched")

	tasks, problems, err := s.Scan()
	require.NoError(t, err)
	require.Len(t, problems, 3)
	assert.Contains(t, problems[0], "T-3")
	assert.Contains(t, problems[1], `the file says it is "T-9"`)
	assert.Contains(t, problems[2], `unknown state "paused"`)

	var ids []string
	for _, t := range tasks {
		ids = append(ids, t.ID)
	}

	assert.Equal(t, []string{"T-1", "T-2", "T-5", "T-6"}, ids)
	assert.Len(t, s.Active(), 4, "an unknown state holds its role")

	require.ErrorIs(t, s.write(Task{ID: "T-6"}, true), ErrExists)
}

func TestHeadlineAndWhere(t *testing.T) {
	tk := Task{Asked: strings.Repeat("rework the landing page ", 10), Repo: "/src/kreida"}
	assert.Len(t, []rune(tk.Headline()), titleMax, "the asked text, cut")
	assert.True(t, strings.HasSuffix(tk.Headline(), "…"))
	assert.Equal(t, "kreida", tk.Where(), "the repo's directory name")

	tk.Title, tk.Project = "Лендинг kreida — переделка", "kreida-cloud"
	assert.Equal(t, "Лендинг kreida — переделка", tk.Headline())
	assert.Equal(t, "kreida-cloud", tk.Where())
	assert.Empty(t, Task{}.Where())
}

func TestRouteIsOptionalInTheRecord(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)

	plain, err := s.Add(Task{Role: "dev", Asked: "a plain task"}, now)
	require.NoError(t, err)

	routed, err := s.Add(Task{Role: "dev", Asked: "a routed task", Route: &Route{Rule: 0, Name: "other crew", Why: "repo under acme-lg"}}, now)
	require.NoError(t, err)

	byHand, err := s.Add(Task{Role: "dev3", Asked: "a hand pick", Route: &Route{Rule: 6, Name: "pool by limits", Why: "w", Said: "dev2", Override: "alex named it"}}, now)
	require.NoError(t, err)

	raw, err := os.ReadFile(filepath.Join(s.Dir, plain.ID+".json"))
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "route", "no routes, no key")

	raw, err = os.ReadFile(filepath.Join(s.Dir, routed.ID+".json"))
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"rule": 0`, "rule 0 is a rule")
	assert.NotContains(t, string(raw), "said")
	assert.NotContains(t, string(raw), "override")

	got, err := s.Get(byHand.ID)
	require.NoError(t, err)
	assert.Equal(t, &Route{Rule: 6, Name: "pool by limits", Why: "w", Said: "dev2", Override: "alex named it"}, got.Route)

	got, err = s.Get(plain.ID)
	require.NoError(t, err)
	assert.Nil(t, got.Route)

	// A task file written before the field existed reads, and keeps no route when it is written again.
	require.NoError(t, os.WriteFile(filepath.Join(s.Dir, "T-9.json"),
		[]byte(`{"id":"T-9","role":"dev","asked":"old","state":"open","created":"2026-10-01T10:00:00Z","updated":"2026-10-01T10:00:00Z"}`), 0o600))

	old, err := s.Get("T-9")
	require.NoError(t, err)
	assert.Nil(t, old.Route)
	require.NoError(t, s.Put(old))

	raw, err = os.ReadFile(filepath.Join(s.Dir, "T-9.json"))
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "route")
}

// A task file written before criteria existed reads as it did; one with criteria keeps them in order, and a task
// without any leaves the key out of its file.
func TestCriteriaRoundTripAndOldFiles(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)

	old := `{"id":"T-1","role":"dev","asked":"fix the login","state":"open","created":"2026-10-26T12:00:00Z","updated":"2026-10-26T12:00:00Z"}`
	require.NoError(t, os.WriteFile(filepath.Join(s.Dir, "T-1.json"), []byte(old), 0o600))

	got, err := s.Get("T-1")
	require.NoError(t, err)
	assert.Empty(t, got.Criteria)
	assert.Equal(t, "fix the login", got.Asked)

	require.NoError(t, s.Put(got))
	raw, err := os.ReadFile(filepath.Join(s.Dir, "T-1.json"))
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "criteria", "a task without criteria writes no key")

	added, err := s.Add(Task{Role: "dev", Asked: "x", Criteria: []string{"tests pass", "the login form shows an error, not a blank page"}}, now)
	require.NoError(t, err)

	raw, err = os.ReadFile(filepath.Join(s.Dir, added.ID+".json"))
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"criteria": [`)

	got, err = s.Get(added.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"tests pass", "the login form shows an error, not a blank page"}, got.Criteria)
}

func TestCleanCriteria(t *testing.T) {
	got, err := CleanCriteria([]string{"  one  ", "two"})
	require.NoError(t, err)
	assert.Equal(t, []string{"one", "two"}, got)

	got, err = CleanCriteria(nil)
	require.NoError(t, err)
	assert.Empty(t, got)

	_, err = CleanCriteria([]string{"one", " "})
	assert.ErrorContains(t, err, "not empty")

	_, err = CleanCriteria([]string{"first line\nsecond line"})
	assert.ErrorContains(t, err, "one line")
}

// A task file written before checks existed reads as it did, and writes back without a check; one with a check and a
// closure that records it reads back whole.
func TestCheckFieldsAreOptionalInTheFile(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	require.NoError(t, os.MkdirAll(s.Dir, 0o700))

	old := `{"id": "T-1", "role": "dev", "asked": "x", "state": "done", "created": "2026-10-26T12:00:00Z",
  "updated": "2026-10-26T12:00:00Z", "closed": {"by": "dev", "at": "2026-10-26T12:00:00Z", "state": "done"}}`
	require.NoError(t, os.WriteFile(filepath.Join(s.Dir, "T-1.json"), []byte(old), 0o600))

	got, err := s.Get("T-1")
	require.NoError(t, err)
	assert.Nil(t, got.Check)
	assert.Nil(t, got.Closed.Check)
	assert.Nil(t, got.Closed.Unchecked)

	require.NoError(t, s.Put(got))

	raw, err := os.ReadFile(filepath.Join(s.Dir, "T-1.json"))
	require.NoError(t, err)
	assert.NotContains(t, string(raw), `"check"`)
	assert.NotContains(t, string(raw), `"unchecked"`)

	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)
	got.Check = &donecheck.Spec{Run: "make test", Timeout: "5m", Commit: true}
	got.Closed.Check = &donecheck.Result{Run: "make test", Source: donecheck.FromTask, Commit: "abc123", At: now,
		DurationMS: 1500, Output: "ok"}
	got.Closed.Unchecked = &Unchecked{By: "hand", Run: "make test"}
	require.NoError(t, s.Put(got))

	again, err := s.Get("T-1")
	require.NoError(t, err)
	assert.Equal(t, got, again)
}

// A task file written before reviews were made by zmina reads as it did, and writes back without the review keys; one that is a
// review, and one whose closing names the review due, read back whole.
func TestReviewFieldsAreOptionalInTheFile(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	require.NoError(t, os.MkdirAll(s.Dir, 0o700))

	old := `{"id": "T-1", "role": "dev", "asked": "x", "state": "done", "created": "2026-10-26T12:00:00Z",
  "updated": "2026-10-26T12:00:00Z", "closed": {"by": "dev", "at": "2026-10-26T12:00:00Z", "state": "done"}}`
	require.NoError(t, os.WriteFile(filepath.Join(s.Dir, "T-1.json"), []byte(old), 0o600))

	got, err := s.Get("T-1")
	require.NoError(t, err)
	assert.Nil(t, got.Review)
	assert.Nil(t, got.Closed.Review)

	require.NoError(t, s.Put(got))

	raw, err := os.ReadFile(filepath.Join(s.Dir, "T-1.json"))
	require.NoError(t, err)
	assert.NotContains(t, string(raw), `"review"`)

	got.Closed.Review = &ReviewDue{Round: 1, Task: "T-2"}
	require.NoError(t, s.Put(got))

	review := Task{ID: "T-2", Role: "reviewer", Asked: "x", State: Done, Created: got.Created, Updated: got.Updated,
		Review: &Review{Of: "T-1", Round: 1, Verdict: VerdictReject}}
	require.NoError(t, s.Put(review))

	for _, want := range []Task{got, review} {
		again, err := s.Get(want.ID)
		require.NoError(t, err)
		assert.Equal(t, want, again)
	}
}

// A task file written before hand-outs were counted reads with generation 0 and writes back without the keys; one with a
// generation, a closure under it and late reports reads back whole.
func TestGenerationFieldsAreOptionalInTheFile(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	require.NoError(t, os.MkdirAll(s.Dir, 0o700))

	old := `{"id": "T-1", "role": "dev", "asked": "x", "state": "done", "created": "2026-10-26T12:00:00Z",
  "updated": "2026-10-26T12:00:00Z", "result": {"revision": "ab", "at": "2026-10-26T12:00:00Z"},
  "delivery": {"id": "pkt", "role": "dev", "runtime": "claude", "home": "/h", "line": "l", "task_updated": "2026-10-26T12:00:00Z",
  "queued_at": "2026-10-26T12:00:00Z"}, "closed": {"by": "dev", "at": "2026-10-26T12:00:00Z", "state": "done"}}`
	require.NoError(t, os.WriteFile(filepath.Join(s.Dir, "T-1.json"), []byte(old), 0o600))

	got, err := s.Get("T-1")
	require.NoError(t, err)
	assert.Zero(t, got.Delivery.Gen)
	assert.Zero(t, got.Result.Gen)
	assert.Zero(t, got.Closed.Gen)
	assert.Empty(t, got.Late)

	require.NoError(t, s.Put(got))

	raw, err := os.ReadFile(filepath.Join(s.Dir, "T-1.json"))
	require.NoError(t, err)

	for _, key := range []string{`"gen"`, `"unbound"`, `"late"`} {
		assert.NotContains(t, string(raw), key)
	}

	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)
	got.Delivery.Gen, got.Result.Gen, got.Closed.Gen, got.Closed.Unbound = 3, 3, 3, true
	got.Late = []Late{{At: now, What: "result", Revision: "cd", By: "dev", Session: "sess-a", Gen: 3}}
	require.NoError(t, s.Put(got))

	again, err := s.Get("T-1")
	require.NoError(t, err)
	assert.Equal(t, got, again)
}

// The next hand-out is one over the last delivery, and over any record or closing a delivery that was put back had
// made: a number is not given to two sessions.
func TestNextGenIsNeverAGivenOne(t *testing.T) {
	assert.Equal(t, 1, Task{}.NextGen(), "a task never handed out")
	assert.Equal(t, 4, Task{Delivery: &Delivery{Gen: 3}}.NextGen())
	assert.Equal(t, 6, Task{Delivery: &Delivery{Gen: 3}, Result: &record.Ref{Gen: 5}}.NextGen())
	assert.Equal(t, 7, Task{Delivery: &Delivery{Gen: 3}, Checkpoint: &record.Ref{Gen: 6}}.NextGen())
	assert.Equal(t, 8, Task{Closed: &Closure{Gen: 7}}.NextGen())
	assert.Equal(t, 5, Task{Delivery: &Delivery{Gen: 3}, Late: []Late{{Gen: 4}}}.NextGen(),
		"a number a late report was told under is not given again: the told-once check would silence the next hand-out's")
}

func TestLateRevisionIsOneKeptThatIsNotTheTasksOwn(t *testing.T) {
	tk := Task{Result: &record.Ref{Revision: "own"}, Late: []Late{{What: "result", Revision: "late", Gen: 2},
		{What: "result", Revision: "own", Gen: 2}, {What: "checkpoint", Revision: "cp", Gen: 2}}}

	assert.True(t, tk.LateRevision("result", "late"))
	assert.False(t, tk.LateRevision("result", "own"), "it is the task's result: not late, whatever was said of it")
	assert.False(t, tk.LateRevision("result", "never-kept"))
	assert.False(t, tk.LateRevision("result", "cp"), "a checkpoint is no result")
	assert.True(t, tk.LateRevision("checkpoint", "cp"))

	assert.True(t, tk.TakeLate("result", "late"))
	assert.False(t, tk.LateRevision("result", "late"), "the session that holds the task saved it: it is the task's now")
	assert.False(t, tk.TakeLate("result", "late"), "once")
	assert.False(t, tk.TakeLate("result", "never-kept"))
	assert.True(t, tk.Late[0].Taken)
	assert.False(t, tk.Late[2].Taken)
}

func TestLateReportsAreTheSameOnlyForTheSameCallerOnTheSameHandOut(t *testing.T) {
	l := Late{What: "result", Revision: "ab", By: "dev", Session: "sess-a", Gen: 2}

	assert.True(t, l.Same(l))

	same := l
	same.At = time.Now()
	assert.True(t, l.Same(same), "the time is no part of it")

	for _, o := range []Late{
		{What: "checkpoint", Revision: "ab", By: "dev", Session: "sess-a", Gen: 2},
		{What: "result", Revision: "cd", By: "dev", Session: "sess-a", Gen: 2},
		{What: "result", Revision: "ab", By: "review", Session: "sess-a", Gen: 2},
		{What: "result", Revision: "ab", By: "dev", Session: "sess-b", Gen: 2},
		{What: "result", Revision: "ab", By: "dev", Session: "sess-a", Gen: 3},
	} {
		assert.False(t, l.Same(o), "%+v", o)
	}
}

// A text that names its own id is built once the task is numbered and written with it: one write, no second.
func TestAddFuncFillsTheTaskBeforeItIsWritten(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)

	_, err := s.Add(Task{Role: "dev", Asked: "first"}, now)
	require.NoError(t, err)

	got, err := s.AddFunc(Task{Role: "dev"}, now, func(t *Task) { t.Asked = "close " + t.ID + " when done" })
	require.NoError(t, err)
	assert.Equal(t, "T-2", got.ID)
	assert.Equal(t, "close T-2 when done", got.Asked)

	read, err := s.Get("T-2")
	require.NoError(t, err)
	assert.Equal(t, "close T-2 when done", read.Asked, "the file has it from the first write")
	assert.Equal(t, Open, read.State)
	assert.Equal(t, now, read.Created)

	plain, err := s.AddFunc(Task{Role: "dev", Asked: "x"}, now, nil)
	require.NoError(t, err)
	assert.Equal(t, "T-3", plain.ID)
}

// A scan that saw the highest number is followed up by reading only what was added after it, and says what it cannot read.
func TestHighestAndAfterReadOnlyWhatIsNew(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)

	n, err := s.Highest()
	require.NoError(t, err)
	assert.Zero(t, n, "no directory, no tasks")

	for range 3 {
		_, err = s.Add(Task{Role: "dev", Asked: "x"}, now)
		require.NoError(t, err)
	}

	n, err = s.Highest()
	require.NoError(t, err)
	assert.Equal(t, 3, n)

	newer, unreadable, err := s.After(n)
	require.NoError(t, err)
	assert.Empty(t, newer)
	assert.Empty(t, unreadable)

	_, err = s.Add(Task{Role: "dev", Asked: "four", Sweep: []string{"L-1"}}, now)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(s.Dir, "T-5.json"), []byte(`{"id": "T-5", `), 0o600))

	newer, unreadable, err = s.After(n)
	require.NoError(t, err)
	require.Len(t, newer, 1)
	assert.Equal(t, "T-4", newer[0].ID)
	assert.Equal(t, []string{"L-1"}, newer[0].Sweep)
	assert.Contains(t, unreadable, "T-5.json")

	n, err = s.Highest()
	require.NoError(t, err)
	assert.Equal(t, 5, n, "a file that does not read still has its number")
}

func TestScanFilesNamesWhatDoesNotRead(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)

	_, err := s.Add(Task{Role: "dev", Asked: "x"}, now)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(s.Dir, "T-2.json"), []byte(`{"id": "T-2", "state": `), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(s.Dir, "T-3.json"), []byte(`{"id": "T-3", "state": "paused"}`), 0o600))

	tasks, unreadable, err := s.ScanFiles()
	require.NoError(t, err)
	assert.Len(t, tasks, 2, "a task in a state this zmina does not know reads, and counts as active")
	assert.Len(t, unreadable, 1)
	assert.Contains(t, unreadable["T-2.json"], "T-2")
}

// remote_request is optional and apart from origin: a file without either, with the new field, with a real legacy origin (a
// move's), and with both, each reads back as it was written and keeps exactly its own keys.
func TestRemoteRequestRoundTripsBesideTheLegacyOrigin(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	ref := &RemoteRequest{ID: "alpha-20261203T100000-0123abcd", From: RemoteFrom{Node: "alpha", Crew: "acme", Role: "dev"},
		PayloadSHA256: strings.Repeat("ab", 32)}

	files := map[string]string{
		"T-1": `{"id":"T-1","role":"dev","asked":"neither","state":"open","created":"2026-10-01T10:00:00Z","updated":"2026-10-01T10:00:00Z"}`,
		"T-2": `{"id":"T-2","role":"dev","asked":"asked from alpha","state":"open","created":"2026-10-01T10:00:00Z",` +
			`"updated":"2026-10-01T10:00:00Z","remote_request":{"id":"alpha-20261203T100000-0123abcd",` +
			`"from":{"node":"alpha","crew":"acme","role":"dev"},"payload_sha256":"` + strings.Repeat("ab", 32) + `"}}`,
		"T-3": `{"id":"T-3","role":"dev","asked":"moved","state":"waiting","created":"2026-10-01T10:00:00Z",` +
			`"updated":"2026-10-01T10:00:00Z","origin":"beta/T-14"}`,
		"T-4": `{"id":"T-4","role":"dev","asked":"both","state":"open","created":"2026-10-01T10:00:00Z","updated":"2026-10-01T10:00:00Z",` +
			`"origin":"beta/T-14","remote_request":{"id":"alpha-20261203T100000-0123abcd",` +
			`"from":{"node":"alpha","crew":"acme","role":"dev"},"payload_sha256":"` + strings.Repeat("ab", 32) + `"}}`,
	}

	for id, body := range files {
		require.NoError(t, os.WriteFile(filepath.Join(s.Dir, id+".json"), []byte(body), 0o600))
	}

	want := map[string]struct {
		origin string
		ref    *RemoteRequest
	}{"T-1": {"", nil}, "T-2": {"", ref}, "T-3": {"beta/T-14", nil}, "T-4": {"beta/T-14", ref}}

	for id, w := range want {
		got, err := s.Get(id)
		require.NoError(t, err, id)
		assert.Equal(t, w.origin, got.Origin, id)
		assert.Equal(t, w.ref, got.RemoteRequest, id)

		// Written again it keeps what it had and gains nothing.
		require.NoError(t, s.Put(got))

		raw, err := os.ReadFile(filepath.Join(s.Dir, id+".json"))
		require.NoError(t, err)
		assert.Equal(t, w.origin != "", strings.Contains(string(raw), `"origin"`), id)
		assert.Equal(t, w.ref != nil, strings.Contains(string(raw), `"remote_request"`), id)

		again, err := s.Get(id)
		require.NoError(t, err)
		assert.Equal(t, got, again, id)
	}

	assert.Equal(t, "alpha/acme/dev", ref.From.String())
}

// AddAt writes a task under the id it is given, and never over one that is there.
func TestAddAtTakesOnlyAFreeID(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

	got, err := s.AddAt(Task{ID: "t-5", Role: "dev", Asked: "reserved"}, now)
	require.NoError(t, err)
	assert.Equal(t, "T-5", got.ID)
	assert.Equal(t, Open, got.State)
	assert.Equal(t, now, got.Created)

	_, err = s.AddAt(Task{ID: "T-5", Role: "dev", Asked: "again"}, now)
	require.ErrorIs(t, err, ErrExists)

	_, err = s.AddAt(Task{ID: "../x", Role: "dev", Asked: "a path"}, now)
	require.Error(t, err)

	kept, err := s.Get("T-5")
	require.NoError(t, err)
	assert.Equal(t, "reserved", kept.Asked)

	next, err := s.Add(Task{Role: "dev", Asked: "next"}, now)
	require.NoError(t, err)
	assert.Equal(t, "T-6", next.ID, "a new task is numbered above the one written at its id")
}

// A store that knows the roles' old names reads a task of one as the role's, its hand-out too; the file is left as it is
// until the task is written again.
func TestStoreRenamesOldRoleNames(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)

	plain := &Store{Dir: dir}
	made, err := plain.Add(Task{Role: "dev-beta", Asked: "x", Delivery: &Delivery{ID: "h1", Role: "dev-beta#2"},
		Conversations: []Conversation{{Role: "dev-beta#2", Session: "c-1"}, {Role: "ops", Session: "c-2"}}}, now)
	require.NoError(t, err)

	rename := func(role string) string {
		if base, n, ok := strings.Cut(role, "#"); ok && base == "dev-beta" {
			return "dev#" + n
		}

		if role == "dev-beta" {
			return "dev"
		}

		return role
	}
	s := &Store{Dir: dir, Rename: rename}

	got, err := s.Get(made.ID)
	require.NoError(t, err)
	assert.Equal(t, "dev", got.Role)
	assert.Equal(t, "dev#2", got.Delivery.Role)
	assert.Equal(t, "dev#2", got.Conversations[0].Role, "a conversation kept under the old name is the role's")
	assert.Equal(t, "ops", got.Conversations[1].Role)

	all, err := s.All()
	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.Equal(t, "dev", all[0].Role)

	after, _, err := s.After(0)
	require.NoError(t, err)
	require.Len(t, after, 1)
	assert.Equal(t, "dev", after[0].Role)

	raw, err := plain.Get(made.ID)
	require.NoError(t, err)
	assert.Equal(t, "dev-beta", raw.Role, "read without the names, the file is as it was")
	assert.Equal(t, "dev-beta#2", raw.Delivery.Role)
	assert.Equal(t, "dev-beta#2", raw.Conversations[0].Role)

	require.NoError(t, s.Put(got))

	raw, err = plain.Get(made.ID)
	require.NoError(t, err)
	assert.Equal(t, "dev", raw.Role, "written again, it is saved under the role")
}

// TestFarCloseSupersededUnbound: a close kept before closes were bound is superseded only by a change of state after it was kept.
func TestFarCloseSupersededUnbound(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	f := FarClose{Request: "r", At: at, Outcome: FarPending}

	tk := Task{State: Open, StateAt: at.Add(-time.Hour), Role: "alex"}
	assert.Empty(t, tk.Superseded(f))

	tk.Role, tk.Delivery = "sam", &Delivery{Gen: 3}
	assert.Empty(t, tk.Superseded(f))

	tk.StateAt = at.Add(time.Minute)
	assert.Contains(t, tk.Superseded(f), "became open")

	f.Taken = Task{State: Open, StateAt: tk.StateAt, Role: "sam", Delivery: &Delivery{Gen: 3}}.Bound()
	assert.Empty(t, tk.Superseded(f))
}

// A task file from before landings and branch reviews reads with neither and is written back without their keys; a landed task
// and a review of a branch read back whole.
func TestLandedAndBranchReviewAreOptionalInTheFile(t *testing.T) {
	s := &Store{Dir: t.TempDir()}

	old := `{"id": "T-1", "role": "reviewer", "asked": "x", "state": "done", "created": "2026-10-26T12:00:00Z",
  "updated": "2026-10-26T12:00:00Z", "review": {"of": "T-2", "round": 1, "verdict": "accept", "head": "abc1234"}}`
	require.NoError(t, os.WriteFile(filepath.Join(s.Dir, "T-1.json"), []byte(old), 0o600))

	got, err := s.Get("T-1")
	require.NoError(t, err)
	assert.Nil(t, got.Landed)
	require.NotNil(t, got.Review)
	assert.Equal(t, Review{Of: "T-2", Round: 1, Verdict: VerdictAccept, Head: "abc1234"}, *got.Review)

	require.NoError(t, s.Put(got))

	raw, err := os.ReadFile(filepath.Join(s.Dir, "T-1.json"))
	require.NoError(t, err)
	assert.NotContains(t, string(raw), `"landed"`)
	assert.NotContains(t, string(raw), `"branch"`)

	at := time.Date(2026, 12, 5, 14, 0, 0, 0, time.UTC)
	landed := Task{ID: "T-3", Role: "dev", Asked: "x", State: Done, Created: at, Updated: at,
		Landed: &Landed{Into: "next", Commit: "3333333", Prev: "2222222", At: at}}
	review := Task{ID: "T-4", Role: "reviewer", Asked: "x", State: Open, Created: at, Updated: at,
		Review: &Review{Round: 1, Branch: "next", Head: "3333333"}}

	for _, want := range []Task{landed, review} {
		require.NoError(t, s.Put(want))

		again, err := s.Get(want.ID)
		require.NoError(t, err)
		assert.Equal(t, want, again)
	}
}
