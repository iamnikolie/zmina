package pass

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/org"
)

// acmeFile is crew acme of organization corp over alpha and beta: dev on beta, lead on alpha, the built-in dispatcher.
const acmeFile = "org: corp\nnamespace: ~/ns\ndir: ~\nhome: alpha\nnodes:\n  alpha: {}\n  beta: {}\n" +
	"roles:\n  dispatcher: {runtime: pass}\n  dev: {place: beta}\n  lead: {place: alpha}\n"

// acmeOn is acme's file as node reads it.
func acmeOn(t *testing.T, body, node string) *crew.Crew {
	t.Helper()

	path := filepath.Join(t.TempDir(), "crew.yaml")
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))

	c, err := crew.LoadFor(path, node)
	require.NoError(t, err)

	return c
}

// corp declares acme on alpha and beta, home as given.
func corp(home string) *org.Declaration {
	return &org.Declaration{V: org.Version, Name: "corp", Rev: 1, Home: home,
		Crews: map[string]org.Crew{"acme": {Nodes: []string{"alpha", "beta"}}, "web": {Nodes: []string{"gamma"}}}}
}

// Where a crew dispatches: home on its home, a member that reached home within Takeover, standing in past it (from the
// last exchange, on this node's clock) or while its batches wait for home past it, its own beside a home that takes no
// batch, and its own whenever no organization's home applies to it.
func TestStandOf(t *testing.T) {
	now := now0
	onA, onB := acmeOn(t, acmeFile, "alpha"), acmeOn(t, acmeFile, "beta")
	fresh := Seen{Reached: now.Add(-4 * time.Minute), Takes: true}

	st := StandOf(onA, "acme", corp("alpha"), Seen{}, now)
	assert.Equal(t, ModeHome, st.Mode)
	assert.Equal(t, "home alpha", st.Line(time.UTC))

	st = StandOf(onB, "acme", corp("alpha"), fresh, now)
	assert.Equal(t, ModeMember, st.Mode)
	assert.Equal(t, "home alpha", st.Line(time.UTC))

	reached := time.Date(2026, 1, 1, 9, 50, 0, 0, time.UTC)
	st = StandOf(onB, "acme", corp("alpha"), Seen{Reached: reached, Takes: true}, now)
	assert.Equal(t, ModeStandby, st.Mode)
	assert.Equal(t, reached.Add(Takeover), st.Since)
	assert.Equal(t, "standing in on beta since 09:55, home unreachable", st.Line(time.UTC))

	assert.Equal(t, "standing in on beta, home alpha never reached", StandOf(onB, "acme", corp("alpha"), Seen{}, now).Line(time.UTC))

	// Review 1a: a home that does not say org_dispatch runs an older zmina and takes no batch: this node dispatches for
	// itself, as before, and says why.
	older := StandOf(onB, "acme", corp("alpha"), Seen{Reached: fresh.Reached}, now)
	assert.Equal(t, ModeOwn, older.Mode)
	assert.Equal(t, WhyOlder, older.Why)
	assert.Equal(t, "its own on beta: home alpha runs an older zmina", older.Line(time.UTC))

	// Review 1c: a batch still queued for home past Takeover is home not reached, however fresh the last session.
	waiting := fresh
	waiting.Waiting = now.Add(-Takeover + time.Second)
	assert.Equal(t, ModeMember, StandOf(onB, "acme", corp("alpha"), waiting, now).Mode)

	waiting.Waiting = time.Date(2026, 1, 1, 9, 54, 0, 0, time.UTC)
	stuck := StandOf(onB, "acme", corp("alpha"), waiting, now)
	assert.Equal(t, ModeStandby, stuck.Mode)
	assert.Equal(t, "standing in on beta since 09:59, home alpha takes no batch", stuck.Line(time.UTC))

	// Its own dispatcher, as before: no organization, none held, a home that runs no dispatcher of acme, a crew the
	// declaration does not bind, a dispatcher that is a model session, a crew on one node.
	noOrg := acmeOn(t, strings.Replace(acmeFile, "org: corp\n", "", 1), "beta")
	claude := acmeOn(t, strings.Replace(acmeFile, "{runtime: pass}", "{}", 1), "beta")
	lone := acmeOn(t, "org: corp\nnamespace: ~/ns\ndir: ~\nroles:\n  dispatcher: {runtime: pass}\n  dev: {}\n", "beta")

	for name, st := range map[string]Stand{
		"no organization":    StandOf(noOrg, "acme", corp("alpha"), fresh, now),
		"no declaration":     StandOf(onB, "acme", nil, fresh, now),
		"home is not acme's": StandOf(onB, "acme", corp("gamma"), fresh, now),
		"not bound":          StandOf(onB, "other", corp("alpha"), fresh, now),
		"claude dispatcher":  StandOf(claude, "acme", corp("alpha"), fresh, now),
		"one node":           StandOf(lone, "acme", corp("alpha"), fresh, now),
	} {
		assert.Equal(t, ModeOwn, st.Mode, name)
		assert.Empty(t, st.Line(time.UTC), name)
	}

	assert.Equal(t, "not known now (no node)", Unknown(errors.New("no node")).Line(time.UTC))

	// Review 3-5: a crew whose nodes are only home is on one node: its own.
	one := acmeOn(t, strings.Replace(acmeFile, "  beta: {}\n", "", 1), "alpha")
	assert.Equal(t, ModeOwn, StandOf(one, "acme", corp("alpha"), fresh, now).Mode)
}

// fakeOrg is home as a test has it: the stand it gives (then, once given, then), what was sent under each key and whether
// it still waits, and what home refused.
type fakeOrg struct {
	st        Stand
	then      *Stand
	sent      map[string]mesh.Dispatch
	waits     map[string]bool
	refused   map[string]string
	refusedAt time.Time
	reclaimed []string
	syncing   bool
	sendErr   func(key string) error
}

