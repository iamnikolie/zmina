package pass

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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
// last exchange, on this node's clock), and its own whenever no organization's home applies to it.
func TestStandOf(t *testing.T) {
	now := now0
	onA, onB := acmeOn(t, acmeFile, "alpha"), acmeOn(t, acmeFile, "beta")

	st := StandOf(onA, "acme", corp("alpha"), time.Time{}, now)
	assert.Equal(t, ModeHome, st.Mode)
	assert.Equal(t, "home alpha", st.Line(time.UTC))

	st = StandOf(onB, "acme", corp("alpha"), now.Add(-4*time.Minute), now)
	assert.Equal(t, ModeMember, st.Mode)
	assert.Equal(t, "home alpha", st.Line(time.UTC))

	reached := time.Date(2026, 1, 1, 9, 50, 0, 0, time.UTC)
	st = StandOf(onB, "acme", corp("alpha"), reached, now)
	assert.Equal(t, ModeStandby, st.Mode)
	assert.Equal(t, reached.Add(Takeover), st.Since)
	assert.Equal(t, "standing in on beta since 09:55, home unreachable", st.Line(time.UTC))

	assert.Equal(t, "standing in on beta, home alpha never reached", StandOf(onB, "acme", corp("alpha"), time.Time{}, now).Line(time.UTC))

	// Its own dispatcher, as before: no organization, none held, a home that runs no dispatcher of acme, a crew the
	// declaration does not bind, a dispatcher that is a model session, a crew on one node.
	noOrg := acmeOn(t, strings.Replace(acmeFile, "org: corp\n", "", 1), "beta")
	claude := acmeOn(t, strings.Replace(acmeFile, "{runtime: pass}", "{}", 1), "beta")
	lone := acmeOn(t, "org: corp\nnamespace: ~/ns\ndir: ~\nroles:\n  dispatcher: {runtime: pass}\n  dev: {}\n", "beta")

	for name, st := range map[string]Stand{
		"no organization":    StandOf(noOrg, "acme", corp("alpha"), now, now),
		"no declaration":     StandOf(onB, "acme", nil, now, now),
		"home is not acme's": StandOf(onB, "acme", corp("gamma"), now, now),
		"not bound":          StandOf(onB, "other", corp("alpha"), now, now),
		"claude dispatcher":  StandOf(claude, "acme", corp("alpha"), now, now),
		"one node":           StandOf(lone, "acme", corp("alpha"), now, now),
	} {
		assert.Equal(t, ModeOwn, st.Mode, name)
		assert.Empty(t, st.Line(time.UTC), name)
	}
}

// fakeOrg is home as a test has it: the stand it gives, what was sent under each key and whether it still waits.
type fakeOrg struct {
	st        Stand
	sent      map[string]mesh.Dispatch
	waits     map[string]bool
	reclaimed []string
	syncing   bool
	sendErr   error
}

func (f *fakeOrg) Stand() Stand { return f.st }

