package pass

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/bridge"
	"github.com/iamnikolie/zmina/internal/codex"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/word"
)

func TestUnmark(t *testing.T) {
	in := "[zmina:abc123] [again 2] [zmina] S-4 dev: idle with T-1 open (zmina S-4)\n[zmina:abc123] second line"
	want := "[zmina] S-4 dev: idle with T-1 open (zmina S-4)\nsecond line"

	if got := Unmark(in); got != want {
		t.Fatalf("Unmark = %q, want %q", got, want)
	}
}

func TestIDs(t *testing.T) {
	text := "[zmina] S-1 a · S-2 b (zmina S-1 S-2)\nline (zmina S-7, still pending since Mon 1 Jan 10:00)\nFYI no id"

	if got := IDs(text); !slices.Equal(got, []string{"S-1", "S-2", "S-7"}) {
		t.Fatalf("IDs = %v", got)
	}
}

func TestNamed(t *testing.T) {
	roles := []string{"dev", "dev#2", "reviewer", "lead"}

	got := Named("reviewer: review of T-3 · dev#2 idle · developer said", roles)
	if !slices.Equal(got, []string{"reviewer", "dev#2"}) {
		t.Fatalf("Named = %v", got)
	}
}

func TestLadder(t *testing.T) {
	now := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	r := &Rungs{Steps: map[string][]Step{}}

	steps := []struct {
		op   string
		want bool
	}{
		{OpRestart, false}, {OpReassign, false}, {OpTell, true},
	}
	for _, s := range steps {
		if got := r.may("dev", s.op, now); got != s.want {
			t.Fatalf("fresh: may %s = %v", s.op, got)
		}
	}

	r.add("dev", OpTell, now)
	if !r.may("dev", OpTell, now) || !r.may("dev", OpRestart, now) || r.may("dev", OpReassign, now) {
		t.Fatal("after one tell: a second tell and a restart, no reassign")
	}

	r.add("dev", OpTell, now)
	if r.may("dev", OpTell, now) {
		t.Fatal("a third tell in the window")
	}

	r.add("dev", OpRestart, now)
	if r.may("dev", OpRestart, now) || r.may("dev", OpTell, now) || !r.may("dev", OpReassign, now) {
		t.Fatal("after a restart: only a reassign")
	}

	r.add("dev", OpReassign, now)
	if got := r.allowed([]string{"dev", "lead"}, now); !slices.Equal(got["dev"], []string{OpOwner}) || got["lead"] != nil {
		t.Fatalf("allowed = %v", got)
	}

	later := now.Add(Window + time.Minute)
	if !r.may("dev", OpTell, later) {
		t.Fatal("past the window the ladder starts again")
	}
}

type fakeZmina struct {
	mu    sync.Mutex
	calls [][]string
	fail  map[string]error
}

func (f *fakeZmina) run(_ context.Context, args ...string) (string, error) {
	f.mu.Lock()
	f.calls = append(f.calls, args)
	f.mu.Unlock()

	if err := f.fail[args[0]]; err != nil {
		return "", err
	}

	switch {
	case args[0] == "ls":
		raw, _ := json.Marshal([]seat{
			{Role: "dispatcher", State: "up"},
			{Role: "dev", State: "up", Status: "idle", Opened: &struct {
				Task string `json:"task"`
			}{Task: "T-1"}},
			{Role: "lead", State: "up", Status: "busy"},
		})

		return string(raw), nil
	case args[0] == "task" && args[1] == "ls":
		return "T-1 dev open 2h acme fix the thing\n", nil
	case args[0] == "peek":
		return args[1] + " · up idle\n❯", nil
	case args[0] == "task" && args[1] == "new":
		return "T-9 · dev\n", nil
	case args[0] == "todo":
		return "A-3\n", nil
	}

	return "", nil
}

func (f *fakeZmina) called(prefix ...string) [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()

	var out [][]string

	for _, c := range f.calls {
		if len(c) >= len(prefix) && slices.Equal(c[:len(prefix)], prefix) {
			out = append(out, c)
		}
	}

	return out
}

