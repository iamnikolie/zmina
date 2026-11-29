package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The relay: crews on a machine the hub cannot reach by itself (a laptop behind NAT, or asleep). That machine keeps a
// line open to the hub instead: `zmina-telegram relay` there runs `ssh <hub's machine> zmina-telegram relay-pipe`, which
// joins the ssh session to the hub's socket (<state>/relay.sock), and says which node it is. The hub then asks it the
// same ops it would run over ssh (fetch, ack, answer, todo, status, d), one JSON line a request, one a reply; the far
// side runs each as remoteMain, for the crew files its own config lists and nothing else, and checks an answer's argv
// there again. What comes back goes through the same checks as what comes over ssh. A machine that sleeps is simply not
// connected: its crews wait, the others go on.

// relayLineMax is the longest line of the relay's talk: a fetch is about 1 MiB of spool, base64 twice.
const relayLineMax = 8 << 20

// relayOps are the ops the relay carries: those of remoteMain.
var relayOps = []string{"fetch", "ack", "answer", "todo", "status", "d"}

var nodeRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// relayV is the relay's line as this build speaks it; the hub takes no other. 2: the hello carries the relay's clock and
// a request its expiry and key.
const relayV = 2

// relayHello is the first line a relayed machine sends: which node it is, and its clock (Unix milliseconds), by which the
// hub gives each request an expiry in that machine's own time.
type relayHello struct {
	Hello string `json:"hello"`
	V     int    `json:"v"`
	Now   int64  `json:"now"`
}

// relayReq is one op the hub asks of a relayed machine. Until is when the hub stops waiting for it, in Unix milliseconds
// of the relayed machine's clock: a request read after it is not run (a laptop that slept with it in its socket). Key
// names a write by what it does (the same answer to the same question, the same line to the same crew): the relay keeps
// what came of a write it ran under a key, done or of unknown outcome, while a request with that key could still come
// (relayMemo), and such a request is given the same reply, not run twice. A write comes with a key or is not run.
type relayReq struct {
	ID    uint64   `json:"id"`
	Crew  string   `json:"crew"`
	Name  string   `json:"name"`
	Op    string   `json:"op"`
	Args  []string `json:"args"`
	Stdin []byte   `json:"stdin"`
	Until int64    `json:"until"`
	Key   string   `json:"key,omitempty"`
}

// relayReply is what came of it: what remoteMain printed and its exit code, or Err when it could not be run there.
type relayReply struct {
	ID   uint64 `json:"id"`
	Code int    `json:"code"`
	Out  []byte `json:"out"`
	Err  string `json:"err,omitempty"`
}

// errNotConnected is a node whose machine has no line open to the hub now: nothing was sent.
type errNotConnected struct{ node string }

func (e errNotConnected) Error() string {
	return "нет связи с " + e.node + " (relay не подключён)"
}

// errUncertain is a request that may have reached the far side, of which no word came back: the hub stopped waiting, or
// the line broke after it was written. What it asked may have been done there, or may not; it is never said not sent.
type errUncertain struct{ why string }

func (e errUncertain) Error() string { return e.why }

// isUncertain says whether err is a request whose outcome is not known.
func isUncertain(err error) bool {
	var u errUncertain

	return errors.As(err, &u)
}

// relayHub is the hub's side: the nodes its config names, and the line each has open now.
type relayHub struct {
	logf    func(format string, args ...any)
	mu      sync.Mutex
	allowed map[string]bool
	conns   map[string]*relayConn
	next    uint64
}

// relayConn is one machine's open line.
type relayConn struct {
	node    string
	c       net.Conn
	wmu     sync.Mutex
	mu      sync.Mutex
	waiting map[uint64]chan relayReply
	done    chan struct{}
	// skew is the relayed machine's clock less the hub's, as its hello said it.
	skew time.Duration
}

func newRelayHub(nodes []string, logf func(string, ...any)) *relayHub {
	r := &relayHub{logf: logf, allowed: map[string]bool{}, conns: map[string]*relayConn{}}
	for _, n := range nodes {
		r.allowed[n] = true
	}

	return r
}