func (f *fakeOrg) Stand() Stand {
	st := f.st
	if f.then != nil {
		f.st, f.then = *f.then, nil
	}

	return st
}

func (f *fakeOrg) Send(_ context.Context, key string, p mesh.Dispatch) error {
	if f.sendErr != nil {
		if err := f.sendErr(key); err != nil {
			return err
		}
	}

	if err := (mesh.Dispatch{Lines: p.Lines, Back: p.Back}).Validate(); err != nil {
		return err
	}

	if f.sent == nil {
		f.sent, f.waits = map[string]mesh.Dispatch{}, map[string]bool{}
	}

	f.sent[key], f.waits[key] = p, true

	return nil
}

func (f *fakeOrg) Waits(key string) bool { return f.waits[key] }

func (f *fakeOrg) Reclaim(key string) (bool, error) {
	if f.syncing {
		return false, errors.New("a sync is under way")
	}

	f.reclaimed = append(f.reclaimed, key)
	there := f.waits[key]
	delete(f.waits, key)

	return there, nil
}

func (f *fakeOrg) Refusals(keys []string) []Refusal {
	var out []Refusal

	for k, why := range f.refused {
		r := Refusal{Env: "env-" + k, Why: why, At: f.refusedAt}
		if slices.Contains(keys, k) {
			r.Key = k
		}

		out = append(out, r)
	}

	return out
}

// leave is every body sent so far leaving the outbox.
func (f *fakeOrg) leave() {
	for k := range f.waits {
		f.waits[k] = false
	}
}

// orgOptions are options for acme's pass on node, standing as mode.
func orgOptions(t *testing.T, z *fakeZmina, ans Answer, node, mode string) (Options, *fakeOrg, *int) {
	t.Helper()

	o, _ := options(t, z, ans, 0.02, nil)
	c := acmeOn(t, acmeFile, node)
	o.Rules = func() Rules { return RulesOf(c) }

	f := &fakeOrg{st: Stand{Mode: mode, Node: node, Home: "alpha", Since: now0.Add(-time.Minute)}}
	o.Org = f

	runs := 0
	seat := o.Seat
	o.Seat = func(ctx context.Context, p, s string, b float64, out any) (float64, error) {
		runs++

		return seat(ctx, p, s, b, out)
	}

	return o, f, &runs
}

func carry0(t *testing.T, dir string) *carry {
	t.Helper()

	c, err := loadCarry(dir)
	require.NoError(t, err)

	return c
}

// live are the batches not yet home's: not left for it.
func live(t *testing.T, dir string) []held {
	t.Helper()

	var out []held

	for _, h := range carry0(t, dir).Held {
		if h.Gone.IsZero() {
			out = append(out, h)
		}
	}

	return out
}

// at moves the pass's clock to now0 + d.
func at(o *Options, d time.Duration) { o.Now = func() time.Time { return now0.Add(d) } }

// Item 11: a node whose home is reached acts on nothing it takes. It keeps the batch, acks it, sends it home, and keeps it
// for goneKeep once it left (a refusal may still come back); a line said again under an id already taken is not kept twice.
func TestMemberSendsHomeAndActsOnNothing(t *testing.T) {
	z := &fakeZmina{}
	o, f, runs := orgOptions(t, z, Answer{Actions: []Action{{Op: OpTell, Role: "dev", Text: "go on", Why: "x"}}}, "beta", ModeMember)
	ctx := context.Background()

	batch := "[zmina] S-4 dev: idle for 25m, holding T-1 open, waiting on nothing (zmina S-4)"
	require.NoError(t, Hold(ctx, o, batch))
	require.NoError(t, Hold(ctx, o, "[zmina] S-4 (still pending since 10:00) dev: idle for 25m, holding T-1 open, waiting on nothing (zmina S-4)"))

	assert.Len(t, z.called("ack", "S-4"), 2, "acked each time it came")
	require.Len(t, live(t, o.Dir), 1, "said again, it is kept once")

	Carry(ctx, o)

	require.Len(t, f.sent, 1)
	for _, p := range f.sent {
		assert.Equal(t, []string{"[zmina] S-4 dev: idle for 25m, holding T-1 open, waiting on nothing"}, p.Lines)
		assert.Nil(t, p.Back)
	}

	assert.Zero(t, *runs, "no model run on a node that is not home")
	assert.Empty(t, z.called("send"), "no step on a node that is not home")
	require.Len(t, live(t, o.Dir), 1, "kept while it waits in the outbox")

	f.leave()
	Carry(ctx, o)
	assert.Empty(t, live(t, o.Dir), "home holds it")
	assert.Len(t, carry0(t, o.Dir).Held, 1, "kept a while for a refusal")

	at(&o, goneKeep+time.Minute)
	Carry(ctx, o)
	assert.Empty(t, carry0(t, o.Dir).Held, "then let go")
	assert.Zero(t, *runs)
}

