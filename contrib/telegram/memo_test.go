package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// What the relay remembers of its writes, and what a write asked again gets: never a second run of one that may have
// taken effect, its outcome known or not, while a request under its key can still come; a run again of one that surely
// did not run.

// countingRun is the fake programs of rw, with a write's run (zmina send, or an answer) handed to write first: it
// counts them, and does what write says.
type countingRun struct {
	mu    sync.Mutex
	n     int
	base  runner
	write func(ctx context.Context, n int) ([]byte, int, bool)
}

func (c *countingRun) run(ctx context.Context, argv []string, stdin []byte, env []string) ([]byte, int, error) {
	if !slices.Contains(argv, "send") && !slices.Contains(argv, "done") {
		return c.base(ctx, argv, stdin, env)
	}

	c.mu.Lock()
	c.n++
	n := c.n
	c.mu.Unlock()

	if c.write != nil {
		if out, code, ok := c.write(ctx, n); ok {
			return out, code, nil
		}
	}

	return c.base(ctx, argv, stdin, env)
}

func (c *countingRun) runs() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.n
}

// writeOf is a relayed request of op (d or answer) for rw's crew, expiring d from now: a /d of text, or an answer that
// marks A-1 done.
func (rw *relayWorld) writeOf(op, text string, d time.Duration) relayReq {
	until := time.Now().Add(d).UnixMilli()
	w := writeReq{Text: text, Until: until}
	key := writeKey("d", rw.home.Crew, text)

	if op == "answer" {
		w = writeReq{Argv: []string{"zmina", "--crew", rw.home.Crew, "todo", "done", "--by", "telegram", "--", "A-1"}, Until: until}
		key = writeKey("answer", rw.home.Crew, w.Argv...)
	}

	in, _ := json.Marshal(w)

	return relayReq{ID: 1, Crew: rw.home.Crew, Name: "telegram", Op: op, Stdin: in, Until: until, Key: key}
}

func replyOf(t *testing.T, rep relayReply) remoteReply {
	t.Helper()

	var r remoteReply
	if rep.Err != "" || json.Unmarshal(rep.Out, &r) != nil {
		t.Fatalf("not a write's reply: %+v (%s)", rep, rep.Out)
	}

	return r
}

// A write whose run outlived its time (unknown), or was killed, is not run again under the same key: the second request
// is told it is unknown and that it was not run again. Every write op.
func TestAWriteOfUnknownOutcomeIsNotRunAgain(t *testing.T) {
	for _, op := range []string{"d", "answer"} {
		for _, how := range []string{"timeout", "killed"} {
			t.Run(op+"/"+how, func(t *testing.T) {
				rw := newRelayWorld(t)
				memo := newRelayMemo()
				c := &countingRun{base: rw.run.run, write: func(ctx context.Context, n int) ([]byte, int, bool) {
					if n > 1 {
						return nil, 0, false
					}

					if how == "timeout" {
						<-ctx.Done() // it delivered, and did not end in time

						return nil, -1, true
					}

					return []byte("signal: killed"), -1, true // delivered, then killed
				}}

				first := relayServe(context.Background(), rw.relayConf(), rw.writeOf(op, "do it", 40*time.Millisecond), c.run, memo)
				if r := replyOf(t, first); !r.Unknown || r.OK || c.runs() != 1 {
					t.Fatalf("first: %s, runs %d", first.Out, c.runs())
				}

				second := relayServe(context.Background(), rw.relayConf(), rw.writeOf(op, "do it", time.Second), c.run, memo)
				if r := replyOf(t, second); !r.Unknown || !strings.Contains(r.Said, "второй раз не выполнена") || c.runs() != 1 {
					t.Fatalf("asked again: %s, runs %d", second.Out, c.runs())
				}
			})
		}
	}
}