func options(t *testing.T, z *fakeZmina, ans Answer, cost float64, err error) (Options, *string) {
	t.Helper()

	var prompt string

	return Options{
		Role: "dispatcher", Dir: t.TempDir(), Budget: 5,
		Now:   func() time.Time { return time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC) },
		Zmina: z.run,
		Seat: func(_ context.Context, p, _ string, _ float64, out any) (float64, error) {
			prompt = p
			if err != nil {
				return cost, err
			}

			*(out.(*Answer)) = ans

			return cost, nil
		},
	}, &prompt
}

func TestHandleActsAndAcks(t *testing.T) {
	z := &fakeZmina{}
	ans := Answer{Summary: "dev idle on T-1", Actions: []Action{
		{Op: OpTell, Role: "dev", Text: "T-1 is yours: go on or report", Why: "idle 20m with T-1"},
		{Op: OpRestart, Role: "dev", Why: "frozen"}, // refused: one step per rung, a restart needs an earlier nudge
		{Op: OpTell, Role: "ghost", Text: "hi", Why: "x"},
		{Op: OpTask, Title: "Fix login", Text: "fix the login page", Why: "owner asked"},
	}}

	o, prompt := options(t, z, ans, 0.02, nil)
	res := Handle(context.Background(), o, "[zmina] S-4 dev: idle 20m holding T-1 (zmina S-4)")

	if res.Err != nil {
		t.Fatalf("err: %v", res.Err)
	}

	if !strings.Contains(*prompt, "### dev") || !strings.Contains(*prompt, "T-1 dev open") {
		t.Fatalf("the prompt lacks the named role's screen or the tasks:\n%s", *prompt)
	}

	if got := z.called("send", "dev", "--when-idle"); len(got) != 1 {
		t.Fatalf("sends = %v", got)
	}

	if got := z.called("restart"); len(got) != 0 {
		t.Fatalf("a restart before any nudge went: %v", got)
	}

	if got := z.called("task", "new", "--route"); len(got) != 1 {
		t.Fatalf("task new --route = %v", z.calls)
	}

	if got := z.called("ack", "S-4"); len(got) != 1 || !slices.Equal(res.Acked, []string{"S-4"}) {
		t.Fatalf("ack = %v, acked %v", got, res.Acked)
	}

	if len(res.Refused) != 2 {
		t.Fatalf("refused = %v", res.Refused)
	}

	// The next batch sees the nudge on the ladder, and a restart is open.
	z2 := &fakeZmina{}
	o.Zmina = z2.run
	o.Seat = func(_ context.Context, p, _ string, _ float64, out any) (float64, error) {
		*prompt = p
		*(out.(*Answer)) = Answer{Actions: []Action{{Op: OpRestart, Role: "dev", Why: "still frozen"}}}

		return 0.01, nil
	}

	res = Handle(context.Background(), o, "[zmina] S-5 dev: still idle (zmina S-5)")
	if len(z2.called("restart", "dev")) != 1 || !strings.Contains(*prompt, "- dev: tell, restart") {
		t.Fatalf("second batch: calls %v, refused %v, prompt ladder missing", z2.calls, res.Refused)
	}
}

func TestHandleNoAnswerKeepsLines(t *testing.T) {
	z := &fakeZmina{}
	o, _ := options(t, z, Answer{}, 0.3, errors.New("no answer"))

	res := Handle(context.Background(), o, "[zmina] S-4 x (zmina S-4)")
	if res.Err == nil || len(z.called("ack")) != 0 {
		t.Fatalf("a failed run acked its lines: %v", z.calls)
	}
}

func TestHandleOverBudget(t *testing.T) {
	z := &fakeZmina{}
	o, _ := options(t, z, Answer{}, 0, nil)
	o.Budget = 0.1 // below one run

	called := false
	o.Seat = func(context.Context, string, string, float64, any) (float64, error) { called = true; return 0, nil }

	res := Handle(context.Background(), o, "[zmina] S-4 x (zmina S-4)")
	if called || res.Err == nil {
		t.Fatal("a run went past the budget")
	}

	if len(z.called("todo", "add")) != 1 || len(z.called("ack")) != 0 {
		t.Fatalf("over budget: the owner told once and the lines left to be said again: calls %v", z.calls)
	}

	// Once a day.
	z.mu.Lock()
	z.calls = nil
	z.mu.Unlock()
	Handle(context.Background(), o, "[zmina] S-5 y (zmina S-5)")

	if len(z.called("todo", "add")) != 0 {
		t.Fatal("the owner told twice in a day")
	}
}