// Item 13: standing in, the pass acts on the seats placed on its node only. A step about another node's seat, and a task
// routes would place, is refused in code and left for home; the stand-in keeps its owner's questions, cost and ladder.
func TestStandbyActsOnItsOwnSeatsOnly(t *testing.T) {
	z := &fakeZmina{}
	ans := Answer{Summary: "s", Actions: []Action{
		{Op: OpTell, Role: "dev", Text: "go on", Why: "idle"},
		{Op: OpTell, Role: "lead", Text: "look", Why: "x"},
		{Op: OpRestart, Role: "lead", Why: "frozen"},
		{Op: OpTask, Title: "Fix login", Text: "fix the login", Why: "asked"},
		{Op: OpTask, Role: "dev", Title: "Check", Text: "check it", Why: "asked"},
		{Op: OpOwner, Title: "Which region?", Text: "eu or us", Options: []string{"eu", "us"}, Rec: "eu", Why: "his"},
	}}
	o, f, runs := orgOptions(t, z, ans, "beta", ModeStandby)
	ctx := context.Background()

	require.NoError(t, Hold(ctx, o, "[zmina] S-4 dev: idle for 25m (zmina S-4)"))
	res := Carry(ctx, o)

	require.Len(t, res, 1)
	assert.Equal(t, 1, *runs)
	assert.Empty(t, f.sent, "nothing goes home while it is out of reach")
	assert.Len(t, z.called("send", "dev", "--when-idle"), 1)
	assert.Len(t, z.called("task", "new", "dev"), 1)
	assert.Len(t, z.called("todo", "add"), 1)
	assert.Empty(t, z.called("send", "lead"), "lead is placed on alpha")
	assert.Empty(t, z.called("send", "lead@alpha"))
	assert.Empty(t, z.called("restart"))
	assert.Empty(t, z.called("task", "new", "--route"))
	assert.Len(t, res[0].Deferred, 3)
	assert.Contains(t, strings.Join(res[0].Refused, "\n"), "this node acts on its own seats only")

	c := carry0(t, o.Dir)
	require.NotNil(t, c.Open)
	assert.Equal(t, 1, c.Open.Owner)
	assert.InDelta(t, 0.02, c.Open.Cost, 1e-9)
	assert.Equal(t, map[string]map[string]int{"dev@beta": {OpTell: 1}}, c.Open.Steps)

	require.Len(t, c.Held, 1, "the steps left for home wait for it, never acted on here")
	assert.True(t, c.Held[0].Home)
	assert.Len(t, c.Held[0].Lines, 3)

	Carry(ctx, o)
	assert.Equal(t, 1, *runs)
}

// Item 12: what was sent home and still waits in the outbox when home went out of reach is taken back and acted on here
// once; what had left is home's and is not acted on here; while a sync is under way nothing is taken.
func TestStandbyTakesBackWhatWaitsForHome(t *testing.T) {
	z := &fakeZmina{}
	o, f, runs := orgOptions(t, z, Answer{Actions: []Action{{Op: OpTell, Role: "dev", Text: "go on", Why: "x"}}}, "beta", ModeMember)
	ctx := context.Background()

	require.NoError(t, Hold(ctx, o, "[zmina] S-1 dev: idle for 25m (zmina S-1)"))
	require.NoError(t, Hold(ctx, o, "[zmina] S-2 dev: busy for 3h (zmina S-2)"))
	Carry(ctx, o)
	require.Len(t, f.sent, 2)

	keys := []string{live(t, o.Dir)[0].Key, live(t, o.Dir)[1].Key}
	f.waits[keys[0]] = false // the first left before home went out of reach

	f.st.Mode = ModeStandby
	f.syncing = true
	Carry(ctx, o)
	assert.Zero(t, *runs, "nothing is told while a sync could hand it over")
	assert.Len(t, live(t, o.Dir), 1, "the one that left is home's")

	f.syncing = false
	res := Carry(ctx, o)

	require.Len(t, res, 1)
	assert.Equal(t, 1, *runs, "the one that waited is acted on here, once")
	assert.Contains(t, res[0].Batch, "busy for 3h")
	assert.Equal(t, keys[1:], f.reclaimed)
	assert.Empty(t, live(t, o.Dir))

	Carry(ctx, o)
	assert.Equal(t, 1, *runs, "and never again")
}

// Items 12 and 14: when home answers again the stand-in hands back what it did, and the steps it left for home go as a
// batch of their own; each is kept until it left.
func TestHandBackOnceHomeAnswers(t *testing.T) {
	z := &fakeZmina{}
	ans := Answer{Actions: []Action{
		{Op: OpTell, Role: "dev", Text: "go on", Why: "idle"},
		{Op: OpTell, Role: "lead", Text: "look", Why: "x"},
		{Op: OpOwner, Title: "Which region?", Text: "eu or us", Options: []string{"eu", "us"}, Rec: "eu", Why: "his"},
	}}
	o, f, _ := orgOptions(t, z, ans, "beta", ModeStandby)
	ctx := context.Background()

	require.NoError(t, Hold(ctx, o, "[zmina] S-1 dev: idle for 25m (zmina S-1)"))
	Carry(ctx, o)

	f.st.Mode = ModeMember
	require.NoError(t, Hold(ctx, o, "[zmina] S-2 dev: busy for 3h (zmina S-2)"))
	res := Carry(ctx, o)
	require.Len(t, res, 3)
	assert.Contains(t, res[0].Summary, "handed back to home alpha")

	var back *mesh.HandBack

	var left []string

	for k, p := range f.sent {
		switch {
		case strings.HasPrefix(k, "back-"):
			back = p.Back
		case strings.HasPrefix(k, "left-"):
			left = p.Lines
		}
	}

	require.NotNil(t, back)
	assert.Equal(t, 1, back.Owner)
	assert.InDelta(t, 0.02, back.Cost, 1e-9)
	assert.Equal(t, map[string]map[string]int{"dev@beta": {OpTell: 1}}, back.Steps)
	require.Len(t, left, 1)
	assert.Contains(t, left[0], "left for home by the stand-in: tell lead")

	c := carry0(t, o.Dir)
	assert.Nil(t, c.Open)
	require.Len(t, c.Sent, 1)

	f.leave()
	Carry(ctx, o)
	at(&o, goneKeep+time.Minute)
	Carry(ctx, o)
	assert.Empty(t, carry0(t, o.Dir).Sent)
	assert.Empty(t, carry0(t, o.Dir).Held)
}