func (f *fakeOrg) Send(_ context.Context, key string, p mesh.Dispatch) error {
	if f.sendErr != nil {
		return f.sendErr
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

func held0(t *testing.T, dir string) []held {
	t.Helper()

	return loadCarry(dir).Held
}

// Item 11: a node whose home is reached acts on nothing it takes. It keeps the batch, acks it, sends it home and lets it go
// once it left; a line said again under an id already taken is not kept twice.
func TestMemberSendsHomeAndActsOnNothing(t *testing.T) {
	z := &fakeZmina{}
	o, f, runs := orgOptions(t, z, Answer{Actions: []Action{{Op: OpTell, Role: "dev", Text: "go on", Why: "x"}}}, "beta", ModeMember)
	ctx := context.Background()

	batch := "[zmina] S-4 dev: idle for 25m, holding T-1 open, waiting on nothing (zmina S-4)"
	require.NoError(t, Hold(ctx, o, batch))
	require.NoError(t, Hold(ctx, o, "[zmina] S-4 (still pending since 10:00) dev: idle for 25m, holding T-1 open, waiting on nothing (zmina S-4)"))

	assert.Len(t, z.called("ack", "S-4"), 2, "acked each time it came")
	require.Len(t, held0(t, o.Dir), 1, "said again, it is kept once")

	Carry(ctx, o)

	require.Len(t, f.sent, 1)
	for _, p := range f.sent {
		assert.Equal(t, []string{"[zmina] S-4 dev: idle for 25m, holding T-1 open, waiting on nothing"}, p.Lines)
		assert.Nil(t, p.Back)
	}

	assert.Zero(t, *runs, "no model run on a node that is not home")
	assert.Empty(t, z.called("send"), "no step on a node that is not home")
	require.Len(t, held0(t, o.Dir), 1, "kept while it waits in the outbox")

	for k := range f.waits {
		f.waits[k] = false
	}

	Carry(ctx, o)
	assert.Empty(t, held0(t, o.Dir), "let go once home holds it")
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

	c := loadCarry(o.Dir)
	require.NotNil(t, c.Open)
	assert.Empty(t, c.Held)
	assert.Equal(t, 1, c.Open.Owner)
	assert.InDelta(t, 0.02, c.Open.Cost, 1e-9)
	assert.Equal(t, map[string][]string{"dev@beta": {OpTell}}, c.Open.Steps)
	assert.Len(t, c.Open.Left, 3)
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

	keys := []string{held0(t, o.Dir)[0].Key, held0(t, o.Dir)[1].Key}
	f.waits[keys[0]] = false // the first left before home went out of reach

	f.st.Mode = ModeStandby
	f.syncing = true
	Carry(ctx, o)
	assert.Zero(t, *runs, "nothing is told while a sync could hand it over")
	assert.Len(t, held0(t, o.Dir), 2)

	f.syncing = false
	res := Carry(ctx, o)

	require.Len(t, res, 1)
	assert.Equal(t, 1, *runs, "the one that waited is acted on here, once")
	assert.Contains(t, res[0].Batch, "busy for 3h")
	assert.Equal(t, keys, f.reclaimed)
	assert.Empty(t, held0(t, o.Dir))

	Carry(ctx, o)
	assert.Equal(t, 1, *runs, "and never again")
}

// Items 12 and 14: when home answers again the stand-in hands back what it did, with the steps it left for home, before any
// new batch goes; it is kept until it left.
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
	require.Len(t, res, 2)
	assert.Contains(t, res[0].Summary, "handed back to home alpha")

	var back *mesh.HandBack

	var left []string

	for k, p := range f.sent {
		if strings.HasPrefix(k, "back-") {
			back, left = p.Back, p.Lines
		}
	}

	require.NotNil(t, back)
	assert.Equal(t, 1, back.Owner)
	assert.InDelta(t, 0.02, back.Cost, 1e-9)
	assert.Equal(t, map[string][]string{"dev@beta": {OpTell}}, back.Steps)
	require.Len(t, left, 1)
	assert.Contains(t, left[0], "left for home by the stand-in: tell lead")

	c := loadCarry(o.Dir)
	assert.Nil(t, c.Open)
	require.Len(t, c.Sent, 1)

	for k := range f.waits {
		f.waits[k] = false
	}

	Carry(ctx, o)
	assert.Empty(t, loadCarry(o.Dir).Sent)
}

// Item 14: home counts what the stand-ins did with its own: a hand-back is kept once; its owner's questions fill the day's,
// its cost the day's budget, its steps the seat's ladder.
func TestHomeCountsHandBacks(t *testing.T) {
	z := &fakeZmina{}
	ans := Answer{Actions: []Action{
		{Op: OpOwner, Title: "Which region?", Text: "eu or us", Options: []string{"eu", "us"}, Rec: "eu", Why: "his"},
		{Op: OpTell, Role: "dev@beta", Text: "go on", Why: "idle"},
	}}
	o, _, runs := orgOptions(t, z, ans, "alpha", ModeHome)
	ctx := context.Background()

	b := mesh.HandBack{ID: "beta-1", Owner: OwnerMax, Cost: 1, Steps: map[string][]string{"dev@beta": {OpTell, OpTell}}}
	taken, err := TakeBack(o.Dir, "beta", b, now0)
	require.NoError(t, err)
	assert.True(t, taken)

	taken, err = TakeBack(o.Dir, "beta", b, now0)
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

// Homed are the lines another node handed home, as home's dispatcher is given them: each part under its source there.
func TestHomed(t *testing.T) {
	got := Homed("[zmina] S-1 dev: idle for 5m · FYI zmina: T-2 result ready · S-3 remote gamma/web: hi https://x.example/1 (zmina S-1 S-3)", "beta")
	assert.Equal(t, []HomeNote{
		{From: "dev@beta", Text: "idle for 5m"},
		{From: "zmina@beta", Text: "T-2 result ready", Info: true},
		{From: "remote gamma/web", Text: "hi https://x.example/1"},
	}, got)

	assert.Equal(t, []HomeNote{{From: "beta", Text: "lead: hi"}}, Homed("lead: hi", "beta"))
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
	assert.Len(t, held0(t, o.Dir), 1, "kept")

	Carry(ctx, o)
	assert.Equal(t, 1, *runs, "not tried again on the next beat")

	fail = false
	o.Now = func() time.Time { return now0.Add(retryAfter) }
	Carry(ctx, o)
	assert.Equal(t, 2, *runs)
	assert.Empty(t, held0(t, o.Dir))
}