// relayNodes are the nodes the crews of h are relayed from.
func (h *hub) relayNodes() []string {
	var out []string

	for _, l := range h.order {
		if n := h.crews[l].Relay; n != "" && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}

	return out
}

func (h *hub) relaySock() string { return filepath.Join(h.State, "relay.sock") }

// listen opens the socket at path, for the hub's user alone, and takes the lines that come to it until ctx ends. A socket
// file left by a hub that stopped is taken over; one another process listens on is not.
func (r *relayHub) listen(ctx context.Context, path string) error {
	if len(path) > 100 {
		return fmt.Errorf("relay: %s: a socket path this long does not fit (100 bytes at most): a shorter state", path)
	}

	if c, err := net.Dial("unix", path); err == nil {
		_ = c.Close()

		return fmt.Errorf("relay: something listens on %s already", path)
	}

	if err := os.Remove(path); err != nil && !missing(err) {
		return fmt.Errorf("relay: %w", err)
	}

	old := syscall.Umask(0o177)
	ln, err := net.Listen("unix", path)
	syscall.Umask(old)

	if err != nil {
		return fmt.Errorf("relay: %w", err)
	}

	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()

		return fmt.Errorf("relay: %w", err)
	}

	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				if ctx.Err() == nil {
					r.logf("relay: accept: %v", err)
				}

				return
			}

			go r.serveConn(ctx, c)
		}
	}()

	return nil
}

// serveConn reads one machine's line: its hello, then the replies to what was asked of it.
func (r *relayHub) serveConn(ctx context.Context, c net.Conn) {
	defer func() { _ = c.Close() }()

	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 64<<10), relayLineMax)

	// The hello: a login may print lines first (a motd through relay-pipe does not, but a shell may); the first line that
	// reads as a hello is it, within half a minute.
	_ = c.SetReadDeadline(time.Now().Add(30 * time.Second))

	var (
		node string
		skew time.Duration
	)

	for node == "" {
		if !sc.Scan() {
			return
		}

		var h relayHello
		if json.Unmarshal(sc.Bytes(), &h) != nil || h.Hello == "" {
			continue
		}

		if !r.allowed[h.Hello] {
			r.logf("relay: a hello from node %q, which no crew of the config is relayed from: closed", cutRunes(h.Hello, 40))

			return
		}

		if h.V != relayV || h.Now <= 0 {
			r.logf("relay: %s speaks v%d, not v%d: closed; update zmina-telegram there", h.Hello, h.V, relayV)

			return
		}

		// The hello took some time to come: the skew is the smaller for it, so an expiry is, if anything, early.
		node, skew = h.Hello, time.Until(time.UnixMilli(h.Now))
	}

	_ = c.SetReadDeadline(time.Time{})

	rc := &relayConn{node: node, c: c, waiting: map[uint64]chan relayReply{}, done: make(chan struct{}), skew: skew}

	r.mu.Lock()
	old := r.conns[node]
	r.conns[node] = rc
	r.mu.Unlock()

	if old != nil {
		_ = old.c.Close() // a newer line of the same machine: the older one is gone
	}

	r.logf("relay: %s connected", node)

	defer func() {
		r.mu.Lock()
		if r.conns[node] == rc {
			delete(r.conns, node)
		}
		r.mu.Unlock()

		close(rc.done)
		r.logf("relay: %s gone", node)
	}()

	for sc.Scan() {
		var rep relayReply
		if json.Unmarshal(sc.Bytes(), &rep) != nil {
			continue
		}

		rc.mu.Lock()
		ch := rc.waiting[rep.ID]
		delete(rc.waiting, rep.ID)
		rc.mu.Unlock()

		if ch != nil {
			ch <- rep
		}
	}

	if err := sc.Err(); err != nil && ctx.Err() == nil {
		r.logf("relay: %s: %v", node, err)
	}
}

// connected says whether node has a line open now.
func (r *relayHub) connected(node string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.conns[node] != nil
}

// relayWait is how long the hub waits for a reply to a request whose caller set no deadline.
const relayWait = 90 * time.Second