// Review 2: an outage of hundreds of steps hands back in one bounded body, and every step left for home goes, in batches
// under the body's size; a hand-back that cannot be sent holds up no batch.
func TestLongOutageHandsBackBounded(t *testing.T) {
	z := &fakeZmina{}
	ans := Answer{Actions: []Action{
		{Op: OpTell, Role: "dev", Text: strings.Repeat("go on with it ", 40), Why: strings.Repeat("idle ", 200)},
		{Op: OpTell, Role: "lead", Text: strings.Repeat("look at it ", 40), Why: strings.Repeat("far ", 200)},
	}}
	o, f, runs := orgOptions(t, z, ans, "beta", ModeStandby)
	ctx := context.Background()

	const n = 200
	for i := range n {
		at(&o, time.Duration(i)*time.Hour) // the ladder lets one nudge an hour
		require.NoError(t, Hold(ctx, o, fmt.Sprintf("[zmina] S-%d dev: idle for 25m (zmina S-%d)", i+1, i+1)))
		Carry(ctx, o)
	}

	require.Equal(t, n, *runs)

	c := carry0(t, o.Dir)
	require.NotNil(t, c.Open)
	assert.LessOrEqual(t, len(c.Open.Done), doneKeep, "its steps in words are bounded")
	assert.Positive(t, c.Open.More)
	steps := len(c.Open.Done) + c.Open.More

	var leftLines int
	for _, h := range c.Held {
		assert.True(t, h.Home)
		leftLines += len(h.Lines)
	}

	assert.Equal(t, n, leftLines, "every step about lead waits for home, none dropped")
	assert.Less(t, len(c.Held), heldMax)

	// Home answers; its hand-back fails once, and the batches go anyway.
	f.st.Mode = ModeMember
	f.sendErr = func(key string) error {
		if strings.HasPrefix(key, "back-") {
			return errors.New("body too long")
		}

		return nil
	}

	res := Carry(ctx, o)
	assert.Equal(t, n, *runs, "a member acts on nothing")
	assert.Contains(t, res[0].Err.Error(), "hand-back to alpha")

	sent := 0
	for _, p := range f.sent {
		raw, err := json.Marshal(p)
		require.NoError(t, err)
		assert.Less(t, len(raw), mesh.BodyMax/2)

		sent += len(p.Lines)
	}

	assert.Equal(t, n, sent)

	f.sendErr = nil
	Carry(ctx, o)

	var back *mesh.HandBack
	for k, p := range f.sent {
		if strings.HasPrefix(k, "back-") {
			back = p.Back
		}
	}

	require.NotNil(t, back)
	raw, err := json.Marshal(mesh.Dispatch{Back: back})
	require.NoError(t, err)
	assert.LessOrEqual(t, len(raw), backBytes+64)
	assert.Equal(t, steps, len(back.Done)+back.More, "every step counted, in words or not")
}

// Review 1b: a batch home refused (an older home, a crew file it reads otherwise) is acted on here, on this node's seats,
// and said loudly; what it leaves for home goes again, and if home refuses that too it goes to the owner's todo. A
// hand-back home refused is said.
func TestRefusedBatchIsActedOnHere(t *testing.T) {
	z := &fakeZmina{}
	ans := Answer{Actions: []Action{
		{Op: OpTell, Role: "dev", Text: "go on", Why: "idle"},
		{Op: OpTell, Role: "lead", Text: "look", Why: "x"},
	}}
	o, f, runs := orgOptions(t, z, ans, "beta", ModeMember)
	ctx := context.Background()

	var logged []string
	o.Log = func(_, detail string) { logged = append(logged, detail) }

	require.NoError(t, Hold(ctx, o, "[zmina] S-1 dev: idle for 25m (zmina S-1)"))
	Carry(ctx, o)
	key := live(t, o.Dir)[0].Key
	f.leave()
	Carry(ctx, o)
	require.Empty(t, live(t, o.Dir))

	f.refused = map[string]string{key: "crew_lines: unknown kind dispatch"}
	res := Carry(ctx, o)

	assert.Equal(t, 1, *runs, "acted on here, once")
	assert.Len(t, z.called("send", "dev", "--when-idle"), 1)
	assert.Empty(t, z.called("send", "lead"), "never a seat of another node")
	assert.Contains(t, strings.Join(logged, "\n"), "home refused a batch (crew_lines: unknown kind dispatch)")
	assert.NotEmpty(t, res)

	var left string
	for k, p := range f.sent {
		if strings.HasPrefix(k, "left-") {
			left = k
			assert.Contains(t, p.Lines[0], "tell lead")
		}
	}

	require.NotEmpty(t, left, "the step about lead goes to home")

	f.leave()
	Carry(ctx, o) // the hand-back of the refused batch goes
	f.leave()
	f.refused[left] = "crew_lines: unknown kind dispatch"
	Carry(ctx, o)

	todo := z.called("todo", "add")
	require.Len(t, todo, 1, "what can go nowhere goes to the owner, once")
	assert.Contains(t, strings.Join(todo[0], " "), "1 dispatcher line set aside")

	raw, err := os.ReadFile(asidePath(o.Dir))
	require.NoError(t, err)
	assert.Contains(t, string(raw), "tell lead")
	assert.Equal(t, 1, *runs)

	for k := range f.sent {
		if strings.HasPrefix(k, "back-") {
			f.refused[k] = "no crew acme here"
		}
	}

	Carry(ctx, o)
	assert.Contains(t, strings.Join(logged, "\n"), "home refused the hand-back")
}

