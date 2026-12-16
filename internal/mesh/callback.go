package mesh

import (
	"bytes"
	"cmp"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

// A call-back carries live calls to a node that has no address: a laptop that reaches a server by ssh on its own sync rounds, and that
// the server can never dial. Live calls (a hop's conversation and its take) need the other end online, and never wait in an outbox
// (route); so a node that has one for a node it cannot reach keeps it (its caller says so and waits), and the node, when it calls in
// for its sync, asks whether a live call waits for it (call/back, said only to a peer that said call_back in its hello). When one does,
// the stream of that session turns round for a while: the node that was called opens sessions to the caller on it, each a whole
// session of its own (hello, auth, ops, bye), which the caller answers with the services it answers any session with (Node.Answer).
// Each session on it is told apart by its number (call/open, call/data, call/close), so that one cut short never leaks into the next.
// When the waiting work is done, call/end both ways gives the stream back to the sync it came from. The destination still
// authenticates the caller end to end, as on any route: a call-back is only a way there.

const (
	opCallBack  = "call/back"
	opCallNone  = "call/none"
	opCallReady = "call/ready"
	opCallOpen  = "call/open"
	opCallData  = "call/data"
	opCallClose = "call/close"
	opCallEnd   = "call/end"
)

// callChunk is the most bytes of a session one call/data frame carries: far under a frame's cap once written as base64.
const callChunk = 1 << 20

// callsMax is the most sessions one call-back opens: the work waiting for a node is a handful of calls.
const callsMax = 64

// callBufMax is the most bytes a session of a call-back holds that it has not read: a request or an answer is at most a
// frame, so twice that is a peer that sends faster than the session reads, and the session ends.
const callBufMax = 2 * frameMax

// How long a call-back may run. The node that calls in asks for a time (call/back's Wait), within the session it holds: at
// least callBackMin, up to a few seconds before its held session ends, at most callBackMax, which is also the most the node
// called grants. What the work did not finish in it, the next call-in goes on with. callEndWait is how long the node called
// waits for the caller's call/end once the work is done: a caller that went (a laptop closed mid-way) is not waited for.
const (
	callBackMin = 20 * time.Second
	callBackMax = 60 * time.Second
)

// callEndWait is how long the node called waits for the caller's call/end once the work is done (Node.callEndWait in a test).
const callEndWait = 10 * time.Second

// errCallFull ends a session of a call-back whose peer sent more than it read.
var errCallFull = fmt.Errorf("a session of a call-back holds at most %d bytes it has not read", callBufMax)

// callBackBudget is the time a node that calls in at now, holding its session until until (zero: one round), asks for its call-back.
func callBackBudget(now, until time.Time) time.Duration {
	budget := callBackMin
	if left := until.Sub(now) - 5*time.Second; !until.IsZero() && left > budget {
		budget = left
	}

	return min(budget, callBackMax)
}

// callBackGrant is the time the node called gives the work for a call-back that asked for wait seconds.
func callBackGrant(wait int) time.Duration {
	if wait <= 0 {
		return callBackMin
	}

	return min(time.Duration(wait)*time.Second, callBackMax)
}

// ErrNoRoute marks a live call to a node this node has no way to: no address of its own, no relay. It is reached only while it calls
// in (a call-back).
var ErrNoRoute = errors.New("no address or relay")

func callBackCapabilityMessage(side string, nonce []byte) []byte {
	return []byte(fmt.Sprintf("zmina-call-back-v1\x00%s\x00%x", side, nonce))
}

func (n *Node) callBackSig(side string, nonce []byte) []byte {
	return ed25519.Sign(n.Key, callBackCapabilityMessage(side, nonce))
}

// Reaches reports whether a live call from this node to node may be tried now: over t when t is the call-back of that node, else at
// an address of its own or through a relay the owner named. A node this node's book does not know is tried (the route says why not).
// false means: only while it calls in.
func (n *Node) Reaches(t Transport, node string) bool {
	if cb, ok := t.(*callBack); ok && cb.node == node {
		return true
	}

	book, err := n.Peers()
	if err != nil {
		return true
	}

	for _, p := range book {
		if p.Name == node {
			return len(p.Addrs) > 0 || len(p.relays(book)) > 0
		}
	}

	return true
}

// CallsIn reports whether book's node is reached only while it calls in, and does: no address, no relay the owner named, and its
// zmina said call_back in its last session. What waits for such a node is not late until it has not called in for a while.
func CallsIn(book []Peer, node string) bool {
	for _, p := range book {
		if p.Name == node {
			return len(p.Addrs) == 0 && len(p.relays(book)) == 0 && p.CallBack
		}
	}

	return false
}

// callBack is the Transport the work waiting for a node runs with while that node calls in: it reaches that node over the stream of
// its call, and any other node as the transport it wraps does.
type callBack struct {
	next Transport
	node string
	mux  *callMux
}

func (t *callBack) Dial(ctx context.Context, a Addr) (io.ReadWriteCloser, error) {
	if t.next == nil {
		return nil, errors.New("this session reaches no other node")
	}

	return t.next.Dial(ctx, a)
}

// callMux is the side of a call-back that opens sessions: the node that was called, on the stream of the node that calls in.
type callMux struct {
	c *conn
	// wmu orders the frames written: every session's and the end.
	wmu  sync.Mutex
	mu   sync.Mutex
	next int
	subs map[int]*callPipe
	// failed is why the stream is gone, once it is.
	failed error
}

func (m *callMux) send(w wire) error {
	m.wmu.Lock()
	defer m.wmu.Unlock()

	return m.c.send(w)
}

// open is a new session on the stream, closed when ctx ends (as a command's stream ends with its context).
func (m *callMux) open(ctx context.Context) (io.ReadWriteCloser, error) {
	m.mu.Lock()

	switch {
	case m.failed != nil:
		m.mu.Unlock()

		return nil, fmt.Errorf("the call-back is gone: %w", m.failed)
	case m.next >= callsMax:
		m.mu.Unlock()

		return nil, fmt.Errorf("a call-back opens at most %d sessions", callsMax)
	}

	m.next++
	s := &callStream{m: m, id: m.next, in: newCallPipe()}
	m.subs[s.id] = s.in
	m.mu.Unlock()

	if err := m.send(wire{Op: opCallOpen, Call: s.id}); err != nil {
		return nil, err
	}

	stop := context.AfterFunc(ctx, func() { _ = s.Close() })

	s.mu.Lock()
	s.stop = stop
	s.mu.Unlock()

	return s, nil
}

// read routes incoming frames and publishes the terminal result to a buffered
// channel. On failure it cancels the work before closing individual streams so
// that a broken connection is distinguishable from a failed session.
func (m *callMux) read(stop func(), done chan<- error) {
	for {
		var w wire

		err := m.c.dec.Decode(&w)

		switch {
		case err != nil:
		case w.Op == opCallData:
			m.mu.Lock()
			if p := m.subs[w.Call]; p != nil {
				p.put(w.Data)
			}
			m.mu.Unlock()

			continue
		case w.Op == opCallClose:
			m.mu.Lock()
			if p := m.subs[w.Call]; p != nil {
				p.end(io.EOF)
				delete(m.subs, w.Call)
			}
			m.mu.Unlock()

			continue
		case w.Op == opCallEnd:
			m.fail(errors.New("the call-back ended"))
			done <- nil

			return
		default:
			err = fmt.Errorf("a call-back carries %q", Plain(w.Op))
		}

		// Publish the read error before waking work blocked on ctx.Done.
		// Otherwise the hub can mistake cancellation for normal completion
		// and try to send call/end to a peer that has stopped reading.
		done <- err
		stop()
		m.fail(err)

		return
	}
}

// fail ends every session still open with err.
func (m *callMux) fail(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.failed == nil {
		m.failed = err
	}

	for id, p := range m.subs {
		p.end(err)
		delete(m.subs, id)
	}
}

// callStream is one session the called node opened on the call-back.
type callStream struct {
	m    *callMux
	id   int
	in   *callPipe
	stop func() bool
	once sync.Once
	gone bool
	mu   sync.Mutex
}

func (s *callStream) Read(p []byte) (int, error) { return s.in.Read(p) }

func (s *callStream) Write(p []byte) (int, error) {
	s.mu.Lock()
	gone := s.gone
	s.mu.Unlock()

	if gone {
		return 0, io.ErrClosedPipe
	}

	return writeCalls(s.m.send, s.id, p)
}

func (s *callStream) Close() error {
	var err error

	s.once.Do(func() {
		s.mu.Lock()
		s.gone = true
		stop := s.stop
		s.mu.Unlock()

		if stop != nil {
			stop()
		}

		s.in.end(io.ErrClosedPipe)

		s.m.mu.Lock()
		_, open := s.m.subs[s.id]
		delete(s.m.subs, s.id)
		failed := s.m.failed
		s.m.mu.Unlock()

		// A session the other side closed, or a stream that is gone, is told nothing more.
		if open && failed == nil {
			err = s.m.send(wire{Op: opCallClose, Call: s.id})
		}
	})

	return err
}

// writeCalls writes p as call/data frames of session id, callChunk at most each. send encodes a frame before it returns, so p is
// not kept.
func writeCalls(send func(wire) error, id int, p []byte) (int, error) {
	for done := 0; done < len(p); {
		end := min(len(p), done+callChunk)

		if err := send(wire{Op: opCallData, Call: id, Data: p[done:end]}); err != nil {
			return done, err
		}

		done = end
	}

	return len(p), nil
}

// callPipe holds the bytes a session of a call-back was sent until it reads them: putting never waits, so the one reader of the
// stream is never held by a session that does not read.
type callPipe struct {
	mu   sync.Mutex
	cond *sync.Cond
	buf  bytes.Buffer
	err  error
}

func newCallPipe() *callPipe {
	p := &callPipe{}
	p.cond = sync.NewCond(&p.mu)

	return p
}

// put keeps b for the reader; a session that would hold more than callBufMax unread ends with errCallFull.
func (p *callPipe) put(b []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()

	switch {
	case p.err != nil:
	case p.buf.Len()+len(b) > callBufMax:
		p.buf.Reset()
		p.err = errCallFull
		p.cond.Broadcast()
	default:
		p.buf.Write(b)
		p.cond.Broadcast()
	}
}

// end says nothing more comes: what was put is still read, then err.
func (p *callPipe) end(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.err == nil {
		p.err = err
		p.cond.Broadcast()
	}
}

func (p *callPipe) Read(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	for p.buf.Len() == 0 && p.err == nil {
		p.cond.Wait()
	}

	if p.buf.Len() > 0 {
		return p.buf.Read(b)
	}

	return 0, p.err
}

// serveCallBack answers call/back on the session of the node that calls in: call/none when nothing waits for it, else call/ready, the
// work run over the stream (CallsFor) for the time the node asked for (wait, seconds; callBackGrant), then call/end, waiting
// callEndWait at most for the node's own call/end before the session goes on.
func (n *Node) serveCallBack(ctx context.Context, c *conn, s *TerminalServices, t Transport, wait int) error {
	var work func(context.Context, Transport)

	if s != nil && s.CallsFor != nil && c.peer.CallBack {
		work = s.CallsFor(c.peer.Name)
	}

	if work == nil {
		return c.send(wire{Op: opCallNone})
	}

	if err := c.send(wire{Op: opCallReady}); err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, callBackGrant(wait))
	defer cancel()

	m := &callMux{c: c, subs: map[int]*callPipe{}}
	done := make(chan error, 1)

	go m.read(cancel, done)

	work(ctx, &callBack{next: t, node: c.peer.Name, mux: m})

	// A call-back the caller broke off, or that carried what it may not, is over: nothing more is said on it.
	select {
	case err := <-done:
		if err == nil {
			err = fmt.Errorf("the call-back of %s ended before its work", c.peer.Name)
		}

		return err
	default:
	}

	ended := make(chan error, 1)

	go func() {
		if err := m.send(wire{Op: opCallEnd}); err != nil {
			ended <- err

			return
		}

		ended <- <-done
	}()

	endWait := cmp.Or(n.callEndWait, callEndWait)

	select {
	case err := <-ended:
		return err
	case <-time.After(endWait):
		return fmt.Errorf("the call-back of %s did not end within %s of its work: the session ends", c.peer.Name, endWait)
	}
}