// A write asked again while its first run still runs is not run a second time: the second request waits until it
// expires and is told the outcome is unknown; one asked after the run ended gets its reply.
func TestAWriteAskedAgainWhileItRunsIsNotRunAgain(t *testing.T) {
	for _, op := range []string{"d", "answer"} {
		t.Run(op, func(t *testing.T) {
			rw := newRelayWorld(t)
			memo := newRelayMemo()
			release, started := make(chan struct{}), make(chan struct{})
			c := &countingRun{base: rw.run.run, write: func(ctx context.Context, n int) ([]byte, int, bool) {
				if n == 1 {
					close(started)
					<-release
				}

				return nil, 0, false
			}}

			firstDone := make(chan relayReply, 1)

			go func() {
				firstDone <- relayServe(context.Background(), rw.relayConf(), rw.writeOf(op, "do it", time.Minute), c.run, memo)
			}()

			<-started

			again := relayServe(context.Background(), rw.relayConf(), rw.writeOf(op, "do it", 50*time.Millisecond), c.run, memo)
			if r := replyOf(t, again); !r.Unknown || !strings.Contains(r.Said, "ещё выполняется") || c.runs() != 1 {
				t.Fatalf("asked again while it runs: %s, runs %d", again.Out, c.runs())
			}

			// The relay stops while the first still runs: unknown, never not done.
			ctx, cancel := context.WithCancel(context.Background())
			cancel()

			stopping := relayServe(ctx, rw.relayConf(), rw.writeOf(op, "do it", time.Minute), c.run, memo)
			if r := replyOf(t, stopping); !r.Unknown || c.runs() != 1 {
				t.Fatalf("asked again as the relay stops: %s, runs %d", stopping.Out, c.runs())
			}

			close(release)

			if r := replyOf(t, <-firstDone); !r.OK {
				t.Fatalf("first: %+v", r)
			}

			after := relayServe(context.Background(), rw.relayConf(), rw.writeOf(op, "do it", time.Minute), c.run, memo)
			if r := replyOf(t, after); !r.OK || c.runs() != 1 {
				t.Fatalf("asked again after it ran: %s, runs %d", after.Out, c.runs())
			}
		})
	}
}

// A write that surely did not run (zmina said no, or it was refused before it ran) is forgotten: asked again, it runs.
func TestAWriteThatSurelyDidNotRunRunsWhenAskedAgain(t *testing.T) {
	for _, op := range []string{"d", "answer"} {
		t.Run(op, func(t *testing.T) {
			rw := newRelayWorld(t)
			memo := newRelayMemo()
			c := &countingRun{base: rw.run.run, write: func(ctx context.Context, n int) ([]byte, int, bool) {
				if n == 1 {
					return []byte("lead is not up"), 1, true
				}

				return nil, 0, false
			}}

			first := relayServe(context.Background(), rw.relayConf(), rw.writeOf(op, "do it", time.Minute), c.run, memo)
			if r := replyOf(t, first); r.OK || r.Unknown {
				t.Fatalf("first: %s", first.Out)
			}

			second := relayServe(context.Background(), rw.relayConf(), rw.writeOf(op, "do it", time.Minute), c.run, memo)
			if r := replyOf(t, second); !r.OK || c.runs() != 2 {
				t.Fatalf("asked again: %s, runs %d", second.Out, c.runs())
			}

			// Refused before it ran (its stdin does not read): forgotten as well.
			bad := rw.writeOf(op, "other", time.Minute)
			bad.Stdin, bad.Key = []byte("not json"), writeKey(op, rw.home.Crew, "a write that does not read")

			if r := replyOf(t, relayServe(context.Background(), rw.relayConf(), bad, c.run, memo)); r.OK || r.Unknown {
				t.Fatalf("a write that does not read: %+v", r)
			}

			if _, kept := memo.m[bad.Key]; kept || c.runs() != 2 {
				t.Fatalf("a write refused before it ran is kept (%v), runs %d", kept, c.runs())
			}
		})
	}
}

// What is not run at all: a write with no key (it could run twice), and a request whose expiry is further off than a hub
// gives (a clock moved since the line opened; kept that long it would hold the memory).
func TestAWriteWithNoKeyOrAFarExpiryIsNotRun(t *testing.T) {
	rw := newRelayWorld(t)
	c := &countingRun{base: rw.run.run}

	for _, op := range []string{"d", "answer"} {
		req := rw.writeOf(op, "do it", time.Minute)
		req.Key = ""

		if rep := relayServe(context.Background(), rw.relayConf(), req, c.run, newRelayMemo()); rep.Err == "" || c.runs() != 0 {
			t.Fatalf("%s with no key: %+v, runs %d", op, rep, c.runs())
		}

		if rep := relayServe(context.Background(), rw.relayConf(), rw.writeOf(op, "do it", time.Minute), c.run, nil); rep.Err == "" || c.runs() != 0 {
			t.Fatalf("%s with no memory: %+v, runs %d", op, rep, c.runs())
		}

		far := rw.writeOf(op, "do it", relayUntilMax+time.Minute)
		if rep := relayServe(context.Background(), rw.relayConf(), far, c.run, newRelayMemo()); !strings.Contains(rep.Err, "часы разошлись") || c.runs() != 0 {
			t.Fatalf("%s expiring far off: %+v, runs %d", op, rep, c.runs())
		}
	}

	// Keys: the same words of another op, or to another crew, are another write.
	if writeKey("d", "/a/crew.yaml", "x") == writeKey("d", "/b/crew.yaml", "x") || writeKey("d", "/a/crew.yaml", "x") == writeKey("answer", "/a/crew.yaml", "x") ||
		writeKey("d", "/a/crew.yaml", "x y") == writeKey("d", "/a/crew.yaml", "x", "y") {
		t.Fatal("two writes share a key")
	}
}