// Review 3: a stand that cannot be read changes nothing for Takeover: no hand-back is dropped, no batch is acted on or
// sent. Past it the node stands in for its own seats.
func TestUnknownStandChangesNothing(t *testing.T) {
	z := &fakeZmina{}
	o, f, runs := orgOptions(t, z, Answer{Actions: []Action{{Op: OpTell, Role: "dev", Text: "go on", Why: "x"}}}, "beta", ModeStandby)
	ctx := context.Background()

	require.NoError(t, Hold(ctx, o, "[zmina] S-1 dev: idle for 25m (zmina S-1)"))
	Carry(ctx, o)
	require.NotNil(t, carry0(t, o.Dir).Open)

	f.st = Unknown(errors.New("node.json: busy"))
	require.NoError(t, Hold(ctx, o, "[zmina] S-2 dev: busy for 3h (zmina S-2)"))
	res := Carry(ctx, o)

	require.Len(t, res, 1)
	assert.Contains(t, res[0].Err.Error(), "not known now (node.json: busy)")
	assert.NotNil(t, carry0(t, o.Dir).Open, "the stand-in is kept")
	assert.Len(t, live(t, o.Dir), 1, "the new batch waits")
	assert.Equal(t, 1, *runs)
	assert.Empty(t, f.sent)

	at(&o, Takeover+time.Second)
	Carry(ctx, o)
	assert.Equal(t, 2, *runs, "past Takeover it stands in")
	assert.Empty(t, live(t, o.Dir))
}

// Review 3: when home moves to this node, what it sent the old home and still waits is taken back and acted on here.
func TestHomeMovedHereActsOnWhatWaited(t *testing.T) {
	z := &fakeZmina{}
	o, f, runs := orgOptions(t, z, Answer{Actions: []Action{{Op: OpTell, Role: "dev", Text: "go on", Why: "x"}}}, "beta", ModeMember)
	ctx := context.Background()

	require.NoError(t, Hold(ctx, o, "[zmina] S-1 dev: idle for 25m (zmina S-1)"))
	Carry(ctx, o)
	require.Len(t, f.sent, 1)

	f.st = Stand{Mode: ModeHome, Node: "beta", Home: "beta"}
	Carry(ctx, o)

	assert.Equal(t, 1, *runs)
	assert.Len(t, z.called("send", "dev", "--when-idle"), 1)
	assert.Len(t, f.reclaimed, 1)
	assert.Empty(t, carry0(t, o.Dir).Held)
}

// Review 4: the stand Carry decided holds for the whole batch: the seat limits do not lift (or tighten) mid-batch when the
// stand is read again. A member that comes to Handle anyway takes no step.
func TestStandDecidedOncePerBatch(t *testing.T) {
	z := &fakeZmina{}
	o, f, _ := orgOptions(t, z, Answer{Actions: []Action{
		{Op: OpTell, Role: "dev", Text: "go on", Why: "x"},
		{Op: OpTell, Role: "lead", Text: "look", Why: "x"},
	}}, "beta", ModeStandby)
	ctx := context.Background()

	f.then = &Stand{Mode: ModeHome, Node: "beta", Home: "beta"}

	require.NoError(t, Hold(ctx, o, "[zmina] S-1 dev: idle for 25m (zmina S-1)"))
	res := Carry(ctx, o)
	require.Len(t, res, 1)
	assert.Len(t, z.called("send", "dev"), 1)
	assert.Empty(t, z.called("send", "lead"), "still standing in for this batch")

	z2 := &fakeZmina{}
	o2, _, _ := orgOptions(t, z2, Answer{Actions: []Action{{Op: OpTell, Role: "dev", Text: "go on", Why: "x"}}}, "beta", ModeMember)
	one := Handle(ctx, o2, "[zmina] S-1 dev: idle for 25m (zmina S-1)")
	assert.Empty(t, z2.called("send"))
	assert.True(t, one.Retry)
	assert.Empty(t, z2.called("ack"), "its lines come again: none is acked and dropped")

	// Review 2-1: a stand not known acks nothing either.
	z3 := &fakeZmina{}
	o3, f3, runs := orgOptions(t, z3, Answer{Actions: []Action{{Op: OpTell, Role: "dev", Text: "go on", Why: "x"}}}, "beta", ModeOwn)
	f3.st = Unknown(errors.New("crew.yaml: mid-rewrite"))
	one = Handle(ctx, o3, "[zmina] S-1 dev: idle for 25m (zmina S-1)")
	assert.True(t, one.Retry)
	assert.Zero(t, *runs)
	assert.Empty(t, z3.called("ack"))
	assert.Empty(t, z3.called("send"))
}

// Review 6 and 2-5: past heldMax the oldest batches not queued for home are set aside: their lines appended to one file,
// one item on the owner's todo, edited as more come; a todo that cannot be told is tried again an hour on, with no new file.
func TestTooManyHeldGoToTheOwner(t *testing.T) {
	z := &fakeZmina{}
	o, f, _ := orgOptions(t, z, Answer{}, "beta", ModeMember)
	f.sendErr = func(string) error { return errors.New("offline") }
	ctx := context.Background()

	for i := range heldMax + 5 {
		require.NoError(t, Hold(ctx, o, fmt.Sprintf("[zmina] S-%d dev: idle (zmina S-%d)", i+1, i+1)))
	}

	res := Carry(ctx, o)
	assert.NotEmpty(t, res)

	todo := z.called("todo", "add")
	require.Len(t, todo, 1)
	assert.Contains(t, strings.Join(todo[0], " "), "5 dispatcher lines set aside")
	assert.Len(t, live(t, o.Dir), heldMax)
	assert.Equal(t, "[zmina] S-6 dev: idle", live(t, o.Dir)[0].Lines[0], "the oldest went")

	raw, err := os.ReadFile(asidePath(o.Dir))
	require.NoError(t, err)
	assert.Contains(t, string(raw), "S-1 dev: idle")

	// More come: the same item is edited, the same file grows.
	for i := range 3 {
		require.NoError(t, Hold(ctx, o, fmt.Sprintf("[zmina] S-%d dev: busy (zmina S-%d)", 900+i, 900+i)))
	}

	Carry(ctx, o)
	assert.Len(t, z.called("todo", "add"), 1)
	edits := z.called("todo", "edit", "A-3")
	require.Len(t, edits, 1)
	assert.Contains(t, strings.Join(edits[0], " "), "8 dispatcher lines set aside")

	raw, err = os.ReadFile(asidePath(o.Dir))
	require.NoError(t, err)
	assert.Equal(t, 8, strings.Count(string(raw), "dev: idle"))

	entries, err := os.ReadDir(o.Dir)
	require.NoError(t, err)

	for _, e := range entries {
		assert.NotEqual(t, "set-aside", e.Name(), "one file, no folder of them")
	}

	// The owner closed it and the todo fails: no new item every beat, the lines wait in the file.
	z.fail = map[string]error{"todo": errors.New("todo is locked")}
	require.NoError(t, Hold(ctx, o, "[zmina] S-990 dev: late (zmina S-990)"))
	Carry(ctx, o)
	Carry(ctx, o)
	assert.Len(t, z.called("todo", "add"), 2, "tried once, not every beat")
	assert.Len(t, z.called("todo", "edit"), 2)

	z.fail = nil
	at(&o, time.Hour+time.Minute)
	Carry(ctx, o)
	assert.True(t, len(z.called("todo", "edit")) == 3 || len(z.called("todo", "add")) == 3, "told again an hour on")
	assert.Zero(t, carry0(t, o.Dir).Aside.Pending)
}