// call asks node one op and waits for its reply: what remoteMain printed there and its exit code. The request expires
// there when ctx's deadline passes here (relayWait when ctx has none). err is errNotConnected or another error when the
// request was not sent, or was refused there unrun; errUncertain when it may have been run and no reply came.
func (r *relayHub) call(ctx context.Context, node string, req relayReq) ([]byte, int, error) {
	r.mu.Lock()
	rc := r.conns[node]
	r.next++
	req.ID = r.next
	r.mu.Unlock()

	if rc == nil {
		return nil, -1, errNotConnected{node}
	}

	dl, ok := ctx.Deadline()
	if !ok {
		var cancel context.CancelFunc

		dl = time.Now().Add(relayWait)
		ctx, cancel = context.WithDeadline(ctx, dl)

		defer cancel()
	}

	if req.Until == 0 {
		req.Until = dl.Add(rc.skew).UnixMilli()
	}

	line, err := json.Marshal(req)
	if err != nil {
		return nil, -1, err
	}

	ch := make(chan relayReply, 1)

	rc.mu.Lock()
	rc.waiting[req.ID] = ch
	rc.mu.Unlock()

	defer func() {
		rc.mu.Lock()
		delete(rc.waiting, req.ID)
		rc.mu.Unlock()
	}()

	rc.wmu.Lock()
	_ = rc.c.SetWriteDeadline(earliest(dl, time.Now().Add(20*time.Second)))
	n, err := rc.c.Write(append(line, '\n'))
	rc.wmu.Unlock()

	if err != nil {
		_ = rc.c.Close() // a line cut in the middle must not be the start of the next one

		if n == 0 {
			return nil, -1, fmt.Errorf("relay %s: не отправлено: %w", node, err)
		}

		return nil, -1, errUncertain{fmt.Sprintf("связь с %s оборвалась, пока запрос уходил", node)}
	}

	select {
	case rep := <-ch:
		if rep.Err != "" {
			return rep.Out, -1, errors.New(rep.Err) // refused there, unrun
		}

		return rep.Out, rep.Code, nil
	case <-rc.done:
		return nil, -1, errUncertain{fmt.Sprintf("связь с %s оборвалась до ответа", node)}
	case <-ctx.Done():
		return nil, -1, errUncertain{fmt.Sprintf("%s не ответил вовремя", node)}
	}
}

// earliest is the earlier of two times.
func earliest(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}

	return a
}

// skew is node's clock less the hub's, while it is connected.
func (r *relayHub) skew(node string) (time.Duration, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	rc := r.conns[node]
	if rc == nil {
		return 0, false
	}

	return rc.skew, true
}

// relayPipe is `zmina-telegram relay-pipe`: what a relayed machine's ssh session runs on the hub's machine. It joins its
// stdin and stdout to the hub's socket, nothing else, until either side ends.
func relayPipe(sock string, stdin io.Reader, stdout io.Writer) error {
	c, err := net.Dial("unix", sock)
	if err != nil {
		return fmt.Errorf("relay-pipe: the hub does not listen on %s: %w", sock, err)
	}

	defer func() { _ = c.Close() }()

	up := make(chan struct{})

	go func() {
		_, _ = io.Copy(c, stdin)

		if uc, ok := c.(*net.UnixConn); ok {
			_ = uc.CloseWrite()
		}

		close(up)
	}()

	_, err = io.Copy(stdout, c)

	return err
}

// RelayConfig is the config of a relayed machine's side (relay.json), written by the owner. Every key is checked; an
// unknown key is refused.
type RelayConfig struct {
	// Node is the name the hub's config gives this machine (a crew's "relay").
	Node string `json:"node"`
	// SSH is the argv that reaches the hub's machine and runs relay-pipe there: ssh's options, the host, the program.
	SSH []string `json:"ssh"`
	// Name is the plugin's name in the crew files (default telegram).
	Name string `json:"name,omitempty"`
	// Crews are the crew files of this machine the hub may ask of: these and no other.
	Crews []string `json:"crews"`
}

