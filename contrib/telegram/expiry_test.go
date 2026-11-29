package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"slices"
	"strings"
	"testing"
	"time"
)

// rawRelay is a relayed machine's line that the test drives by hand: its hello is said, and nothing reads the requests
// until the test does (a laptop asleep with them in its socket).
type rawRelay struct {
	c  net.Conn
	sc *bufio.Scanner
}

func (rw *relayWorld) rawConnect(hello string) *rawRelay {
	rw.t.Helper()

	c, err := net.Dial("unix", rw.s.relaySock())
	if err != nil {
		rw.t.Fatal(err)
	}

	rw.t.Cleanup(func() { _ = c.Close() })

	if _, err := c.Write([]byte(hello + "\n")); err != nil {
		rw.t.Fatal(err)
	}

	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 64<<10), relayLineMax)

	return &rawRelay{c: c, sc: sc}
}

func helloNow() string {
	return fmt.Sprintf(`{"hello":"notebook","v":%d,"now":%d}`, relayV, time.Now().UnixMilli())
}

// next is the next request the hub wrote.
func (r *rawRelay) next(t *testing.T) relayReq {
	t.Helper()

	_ = r.c.SetReadDeadline(time.Now().Add(2 * time.Second))

	if !r.sc.Scan() {
		t.Fatalf("no request: %v", r.sc.Err())
	}

	var req relayReq
	if err := json.Unmarshal(r.sc.Bytes(), &req); err != nil {
		t.Fatal(err)
	}

	return req
}

func (rw *relayWorld) relayConf() RelayConfig {
	return RelayConfig{Node: "notebook", SSH: []string{"ssh"}, Name: "telegram", Crews: []string{rw.home.Crew}}
}

// A /d whose request went to a machine that does not read it (asleep, its line still open): the hub stops waiting and
// says it does not know, never "not sent"; when the machine wakes after the request's expiry, it refuses it unrun.
func TestARelayedWriteThatExpiredIsNotRunOnWake(t *testing.T) {
	rw := newRelayWorld(t)
	r := rw.rawConnect(helloNow())
	rw.waitFor(func() bool { return rw.s.relay.connected("notebook") })

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	said := rw.s.d(ctx, "notebook/home do the operation")
	if strings.Contains(said, "не передано") || !strings.Contains(said, "не знаю, дошло ли") || !strings.Contains(said, "прежде чем слать её снова") {
		t.Fatalf("an unknown outcome said as: %s", said)
	}

	req := r.next(t)
	if req.Until <= 0 || req.Key == "" || req.Op != "d" {
		t.Fatalf("request %+v", req)
	}

	var in writeReq
	if err := json.Unmarshal(req.Stdin, &in); err != nil || in.Until != req.Until {
		t.Fatalf("the write's own expiry %+v (%v), the request's %d", in, err, req.Until)
	}

	time.Sleep(time.Until(time.UnixMilli(req.Until)) + 10*time.Millisecond)

	rep := relayServe(context.Background(), rw.relayConf(), req, rw.run.run, newRelayMemo())
	if !strings.Contains(rep.Err, "просрочено") || len(rw.sends()) != 0 {
		t.Fatalf("an expired write ran on wake: %+v, sends %q", rep, rw.sends())
	}

	// The same expiry holds below the relay: remote refuses a write whose own expiry passed, or that has none.
	for _, until := range []int64{0, time.Now().Add(-time.Second).UnixMilli()} {
		stdin, _ := json.Marshal(writeReq{Text: "late", Until: until})

		var out bytes.Buffer
		if err := remoteMain(context.Background(), rw.home.Crew, "telegram", "d", nil, bytes.NewReader(stdin), &out, rw.run.run); err != nil {
			t.Fatal(err)
		}

		if !strings.Contains(out.String(), `"ok":false`) || strings.Contains(out.String(), "unknown") || len(rw.sends()) != 0 {
			t.Fatalf("until %d: %s, sends %q", until, out.String(), rw.sends())
		}
	}
}

// A relay of an older build (no clock in its hello) is not taken: its requests would carry no expiry it keeps.
func TestARelayWithNoClockIsRefused(t *testing.T) {
	rw := newRelayWorld(t)
	rw.rawConnect(`{"hello":"notebook","v":1}`)

	time.Sleep(100 * time.Millisecond)

	if rw.s.relay.connected("notebook") {
		t.Fatal("a v1 relay was taken")
	}

	if !strings.Contains(rw.logbuf.String(), "speaks v1, not v2") {
		t.Fatalf("log: %s", rw.logbuf.String())
	}
}