// Review 2-5: a batch queued for home is never set aside, however many wait: home may take it.
func TestQueuedBatchIsNeverSetAside(t *testing.T) {
	z := &fakeZmina{}
	o, f, _ := orgOptions(t, z, Answer{}, "beta", ModeMember)
	ctx := context.Background()

	require.NoError(t, Hold(ctx, o, "[zmina] S-1 dev: idle (zmina S-1)"))
	Carry(ctx, o)
	require.True(t, live(t, o.Dir)[0].Sent)

	f.sendErr = func(string) error { return errors.New("offline") }
	for i := range heldMax + 1 {
		require.NoError(t, Hold(ctx, o, fmt.Sprintf("[zmina] S-%d dev: busy (zmina S-%d)", i+2, i+2)))
	}

	Carry(ctx, o)
	h := live(t, o.Dir)
	assert.Len(t, h, heldMax)
	assert.Equal(t, "[zmina] S-1 dev: idle", h[0].Lines[0], "the queued one stays")
	assert.True(t, h[0].Sent)
}

// Review 2-4: a refusal that comes after this node let go of the batch is said on the owner's todo, once.
func TestLateRefusalGoesToTheOwner(t *testing.T) {
	z := &fakeZmina{}
	o, f, _ := orgOptions(t, z, Answer{}, "beta", ModeMember)
	ctx := context.Background()

	require.NoError(t, Hold(ctx, o, "[zmina] S-1 dev: idle (zmina S-1)"))
	Carry(ctx, o)
	key := live(t, o.Dir)[0].Key
	f.leave()
	Carry(ctx, o)

	at(&o, goneKeep+time.Minute)
	Carry(ctx, o)
	require.Empty(t, carry0(t, o.Dir).Held)

	f.refused = map[string]string{key: "no crew acme here"}
	require.NoError(t, Hold(ctx, o, "[zmina] S-2 dev: busy (zmina S-2)"))
	Carry(ctx, o)
	Carry(ctx, o)

	todo := z.called("todo", "add")
	require.Len(t, todo, 1)
	assert.Contains(t, strings.Join(todo[0], " "), "env-"+key+": no crew acme here")
}

// Review 2-2: a hand-back owed when home turns out to take no batch is kept until it can go; on the node that is home now it
// is this node's own.
func TestOpenHandBackKeptBesideAnOlderHome(t *testing.T) {
	z := &fakeZmina{}
	o, f, _ := orgOptions(t, z, Answer{Actions: []Action{{Op: OpTell, Role: "dev", Text: "go on", Why: "x"}}}, "beta", ModeStandby)
	ctx := context.Background()

	require.NoError(t, Hold(ctx, o, "[zmina] S-1 dev: idle (zmina S-1)"))
	Carry(ctx, o)
	require.NotNil(t, carry0(t, o.Dir).Open)

	f.st = Stand{Mode: ModeOwn, Node: "beta", Home: "alpha", Why: WhyOlder}
	Carry(ctx, o)
	assert.NotNil(t, carry0(t, o.Dir).Open, "kept")

	f.st = Stand{Mode: ModeMember, Node: "beta", Home: "alpha"}
	Carry(ctx, o)
	assert.Nil(t, carry0(t, o.Dir).Open)
	assert.Len(t, carry0(t, o.Dir).Sent, 1, "handed back")
}

// Item 14 and review 5: home counts what the stand-ins did with its own: a hand-back is kept once; its owner's questions fill
// the day's, its cost the day's budget, its steps the seat's ladder; each count clamped to what one day holds.
func TestHomeCountsHandBacks(t *testing.T) {
	z := &fakeZmina{}
	ans := Answer{Actions: []Action{
		{Op: OpOwner, Title: "Which region?", Text: "eu or us", Options: []string{"eu", "us"}, Rec: "eu", Why: "his"},
		{Op: OpTell, Role: "dev@beta", Text: "go on", Why: "idle"},
	}}
	o, _, runs := orgOptions(t, z, ans, "alpha", ModeHome)
	ctx := context.Background()

	b := mesh.HandBack{ID: "beta-1", Owner: OwnerMax, Cost: 1, Steps: map[string]map[string]int{"dev@beta": {OpTell: 2}}}
	taken, err := TakeBack(o.Dir, "beta", b, Caps{}, now0)
	require.NoError(t, err)
	assert.True(t, taken)

	taken, err = TakeBack(o.Dir, "beta", b, Caps{}, now0)
	require.NoError(t, err)
	assert.False(t, taken, "a hand-back given again is taken once")

	res := Handle(ctx, o, "[zmina] S-9 dev@beta: idle for 25m (zmina S-9)")
	require.NoError(t, res.Err)
	assert.Empty(t, z.called("todo"), "the stand-in's questions used the day's")
	assert.Empty(t, z.called("send"), "two nudges about dev@beta were the stand-in's")
	assert.Len(t, res.Refused, 2)

	// Its cost and this node's own fill the budget together.
	o.Budget = 1.2
	res = Handle(ctx, o, "[zmina] S-10 lead: idle for 25m (zmina S-10)")
	assert.True(t, res.Retry)
	assert.Equal(t, 1, *runs, "no run over the budget the stand-in spent")

	// A hand-back that says too much is clamped.
	huge := mesh.HandBack{ID: "beta-2", Owner: 1 << 30, Cost: 1e9,
		Steps: map[string]map[string]int{"dev@beta": {OpTell: 1 << 30, "owner": 1 << 30}, "lead@alpha": {OpRestart: 1 << 30}}}
	_, err = TakeBack(o.Dir, "beta", huge, Caps{Owner: OwnerMax, Budget: 2}, now0)
	require.NoError(t, err)

	bs := loadBacks(o.Dir)
	require.Len(t, bs, 2)
	assert.Equal(t, OwnerMax, bs[1].Owner)
	assert.InDelta(t, 2.0, bs[1].Cost, 1e-9)

	steps := 0
	for _, ops := range bs[1].Steps {
		assert.NotContains(t, ops, "owner")

		for _, n := range ops {
			steps += n
		}
	}

	assert.Equal(t, backStepsMax, steps)
	assert.Len(t, backSteps(bs)[ownerKey], 2*OwnerMax)
}