func TestHandleRecoveryOnly(t *testing.T) {
	z := &fakeZmina{}
	called := false
	o, _ := options(t, z, Answer{}, 0, nil)
	o.Seat = func(context.Context, string, string, float64, any) (float64, error) { called = true; return 0, nil }

	Handle(context.Background(), o, `[zmina recovery] Read dispatcher recovery pack "/x" (zmina S-2)`)

	if called || len(z.called("ack", "S-2")) != 1 {
		t.Fatalf("a recovery pointer alone: run %v, calls %v", called, z.calls)
	}
}

func TestInfoOnly(t *testing.T) {
	for batch, want := range map[string]bool{
		"[zmina] FYI released dev after 30m idle · FYI reviewer: T-1 accepted in review T-2 (zmina task show T-1)": true,
		"[zmina] FYI released dev · zmina: dev ended":                                                              false,
		"[zmina] S-4 dev: idle (zmina S-4)":                                                                        false,
		"T-1: closing it by hand":                                                                                  false,
	} {
		if got := InfoOnly(batch); got != want {
			t.Errorf("InfoOnly(%q) = %v", batch, got)
		}
	}

	z := &fakeZmina{}
	called := false
	o, _ := options(t, z, Answer{}, 0, nil)
	o.Seat = func(context.Context, string, string, float64, any) (float64, error) { called = true; return 0, nil }

	Handle(context.Background(), o, "[zmina] FYI released dev after 30m idle")

	if called {
		t.Fatal("a batch of FYI lines alone had a run")
	}
}

func TestRunTakesItsInboxAndKeepsItsRecord(t *testing.T) {
	dir := t.TempDir()
	z := &fakeZmina{}
	o, _ := options(t, z, Answer{Summary: "ok"}, 0.01, nil)
	o.Dir, o.Name, o.Poll = dir, "crew-dispatcher", 10*time.Millisecond

	in, w := io.Pipe()
	var out bytes.Buffer

	done := make(chan error, 1)
	go func() { done <- Run(o, in, &syncWriter{w: &out}) }()

	reg := &codex.Registry{Dir: dir}
	var sess *registry.Session

	require.Eventually(t, func() bool { sess = reg.LiveByName("crew-dispatcher"); return sess != nil && sess.Status == "idle" },
		2*time.Second, 10*time.Millisecond)

	id, err := bridge.Inbox{}.Post("", sess, "[zmina:tag1] [zmina] S-9 dev: idle (zmina S-9)")
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		ok, _ := bridge.Inbox{}.Delivered(sess.Inbox, "", id)
		return ok && len(z.called("ack", "S-9")) == 1
	}, 2*time.Second, 10*time.Millisecond)

	require.Eventually(t, func() bool {
		turn, err := reg.Last(sess.SessionID)
		return err == nil && turn.Ended && turn.Said == "ok"
	}, 2*time.Second, 10*time.Millisecond, "the run's account is the role's status line")

	_, err = io.WriteString(w, "/exit\n")
	require.NoError(t, err)
	require.NoError(t, <-done)
	_ = w.Close()
	assert.Nil(t, reg.LiveByName("crew-dispatcher"), "the record goes with the pass")
}

func TestResultSaid(t *testing.T) {
	assert.Equal(t, "Lead is idle, no action.", Result{Summary: "Lead is idle,\n no action."}.Said())
	assert.Equal(t, "the run failed: no answer", Result{Err: errors.New("no answer")}.Said())
	assert.Empty(t, Result{}.Said())
}