func defaultRelayConfig() string {
	if d, err := os.UserConfigDir(); err == nil {
		return filepath.Join(d, "zmina-telegram", "relay.json")
	}

	return "relay.json"
}

// readRelayConfig reads and checks relay.json.
func readRelayConfig(path string) (RelayConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return RelayConfig{}, err
	}

	var c RelayConfig

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()

	if err := dec.Decode(&c); err != nil {
		return RelayConfig{}, fmt.Errorf("%s: %w", path, err)
	}

	if err := c.check(); err != nil {
		return RelayConfig{}, fmt.Errorf("%s: %w", path, err)
	}

	return c, nil
}

func (c *RelayConfig) check() error {
	if !nodeRe.MatchString(c.Node) {
		return fmt.Errorf("node %q: a plain word (lower case, digits, dash)", c.Node)
	}

	if len(c.SSH) == 0 {
		return errors.New("ssh: the argv that reaches the hub's machine and runs zmina-telegram relay-pipe there")
	}

	for _, w := range c.SSH {
		if w == "" {
			return errors.New("ssh: an empty word")
		}
	}

	if c.Name == "" {
		c.Name = "telegram"
	}

	if !nameRe.MatchString(c.Name) {
		return fmt.Errorf("name %q: a plain word, as the crew file's plugin is named", c.Name)
	}

	if len(c.Crews) == 0 {
		return errors.New("crews: at least one crew file")
	}

	for _, f := range c.Crews {
		if !filepath.IsAbs(f) || filepath.Clean(f) != f {
			return fmt.Errorf("crews: %q: a clean absolute path", f)
		}
	}

	return nil
}

// relayCallMax is how many of the hub's asks a relayed machine runs at once; more wait.
const relayCallMax = 8

// relaySession serves the hub over one open line, until it ends: hello, then each request run as remoteMain for a crew of
// c, its reply written back. run is what remoteMain runs.
func relaySession(ctx context.Context, c RelayConfig, in io.Reader, out io.Writer, run runner, memo *relayMemo) error {
	var wmu sync.Mutex

	write := func(v any) error {
		line, err := json.Marshal(v)
		if err != nil {
			return err
		}

		wmu.Lock()
		defer wmu.Unlock()

		_, err = out.Write(append(line, '\n'))

		return err
	}

	if err := write(relayHello{Hello: c.Node, V: relayV, Now: time.Now().UnixMilli()}); err != nil {
		return err
	}

	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64<<10), relayLineMax)

	slots := make(chan struct{}, relayCallMax)

	var wg sync.WaitGroup
	defer wg.Wait()

	for sc.Scan() {
		var req relayReq
		if json.Unmarshal(sc.Bytes(), &req) != nil || req.ID == 0 {
			continue // not a request: whatever a login printed
		}

		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		}

		wg.Go(func() {
			defer func() { <-slots }()

			_ = write(relayServe(ctx, c, req, run, memo))
		})
	}

	return sc.Err()
}