// callBackIn asks the node this one called whether it has live calls for this one (call/back), for budget at most, and when it has,
// answers them on this stream until its call/end: each session it opens is served as any session is (Answer), from it alone. Then the session goes on.
func (n *Node) callBackIn(c *conn, deliver Deliver, now func() time.Time, budget time.Duration) error {
	if err := c.send(wire{Op: opCallBack, Wait: int(budget / time.Second)}); err != nil {
		return err
	}

	w, err := c.expectOneOf(opCallNone, opCallReady)
	if err != nil || w.Op == opCallNone {
		return err
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var (
		wmu  sync.Mutex
		wg   sync.WaitGroup
		subs = map[int]*callPipe{}
		last int
	)

	send := func(w wire) error {
		wmu.Lock()
		defer wmu.Unlock()

		return c.send(w)
	}

	// However it ends, no session of it is left running.
	defer func() {
		cancel()

		for _, p := range subs {
			p.end(io.EOF)
		}

		wg.Wait()
	}()

	for {
		var w wire
		if err := c.dec.Decode(&w); err != nil {
			return fmt.Errorf("on the call-back of %s: %w", c.peer.Name, err)
		}

		switch w.Op {
		case opCallOpen:
			if w.Call <= last || w.Call > callsMax {
				return fmt.Errorf("the call-back of %s opened session %d after %d", c.peer.Name, w.Call, last)
			}

			last = w.Call
			p := newCallPipe()
			subs[w.Call] = p

			wg.Add(1)

			go func(id int) {
				defer wg.Done()

				out := callWriter{send: send, id: id}
				_ = n.serve(ctx, struct {
					io.Reader
					io.Writer
				}{p, out}, deliver, now, n.Answer, nil, c.peer.Name)

				p.end(io.EOF)
				_ = send(wire{Op: opCallClose, Call: id})
			}(w.Call)
		case opCallData:
			if p := subs[w.Call]; p != nil {
				p.put(w.Data)
			}
		case opCallClose:
			if p := subs[w.Call]; p != nil {
				p.end(io.EOF)
				delete(subs, w.Call)
			}
		case opCallEnd:
			for id, p := range subs {
				p.end(io.EOF)
				delete(subs, id)
			}

			wg.Wait()

			return send(wire{Op: opCallEnd})
		default:
			return fmt.Errorf("the call-back of %s carries %q", c.peer.Name, Plain(w.Op))
		}
	}
}

// callWriter writes what a session answered on a call-back as its call/data frames.
type callWriter struct {
	send func(wire) error
	id   int
}

func (w callWriter) Write(p []byte) (int, error) { return writeCalls(w.send, w.id, p) }