// The relay runs a /d, and the line breaks before its reply: the hub says it does not know. The owner sends the same line
// again once the machine is back: the relay, which remembers the key of what it did, gives the first run's reply and
// does not deliver it twice. A press of the same answer is kept the same way.
func TestALostReplyAndTheSameWriteAgainDeliverOnce(t *testing.T) {
	rw := newRelayWorld(t)
	memo := newRelayMemo()
	r := rw.rawConnect(helloNow())
	rw.waitFor(func() bool { return rw.s.relay.connected("notebook") })

	go func() {
		req := r.next(t)
		relayServe(context.Background(), rw.relayConf(), req, rw.run.run, memo) // run there; its reply is lost with the line
		_ = r.c.Close()
	}()

	said := rw.s.d(context.Background(), "home do the operation")
	if !strings.Contains(said, "не знаю, дошло ли (связь с notebook оборвалась до ответа)") {
		t.Fatalf("a lost reply said as: %s", said)
	}

	if len(rw.sends()) != 1 {
		t.Fatalf("sends %q", rw.sends())
	}

	// The machine connects again (a new line, the same relay process): the same line is not delivered again.
	conf := rw.relayConf()
	c, err := net.Dial("unix", rw.s.relaySock())
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); _ = c.Close() })

	go func() { _ = relaySession(ctx, conf, c, c, rw.run.run, memo) }()

	rw.waitFor(func() bool { return rw.s.relay.connected("notebook") })

	said = rw.s.d(context.Background(), "home   do the operation")
	if !strings.Contains(said, "home: передано диспетчеру · delivered to lead") || len(rw.sends()) != 1 {
		t.Fatalf("the same line again: %s, sends %q", said, rw.sends())
	}

	// Another line is another write.
	if said := rw.s.d(context.Background(), "home another thing"); !strings.Contains(said, "передано") || len(rw.sends()) != 2 {
		t.Fatalf("another line: %s, sends %q", said, rw.sends())
	}

	// A press of the same answer, twice: run once, and the second is told what the first got.
	rw.tell(rw.home, rw.ask(rw.home, "A-5", "decide", "", "yes", "no"))

	if err := rw.s.fetch(context.Background(), rw.home); err != nil {
		t.Fatal(err)
	}

	rw.s.pass(context.Background())

	card, _ := rw.card(rw.home, "A-5")
	argv := card.Event.Answer.Options[0].Argv

	for range 2 {
		if o, said := rw.s.answer(context.Background(), rw.home.Label, argv, ""); o != done {
			t.Fatalf("answer: %v %s", o, said)
		}
	}

	n := 0

	for _, a := range rw.run.answered() {
		if slices.Equal(a, argv) {
			n++
		}
	}

	if n != 1 {
		t.Fatalf("answered %d times", n)
	}
}

// What the relay remembers: only a write that was done, for relayMemoKeep, at most relayMemoMax keys, in memory.
func TestTheRelayRemembersOnlyWritesDoneForAWhile(t *testing.T) {
	m := newRelayMemo()
	now := time.Now()
	m.now = func() time.Time { return now }

	e, first := m.claim("k")
	if !first {
		t.Fatal("a new key is not the caller's to run")
	}

	// One asked again while it runs waits for it.
	if e2, first := m.claim("k"); first || e2 != e {
		t.Fatal("a key that runs was run again")
	}

	m.settle("k", e, relayReply{Out: []byte(`{"ok":false,"said":"busy"}`)}, false)

	if _, first := m.claim("k"); !first {
		t.Fatal("a write that was not done is remembered: asking again would never run it")
	}

	e, _ = m.claim("k")
	m.settle("k", e, relayReply{Out: []byte(`{"ok":true}`)}, true)

	if _, first := m.claim("k"); first {
		t.Fatal("a write done is run again")
	}

	now = now.Add(relayMemoKeep)

	if _, first := m.claim("k"); !first {
		t.Fatal("a write is remembered past relayMemoKeep")
	}

	for i := range relayMemoMax + 50 {
		e, _ := m.claim(fmt.Sprint(i))
		m.settle(fmt.Sprint(i), e, relayReply{}, true)
	}

	if len(m.m) > relayMemoMax {
		t.Fatalf("%d keys remembered", len(m.m))
	}
}

// A read (todo, status, fetch) has no key: it runs each time it is asked, and its expiry is all that is added.
func TestARelayedReadRunsEachTime(t *testing.T) {
	rw := newRelayWorld(t)
	rw.connect("notebook", rw.home.Crew)
	rw.run.todo[rw.home.Crew] = todoJSON()

	for range 3 {
		if _, _, err := rw.s.todo(context.Background(), rw.home); err != nil {
			t.Fatal(err)
		}
	}

	n := 0

	for _, a := range rw.run.argvs {
		if slices.Contains(a, "todo") && slices.Contains(a, "ls") {
			n++
		}
	}

	if n != 3 {
		t.Fatalf("todo ls ran %d times", n)
	}
}

// Over ssh (or sudo) a write whose run outlived the hub's wait is unknown, never "not sent"; one the far side refused
// unrun is not done.
func TestAnSSHWriteThatTimedOutIsUnknown(t *testing.T) {
	w := newWorld(t)
	w.s.run = func(ctx context.Context, argv []string, stdin []byte, env []string) ([]byte, int, error) {
		<-ctx.Done()

		return nil, -1, nil // killed: ssh says nothing
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()

	if said := w.s.d(ctx, "box/site do it"); !strings.Contains(said, "site: не знаю, дошло ли") {
		t.Fatalf("/d: %s", said)
	}

	ctx2, cancel2 := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel2()

	if o, said := w.s.answer(ctx2, w.site.Label, []string{"zmina", "--crew", w.site.Crew, "todo", "done", "--by", "telegram", "--", "A-1"}, ""); o != unknown {
		t.Fatalf("answer: %v %s", o, said)
	}

	// The far side said it refused it: surely not done.
	w.s.run = func(ctx context.Context, argv []string, stdin []byte, env []string) ([]byte, int, error) {
		return []byte(`{"ok":false,"said":"просрочено на 3s: хаб уже не ждал ответа, не выполнено"}` + "\n"), 0, nil
	}

	if said := w.s.d(context.Background(), "box/site do it"); !strings.Contains(said, "site: не передано: просрочено") {
		t.Fatalf("/d: %s", said)
	}
}