// relayServe runs one request: only an op of remoteMain, only for a crew file c lists, only under c's plugin name, and
// only before it expires (a request the hub gave up on is refused here unrun, whenever it is read). A write (answer, d)
// runs only under a key memo takes: one memo knows is not run again (the reply of its run is given, or, while it runs,
// waited for until the request expires, and then said unknown), and one memo has no room for is refused unrun.
func relayServe(ctx context.Context, c RelayConfig, req relayReq, run runner, memo *relayMemo) relayReply {
	refuse := func(why string) relayReply { return relayReply{ID: req.ID, Code: -1, Err: why} }
	write := slices.Contains(relayWrites, req.Op)

	switch {
	case !slices.Contains(c.Crews, req.Crew):
		return refuse("this crew is not relayed here")
	case !slices.Contains(relayOps, req.Op):
		return refuse("this op is not relayed")
	case req.Name != c.Name:
		return refuse("this plugin's name is not the one relayed here")
	case req.Until <= 0:
		return refuse("a request with no expiry is not run")
	case write && (req.Key == "" || memo == nil):
		return refuse("a write with no key, or with no memory of writes here, is not run: it could run twice")
	}

	until := time.UnixMilli(req.Until)
	if !time.Now().Before(until) {
		return refuse(fmt.Sprintf("просрочено на %s: хаб уже не ждал ответа, не выполнено", time.Since(until).Round(time.Second)))
	}

	// The hub asks for 90 seconds at most, in this machine's time: an expiry much further off is a clock that moved since
	// the line opened, and a write kept that long would hold the memory. Not run; the next line's hello mends it.
	if time.Until(until) > relayUntilMax {
		return refuse("срок запроса дальше, чем хаб даёт: часы разошлись с тех пор, как связь открылась; не выполнено")
	}

	var e *memoEntry

	if write {
		var first bool

		e, first = memo.claim(req.Key, until)

		switch {
		case e == nil:
			return refuse("занято: память ретранслятора полна записей, которые ещё могут прийти снова; не выполнено, повтори позже")
		case !first:
			return e.again(ctx, req.ID, until)
		}
	}

	ctx, cancel := context.WithDeadline(ctx, earliest(until, time.Now().Add(90*time.Second)))
	defer cancel()

	var buf bytes.Buffer

	rep := relayReply{ID: req.ID, Code: 0}
	if err := remoteMain(ctx, req.Crew, c.Name, req.Op, req.Args, bytes.NewReader(req.Stdin), &buf, run); err != nil {
		buf.WriteString(err.Error())
		rep.Code = 1
	}

	rep.Out = buf.Bytes()

	if e != nil {
		memo.settle(req.Key, e, rep, mayHaveRun(rep))
	}

	return rep
}

// relayWrites are the ops that change something there and are not to be run twice: answer and d. (ack only removes
// spool files the hub took, by their names, which are not used again: run twice it removes nothing more.)
var relayWrites = []string{"answer", "d"}

// mayHaveRun says whether a write's reply leaves it possible that it took effect: done, unknown, or a reply that does not
// read as a write's. Only a write refused before it ran, or run and failed by zmina's own word, surely did not.
func mayHaveRun(rep relayReply) bool {
	var r remoteReply
	if json.Unmarshal(rep.Out, &r) != nil {
		return rep.Code == 0 // remoteMain's own error (exit 1) is a check before anything ran
	}

	return r.OK || r.Unknown
}

// Of what a relay remembers: relayMemoKeep is how long after a write ran its key is kept at least; relayMemoSkew how long
// past the expiry of the last request under that key (the relay's clock may be set back); relayUntilMax the furthest
// expiry a request may carry; relayMemoMax how many keys are kept at most.
const (
	relayMemoKeep = 10 * time.Minute
	relayMemoSkew = time.Minute
	relayUntilMax = 5 * time.Minute
	relayMemoMax  = 1024
)

// relayMemo is what a relay remembers of the writes it ran, by their keys, in memory alone: a request asked again
// (pressed again, sent again, or sent again after the line broke before its reply, or the very same request read
// again) gets the reply of the first run. Every write that may have taken effect is kept, its outcome known or not,
// until relayMemoKeep after it ran and relayMemoSkew after the last request under its key expired, whichever is later:
// no request that could still be run is forgotten. Only a write that surely did not run is forgotten at once, so it may
// be asked again and run. When every one of relayMemoMax keys is still kept, a new write is refused unrun: none is
// forgotten early to make room.
type relayMemo struct {
	mu  sync.Mutex
	now func() time.Time
	m   map[string]*memoEntry
}

// memoEntry is one key's run: done is closed when rep is known. until is the latest expiry of a request under the key.
type memoEntry struct {
	at    time.Time
	until time.Time
	done  chan struct{}
	rep   relayReply
}

func newRelayMemo() *relayMemo {
	return &relayMemo{now: time.Now, m: map[string]*memoEntry{}}
}

// kept says whether e is still to be kept at now: while it runs, and then until the later of its two ends.
func (e *memoEntry) kept(now time.Time) bool {
	select {
	case <-e.done:
	default:
		return true
	}

	end := e.at.Add(relayMemoKeep)
	if u := e.until.Add(relayMemoSkew); u.After(end) {
		end = u
	}

	return now.Before(end)
}