// The pass asks between batches whether a newer zmina is installed. One that could not be started is said once, in its
// console and in the crew's log, and the pass serves on: a line posted after it is still taken and acked.
func TestRunAsksToRenewAndServesOnWhenTheNewOneDoesNotStart(t *testing.T) {
	every := renewEvery
	renewEvery = 20 * time.Millisecond

	t.Cleanup(func() { renewEvery = every })

	dir := t.TempDir()
	z := &fakeZmina{}
	o, _ := options(t, z, Answer{Summary: "ok"}, 0.01, nil)
	o.Dir, o.Name, o.Poll, o.Now = dir, "crew-dispatcher", 10*time.Millisecond, time.Now

	var (
		mu     sync.Mutex
		asked  int
		logged []string
	)

	o.Renew = func() error {
		mu.Lock()
		defer mu.Unlock()

		asked++

		return errors.New("a newer zmina is installed and could not be started")
	}
	o.Log = func(event, detail string) {
		mu.Lock()
		defer mu.Unlock()

		if event == "pass-renew" {
			logged = append(logged, detail)
		}
	}

	in, w := io.Pipe()

	var out bytes.Buffer

	sw := &syncWriter{w: &out}
	done := make(chan error, 1)

	go func() { done <- Run(o, in, sw) }()

	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()

		return asked >= 3
	}, 2*time.Second, 10*time.Millisecond, "asked again and again while the pass idles")

	reg := &codex.Registry{Dir: dir}
	sess := reg.LiveByName("crew-dispatcher")
	require.NotNil(t, sess)

	_, err := bridge.Inbox{}.Post("", sess, "[zmina:tag1] [zmina] S-9 dev: idle (zmina S-9)")
	require.NoError(t, err)
	require.Eventually(t, func() bool { return len(z.called("ack", "S-9")) == 1 }, 2*time.Second, 10*time.Millisecond,
		"the pass serves on")

	_, err = io.WriteString(w, "/exit\n")
	require.NoError(t, err)
	require.NoError(t, <-done)
	_ = w.Close()

	mu.Lock()
	defer mu.Unlock()

	sw.mu.Lock()
	defer sw.mu.Unlock()

	assert.Len(t, logged, 1, "said once in the crew's log while it lasts")
	assert.Equal(t, 1, strings.Count(out.String(), "could not be started"), "and once in its console")
}

type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.w.Write(p)
}

func TestHandleLadderKeysOnTheRoleActedOn(t *testing.T) {
	z := &fakeZmina{}
	o, _ := options(t, z, Answer{Actions: []Action{
		// A subject that names another role does not open a restart for dev: the ladder is dev's.
		{Op: OpRestart, Role: "dev", Subject: "lead", Why: "x"},
		// A reassign that names no holder is refused, not a free hand-over.
		{Op: OpReassign, Role: "lead", Task: "T-1", Why: "x"},
		// The dispatcher itself is no role to tell.
		{Op: OpTell, Role: "dispatcher", Text: "note to self", Why: "x"},
	}}, 0.01, nil)

	rungs := &Rungs{Steps: map[string][]Step{"lead": {{Op: OpTell, At: o.now()}}}}
	require.NoError(t, rungs.save(o.Dir))

	res := Handle(context.Background(), o, "[zmina] S-4 dev: frozen (zmina S-4)")

	if len(z.called("restart")) != 0 || len(z.called("task", "set")) != 0 || len(z.called("send")) != 0 {
		t.Fatalf("a step past the ladder went: %v", z.calls)
	}

	if len(res.Refused) != 3 {
		t.Fatalf("refused = %v", res.Refused)
	}
}

func TestHandleKeepsLinesWhenEveryStepBroke(t *testing.T) {
	z := &fakeZmina{fail: map[string]error{"send": errors.New("exit 1")}}
	o, _ := options(t, z, Answer{Actions: []Action{{Op: OpTell, Role: "dev", Text: "go on", Why: "idle"}}}, 0.01, nil)

	Handle(context.Background(), o, "[zmina] S-4 dev: idle (zmina S-4)")

	if len(z.called("ack")) != 0 {
		t.Fatalf("a batch whose every step broke was acked: %v", z.calls)
	}

	if got := z.called("send", "dev", "--when-idle", "--", "go on"); len(got) != 1 {
		t.Fatalf("the text goes after --: %v", z.calls)
	}
}