// Under pressure: the very same request read again (same id, key, expiry and stdin) while it can still run is never run
// a second time, however many other writes came since; with the memory full of writes still kept, a new write is
// refused unrun and nothing kept is forgotten to make room.
func TestAFullRelayMemoryForgetsNoRequestThatCanStillCome(t *testing.T) {
	for _, outcome := range []string{"done", "unknown"} {
		t.Run(outcome, func(t *testing.T) {
			rw := newRelayWorld(t)
			memo := newRelayMemo()
			c := &countingRun{base: rw.run.run}

			req := rw.writeOf("d", "do it", time.Minute)
			if r := replyOf(t, relayServe(context.Background(), rw.relayConf(), req, c.run, memo)); !r.OK {
				t.Fatalf("first: %+v", r)
			}

			kept := relayReply{Out: []byte(`{"ok":true,"said":"delivered"}`)}
			if outcome == "unknown" {
				kept = relayReply{Out: []byte(`{"ok":false,"unknown":true,"said":"timed out"}`)}
			}

			for i := range relayMemoMax - 1 {
				k := fmt.Sprint("other", i)

				e, first := memo.claim(k, time.Now().Add(time.Minute))
				if e == nil || !first {
					t.Fatalf("key %d refused with room left", i)
				}

				memo.settle(k, e, kept, true)
			}

			// The oldest, read again whole.
			if r := replyOf(t, relayServe(context.Background(), rw.relayConf(), req, c.run, memo)); !r.OK || c.runs() != 1 {
				t.Fatalf("the oldest request read again: %+v, runs %d", r, c.runs())
			}

			// A new write: refused unrun, nothing forgotten.
			rep := relayServe(context.Background(), rw.relayConf(), rw.writeOf("answer", "", time.Minute), c.run, memo)
			if !strings.Contains(rep.Err, "занято") || c.runs() != 1 || len(memo.m) != relayMemoMax {
				t.Fatalf("a new write with the memory full: %+v, runs %d, kept %d", rep, c.runs(), len(memo.m))
			}

			// Through the hub it is said not sent, and so safe to send again.
			var r remoteReply
			if json.Unmarshal(rep.Out, &r) == nil && (r.OK || r.Unknown) {
				t.Fatalf("a refusal reads as a write's reply: %s", rep.Out)
			}
		})
	}
}