// claim takes key for a request that expires at until: its entry and true when the caller is to run it; the entry of the
// run kept under key and false when it is not; nil when the memory is full of entries still kept, and nothing is to run.
func (m *relayMemo) claim(key string, until time.Time) (*memoEntry, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.now()

	if e := m.m[key]; e != nil && e.kept(now) {
		if until.After(e.until) {
			e.until = until // this request too may be read again until it expires
		}

		return e, false
	}

	for k, e := range m.m {
		if !e.kept(now) {
			delete(m.m, k)
		}
	}

	if len(m.m) >= relayMemoMax {
		return nil, false
	}

	e := &memoEntry{at: now, until: until, done: make(chan struct{})}
	m.m[key] = e

	return e, true
}

// settle gives e its reply, for whoever waits on it, and forgets it at once when the write surely did not run.
func (m *relayMemo) settle(key string, e *memoEntry, rep relayReply, mayHaveRun bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	e.rep = rep
	close(e.done)

	if !mayHaveRun && m.m[key] == e {
		delete(m.m, key)
	}
}

// again is the reply to a request under a key that ran, or runs, already: the first run's, as the request id; while it
// still runs, waited for until this request expires (or the relay stops), and then said unknown, never not done.
func (e *memoEntry) again(ctx context.Context, id uint64, until time.Time) relayReply {
	t := time.NewTimer(time.Until(until))
	defer t.Stop()

	select {
	case <-e.done:
	case <-t.C:
		return writeReply(id, remoteReply{Unknown: true, Said: "та же запись ещё выполняется там: второй раз не запущена, чем кончится — неизвестно"})
	case <-ctx.Done():
		return writeReply(id, remoteReply{Unknown: true, Said: "ретранслятор останавливается, а та же запись ещё выполняется: второй раз не запущена"})
	}

	rep := e.rep
	rep.ID = id

	var r remoteReply
	if json.Unmarshal(rep.Out, &r) == nil && r.Unknown {
		r.Said = "уже была запрошена, чем кончилась — неизвестно; второй раз не выполнена: " + r.Said

		return writeReply(id, r)
	}

	return rep
}

// writeReply is a write's reply r as the relay gives it for request id.
func writeReply(id uint64, r remoteReply) relayReply {
	var b bytes.Buffer

	_ = reply(&b, r)

	return relayReply{ID: id, Out: b.Bytes()}
}

// relayMain is `zmina-telegram relay`: it keeps the line to the hub open, again and again, waiting longer while it
// does not hold (5 seconds, doubled up to a minute; 5 again after one that lasted a minute).
func relayMain(ctx context.Context, c RelayConfig, logf func(string, ...any)) error {
	wait := 5 * time.Second
	memo := newRelayMemo() // kept across the lines this process opens: a reply lost with a line is not a second run

	for ctx.Err() == nil {
		began := time.Now()
		err := relayOnce(ctx, c, memo)

		lasted := time.Since(began)
		logf("relay: the line to the hub ended after %s: %v", lasted.Round(time.Second), err)

		if lasted > time.Minute {
			wait = 5 * time.Second
		} else {
			wait = min(wait*2, time.Minute)
		}

		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}

	return nil
}

// relayOnce runs the ssh of c once and serves the hub over it.
func relayOnce(ctx context.Context, c RelayConfig, memo *relayMemo) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	cmd := exec.CommandContext(ctx, c.SSH[0], c.SSH[1:]...)

	var stderr bytes.Buffer

	cmd.Stderr = &stderr
	cmd.WaitDelay = 5 * time.Second

	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}

	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}

	if err := cmd.Start(); err != nil {
		return err
	}

	serr := relaySession(ctx, c, out, in, execRunner, memo)

	cancel()

	werr := cmd.Wait()

	if s := strings.TrimSpace(stderr.String()); s != "" {
		lines := strings.Split(s, "\n")

		return fmt.Errorf("%s", cutRunes(lines[len(lines)-1], 200))
	}

	return errors.Join(serr, werr)
}