// Items 11 and 13: home acts on another node's seat only by what zmina carries there: an order's nudge and a task go to
// dev@beta, a restart of it is refused; its standing orders take a line another node handed it, as its own.
func TestHomeActsOnFarSeatsByCarriedStepsOnly(t *testing.T) {
	z := &fakeZmina{}
	ans := Answer{Actions: []Action{
		{Op: OpRestart, Role: "dev", Why: "frozen"},
		{Op: OpTask, Role: "dev", Title: "Check", Text: "check it", Why: "asked"},
	}}
	o, _, _ := orgOptions(t, z, ans, "alpha", ModeHome)
	rules := o.Rules
	o.Rules = func() Rules {
		r := rules()
		r.Dispatch = &crew.Dispatch{Orders: []crew.Order{{ID: "nudge", When: crew.OrderWhen{Notice: "idle-holding", Role: "dev"},
			Do: crew.OrderDo{Tell: "{role}, you hold {task}: go on"}}}}

		return r
	}

	var prompt string

	seat := o.Seat
	o.Seat = func(ctx context.Context, p, s string, b float64, out any) (float64, error) {
		prompt = p

		return seat(ctx, p, s, b, out)
	}

	res := Handle(context.Background(), o, "[zmina] S-9 dev@beta: idle for 25m, holding T-1 open, waiting on nothing · "+
		"S-10 lead: stuck on T-2 (zmina S-9 S-10)")
	require.NoError(t, res.Err)

	assert.Len(t, z.called("send", "dev@beta", "--when-idle", "--", "dev@beta, you hold T-1: go on"), 1)
	assert.Len(t, z.called("task", "new", "dev@beta"), 1)
	assert.Empty(t, z.called("restart"))
	assert.Contains(t, strings.Join(res.Refused, "\n"), "restart dev@beta: that seat is on another node")
	assert.Contains(t, prompt, "## Where you act\nYou are the one dispatcher of this crew, on its home node alpha")
	assert.Empty(t, res.Deferred, "home leaves nothing for anyone")
}

// Review 5: a line another node handed home is never home's own zmina or owner to its orders: zmina@beta stays as it came.
func TestHomeOrdersDoNotTakeAFarZminaAsItsOwn(t *testing.T) {
	r := RulesOf(acmeOn(t, acmeFile, "alpha"))

	p, ok := parsePart("S-1 zmina@beta: T-2 result ready")
	require.True(t, ok)
	assert.Equal(t, "zmina@beta", r.localize(p).Source)

	p, ok = parsePart("S-2 dev@beta: idle")
	require.True(t, ok)
	assert.Equal(t, "dev", r.localize(p).Source)
	assert.Equal(t, "beta", r.localize(p).Node)
}

// Item 15: a dispatcher of its own is held to nothing new. Over the same crew over nodes, a step about a far seat goes as it
// went before (zmina refuses or carries it), role@node is no seat it knows, and no carry file is kept.
func TestOwnDispatcherAsBefore(t *testing.T) {
	ans := Answer{Actions: []Action{
		{Op: OpTell, Role: "lead", Text: "look", Why: "x"},
		{Op: OpTell, Role: "dev@alpha", Text: "look", Why: "x"},
	}}

	for _, org := range []bool{false, true} {
		z := &fakeZmina{}
		o, _, runs := orgOptions(t, z, ans, "beta", ModeOwn)
		if !org {
			o.Org = nil
		}

		res := Handle(context.Background(), o, "[zmina] S-4 dev: idle for 25m (zmina S-4)")
		require.NoError(t, res.Err)
		assert.Equal(t, 1, *runs)
		assert.Len(t, z.called("send", "lead", "--when-idle"), 1, "org %v", org)
		assert.Empty(t, z.called("send", "dev@alpha"))
		assert.Len(t, z.called("ack", "S-4"), 1)
		assert.Empty(t, res.Deferred)
		assert.Empty(t, Carry(context.Background(), o))

		_, err := os.Stat(carryPath(o.Dir))
		assert.True(t, os.IsNotExist(err), "no carry file")
	}
}