// How long a key is kept: while it runs, however long; then until relayMemoKeep after its run and relayMemoSkew after
// the last expiry of a request under it, the later of the two; then it goes, oldest first, and room is made only so.
func TestTheRelayMemoryKeepsAKeyUntilNoRequestOfItCanCome(t *testing.T) {
	m := newRelayMemo()
	start := time.Now()
	now := start
	m.now = func() time.Time { return now }

	// A run that has not ended is kept past every end.
	running, _ := m.claim("running", now.Add(time.Second))

	// Its run ended at start; a request under it again, later, carries a later expiry: the key lives to that one's end.
	late, _ := m.claim("late", now.Add(time.Minute))
	m.settle("late", late, relayReply{Out: []byte(`{"ok":true}`)}, true)

	now = start.Add(relayMemoKeep - time.Minute)
	if e, first := m.claim("late", now.Add(relayUntilMax)); e != late || first {
		t.Fatal("a key run again inside its window")
	}

	early, _ := m.claim("early", now.Add(time.Second))
	m.settle("early", early, relayReply{Out: []byte(`{"ok":false,"unknown":true}`)}, true)

	// Past relayMemoKeep of late's run: kept still, its last request can come until its expiry and the skew after it.
	now = start.Add(relayMemoKeep + time.Second)
	if e, first := m.claim("late", start); e != late || first {
		t.Fatal("a key forgotten while a request under it can still come")
	}

	lastEnd := start.Add(relayMemoKeep - time.Minute).Add(relayUntilMax + relayMemoSkew)

	now = lastEnd.Add(-time.Second)
	if e, first := m.claim("late", start); e != late || first {
		t.Fatal("a key forgotten inside the skew after its last expiry")
	}

	// The two ends of a key: late's last expiry less than relayMemoKeep after early's run, early is kept longer.
	earlyEnd := start.Add(relayMemoKeep - time.Minute).Add(relayMemoKeep)
	if !earlyEnd.After(lastEnd) {
		t.Fatalf("test setup: %s %s", earlyEnd, lastEnd)
	}

	now = lastEnd.Add(time.Second)
	if _, first := m.claim("new", now.Add(time.Second)); !first {
		t.Fatal("room refused")
	}

	if _, kept := m.m["late"]; kept {
		t.Fatal("a key kept past both its ends")
	}

	if _, kept := m.m["early"]; !kept {
		t.Fatal("a key forgotten before its window")
	}

	now = earlyEnd.Add(time.Hour)
	if _, first := m.claim("newer", now.Add(time.Second)); !first {
		t.Fatal("room refused")
	}

	if _, kept := m.m["early"]; kept {
		t.Fatal("a key of unknown outcome kept past its window")
	}

	if e, first := m.claim("running", now); e != running || first {
		t.Fatal("a run that has not ended was forgotten")
	}

	// Full of keys still kept, one of them still running: a new key is refused; once their ends pass, it is taken.
	for i := len(m.m); i < relayMemoMax; i++ {
		k := fmt.Sprint(i)
		e, _ := m.claim(k, now.Add(time.Minute))
		m.settle(k, e, relayReply{Out: []byte(`{"ok":true}`)}, true)
	}

	if e, _ := m.claim("one more", now.Add(time.Minute)); e != nil {
		t.Fatal("a full memory took a new key")
	}

	now = now.Add(relayMemoKeep + time.Second)
	if e, first := m.claim("one more", now.Add(time.Minute)); e == nil || !first {
		t.Fatal("a memory whose keys all ended refuses a new one")
	}

	if e, first := m.claim("running", now); e != running || first {
		t.Fatal("a run that has not ended was forgotten to make room")
	}
}

// Through the hub: a /d whose run there outlived the wait is said unknown; sent again, it is said unknown again and not
// delivered twice.
func TestAnUnknownDAskedAgainThroughTheHubIsNotDeliveredTwice(t *testing.T) {
	rw := newRelayWorld(t)
	memo := newRelayMemo()
	c := &countingRun{base: rw.run.run, write: func(ctx context.Context, n int) ([]byte, int, bool) {
		if n == 1 {
			<-ctx.Done()

			return nil, -1, true
		}

		return nil, 0, false
	}}

	conn := rw.rawConnect(helloNow())
	rw.waitFor(func() bool { return rw.s.relay.connected("notebook") })

	go func() {
		for {
			var req relayReq

			if !conn.sc.Scan() || json.Unmarshal(conn.sc.Bytes(), &req) != nil {
				return
			}

			go func() {
				b, _ := json.Marshal(relayServe(context.Background(), rw.relayConf(), req, c.run, memo))
				_, _ = conn.c.Write(append(b, '\n'))
			}()
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	if said := rw.s.d(ctx, "home do it"); !strings.Contains(said, "не знаю, дошло ли") {
		t.Fatalf("first: %s", said)
	}

	if said := rw.s.d(context.Background(), "home do it"); !strings.Contains(said, "не знаю, дошло ли") || !strings.Contains(said, "второй раз не выполнена") || c.runs() != 1 {
		t.Fatalf("again: %s, runs %d", said, c.runs())
	}
}

// A program that ended, and whose output a child it left behind still held (the wait for it ran out), ran: its exit is
// what came of it, never "did not start". A program that is not there did not start.
func TestARunWhoseOutputOutlivedItRan(t *testing.T) {
	if testing.Short() {
		t.Skip("waits out the runner's WaitDelay")
	}

	out, code, err := execRunner(t.Context(), []string{"/bin/sh", "-c", "echo did it; (sleep 8) & exit 0"}, nil, nil)
	if err != nil || code != 0 || !strings.Contains(string(out), "did it") {
		t.Fatalf("%q %d %v", out, code, err)
	}

	if _, code, err := execRunner(t.Context(), []string{"/nonexistent/zmina"}, nil, nil); err == nil || code != -1 {
		t.Fatalf("a program that is not there: %d %v", code, err)
	}
}