func TestHandleNoCrewNoRun(t *testing.T) {
	z := &fakeZmina{fail: map[string]error{"ls": errors.New("lock held")}}
	called := false
	o, _ := options(t, z, Answer{}, 0, nil)
	o.Seat = func(context.Context, string, string, float64, any) (float64, error) { called = true; return 0, nil }

	res := Handle(context.Background(), o, "[zmina] S-4 dev: idle (zmina S-4)")
	if called || res.Err == nil || len(z.called("ack")) != 0 {
		t.Fatalf("a crew that could not be read: run %v, err %v, calls %v", called, res.Err, z.calls)
	}
}

func TestRunEndsOnExitMidRun(t *testing.T) {
	dir := t.TempDir()
	z := &fakeZmina{}
	o, _ := options(t, z, Answer{}, 0, nil)
	o.Dir, o.Name, o.Poll = dir, "crew-dispatcher", 10*time.Millisecond

	started := make(chan struct{})
	o.Seat = func(ctx context.Context, _, _ string, _ float64, _ any) (float64, error) {
		close(started)
		<-ctx.Done()

		return 0, ctx.Err()
	}

	in, w := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- Run(o, in, io.Discard) }()

	reg := &codex.Registry{Dir: dir}
	var sess *registry.Session
	require.Eventually(t, func() bool { sess = reg.LiveByName("crew-dispatcher"); return sess != nil }, 2*time.Second, 10*time.Millisecond)

	_, err := bridge.Inbox{}.Post("", sess, "[zmina:t] [zmina] S-9 dev: idle (zmina S-9)")
	require.NoError(t, err)
	<-started

	_, err = io.WriteString(w, "/exit\n")
	require.NoError(t, err)

	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("/exit did not end a run under way")
	}

	_ = w.Close()
	assert.Empty(t, z.called("ack"), "a run cut short acks nothing")
}

// coded is an error with an exit code, as a zmina command's that ended so.
type coded struct {
	code int
	msg  string
}

func (c coded) Error() string { return c.msg }
func (c coded) ExitCode() int { return c.code }

// A question to the owner that zmina refuses because it repeats his word is a step refused, his word in the refusal, not a
// command that broke: the batch is acked, not kept to be asked again.
func TestHandleOwnerRepeatIsRefusedNotBroken(t *testing.T) {
	z := &fakeZmina{fail: map[string]error{"todo": coded{word.RefusedExit, "not asked: the owner already answered it (A-1 about «region» in acme on alpha, 2d ago, «Which region?»): «us-east»"}}}
	o, _ := options(t, z, Answer{Actions: []Action{{Op: OpOwner, Title: "Region", Text: "Which region?", Options: []string{"us-east", "eu-west"},
		Why: "the lab needs one"}}}, 0.01, nil)

	res := Handle(context.Background(), o, "[zmina] S-4 lead: which region (zmina S-4)")

	if len(z.called("ack", "S-4")) != 1 {
		t.Fatalf("a batch whose question repeated the owner's word was kept: %v", z.calls)
	}

	if len(res.Refused) != 1 || !strings.Contains(res.Refused[0], "«us-east»") {
		t.Fatalf("refused = %v", res.Refused)
	}
}

// Any other exit of todo add is a command that broke: the batch is kept.
func TestHandleOwnerOtherExitIsBroken(t *testing.T) {
	z := &fakeZmina{fail: map[string]error{"todo": coded{1, "not asked: the owner already answered it"}}}
	o, _ := options(t, z, Answer{Actions: []Action{{Op: OpOwner, Title: "Region", Text: "Which region?", Options: []string{"us-east", "eu-west"},
		Why: "the lab needs one"}}}, 0.01, nil)

	Handle(context.Background(), o, "[zmina] S-4 lead: which region (zmina S-4)")

	if len(z.called("ack")) != 0 {
		t.Fatalf("a batch whose question broke was acked: %v", z.calls)
	}
}