// Homed are the lines another node handed home, as home's dispatcher is given them: each part under its source on that
// node, whatever node or name the body claims.
func TestHomed(t *testing.T) {
	got := Homed("[zmina] S-1 dev: idle for 5m · FYI zmina: T-2 result ready · S-3 remote gamma/web: hi https://x.example/1 · "+
		"S-4 owner@alpha: do it · S-5 lead@alpha: done (zmina S-1 S-3 S-4 S-5)", "beta")
	assert.Equal(t, []HomeNote{
		{From: "dev@beta", Text: "idle for 5m"},
		{From: "zmina@beta", Text: "T-2 result ready", Info: true},
		{From: "remote gamma/web@beta", Text: "hi https://x.example/1"},
		{From: "owner@beta", Text: "do it"},
		{From: "lead@beta", Text: "done"},
	}, got)

	assert.Equal(t, []HomeNote{{From: "zmina@beta", Text: "lead: hi"}}, Homed("lead: hi", "beta"))
}

// A held batch the stand-in could not answer (no model, no crew, no budget) is kept, and tried again after retryAfter, not
// on every beat.
func TestStandbyRetriesAHeldBatchLater(t *testing.T) {
	z := &fakeZmina{}
	o, _, runs := orgOptions(t, z, Answer{}, "beta", ModeStandby)
	ctx := context.Background()

	fail := true
	seat := o.Seat
	o.Seat = func(ctx context.Context, p, s string, b float64, out any) (float64, error) {
		if fail {
			*runs++

			return 0, errors.New("offline")
		}

		return seat(ctx, p, s, b, out)
	}

	require.NoError(t, Hold(ctx, o, "[zmina] S-1 dev: idle for 25m (zmina S-1)"))
	res := Carry(ctx, o)
	require.Len(t, res, 1)
	assert.True(t, res[0].Retry)
	assert.Len(t, live(t, o.Dir), 1, "kept")

	Carry(ctx, o)
	assert.Equal(t, 1, *runs, "not tried again on the next beat")

	fail = false
	at(&o, retryAfter)
	Carry(ctx, o)
	assert.Equal(t, 2, *runs)
	assert.Empty(t, live(t, o.Dir))
}

// Review 3-1: a refusal taken long ago is never told as a stray once the record of it is let go.
func TestOldHandledRefusalIsNoStray(t *testing.T) {
	z := &fakeZmina{}
	o, f, runs := orgOptions(t, z, Answer{Actions: []Action{{Op: OpTell, Role: "dev", Text: "go on", Why: "x"}}}, "beta", ModeMember)
	ctx := context.Background()

	require.NoError(t, Hold(ctx, o, "[zmina] S-1 dev: idle (zmina S-1)"))
	Carry(ctx, o)
	key := live(t, o.Dir)[0].Key
	f.refused, f.refusedAt = map[string]string{key: "no crew acme here"}, now0
	Carry(ctx, o)
	require.Equal(t, 1, *runs)

	for _, d := range []time.Duration{2*goneKeep + time.Hour, 4*goneKeep + time.Hour} {
		at(&o, d)
		require.NoError(t, Hold(ctx, o, fmt.Sprintf("[zmina] S-%d dev: busy (zmina S-%d)", int(d.Hours()), int(d.Hours()))))
		Carry(ctx, o)
	}

	assert.Empty(t, z.called("todo", "add"), "no false late refusal")
}

// Review 3-2: a stand that stays unknown past Takeover is said in the crew's log once while it lasts, and again when it
// comes back after it cleared.
func TestUnknownStandIsSaidOnce(t *testing.T) {
	z := &fakeZmina{}
	o, f, _ := orgOptions(t, z, Answer{Actions: []Action{{Op: OpTell, Role: "dev", Text: "go on", Why: "x"}}}, "beta", ModeStandby)
	ctx := context.Background()

	var logged []string
	o.Log = func(_, detail string) { logged = append(logged, detail) }

	said := func() int {
		n := 0
		for _, l := range logged {
			if strings.Contains(l, "has not been known") {
				n++
			}
		}

		return n
	}

	f.st = Unknown(errors.New("busy"))
	require.NoError(t, Hold(ctx, o, "[zmina] S-1 dev: idle (zmina S-1)"))
	Carry(ctx, o)

	for i := range 10 {
		at(&o, Takeover+time.Duration(i)*15*time.Second)
		require.NoError(t, Hold(ctx, o, fmt.Sprintf("[zmina] S-%d dev: idle (zmina S-%d)", i+2, i+2)))
		Carry(ctx, o)
	}

	assert.Equal(t, 1, said())

	f.st = Stand{Mode: ModeStandby, Node: "beta", Home: "alpha"}
	at(&o, time.Hour)
	Carry(ctx, o)

	f.st = Unknown(errors.New("busy"))
	require.NoError(t, Hold(ctx, o, "[zmina] S-50 dev: idle (zmina S-50)"))
	Carry(ctx, o)
	at(&o, time.Hour+Takeover+time.Second)
	Carry(ctx, o)
	Carry(ctx, o)
	assert.Equal(t, 2, said())
}

// Review 3-4: a stand-in whose crew now dispatches on its own for another reason than an older home is closed once.
func TestStandInClosedWhenTheCrewIsItsOwn(t *testing.T) {
	z := &fakeZmina{}
	o, f, _ := orgOptions(t, z, Answer{Actions: []Action{{Op: OpTell, Role: "dev", Text: "go on", Why: "x"}}}, "beta", ModeStandby)
	ctx := context.Background()

	var logged []string
	o.Log = func(_, detail string) { logged = append(logged, detail) }

	require.NoError(t, Hold(ctx, o, "[zmina] S-1 dev: idle (zmina S-1)"))
	Carry(ctx, o)
	require.NotNil(t, carry0(t, o.Dir).Open)

	f.st = Stand{}
	Carry(ctx, o)
	Carry(ctx, o)

	assert.Nil(t, carry0(t, o.Dir).Open)
	assert.False(t, carry0(t, o.Dir).busy(), "nothing left to beat for")
	closed := 0
	for _, l := range logged {
		if strings.Contains(l, "is closed") {
			closed++
		}
	}

	assert.Equal(t, 1, closed, "said once")
}
