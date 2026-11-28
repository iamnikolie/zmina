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

// relayHello is the first line a relayed machine sends: which node it is.
type relayHello struct {
	Hello string `json:"hello"`
	V     int    `json:"v"`
}

// relayReq is one op the hub asks of a relayed machine.
type relayReq struct {
	ID    uint64   `json:"id"`
	Crew  string   `json:"crew"`
	Name  string   `json:"name"`
	Op    string   `json:"op"`
	Args  []string `json:"args"`
	Stdin []byte   `json:"stdin"`
}

// relayReply is what came of it: what remoteMain printed and its exit code, or Err when it could not be run there.
type relayReply struct {
	ID   uint64 `json:"id"`
	Code int    `json:"code"`
	Out  []byte `json:"out"`
	Err  string `json:"err,omitempty"`
}

// errNotConnected is a node whose machine has no line open to the hub now.
type errNotConnected struct{ node string }

func (e errNotConnected) Error() string {
	return "нет связи с " + e.node + " (relay не подключён)"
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

	var node string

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

		node = h.Hello
	}

	_ = c.SetReadDeadline(time.Time{})

	rc := &relayConn{node: node, c: c, waiting: map[uint64]chan relayReply{}, done: make(chan struct{})}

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

// call asks node one op and waits for its reply: what remoteMain printed there and its exit code.
func (r *relayHub) call(ctx context.Context, node string, req relayReq) ([]byte, int, error) {
	r.mu.Lock()
	rc := r.conns[node]
	r.next++
	req.ID = r.next
	r.mu.Unlock()

	if rc == nil {
		return nil, -1, errNotConnected{node}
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
	_ = rc.c.SetWriteDeadline(time.Now().Add(20 * time.Second))
	_, err = rc.c.Write(append(line, '\n'))
	rc.wmu.Unlock()

	if err != nil {
		_ = rc.c.Close()

		return nil, -1, fmt.Errorf("relay %s: %w", node, err)
	}

	select {
	case rep := <-ch:
		if rep.Err != "" {
			return rep.Out, -1, errors.New(rep.Err)
		}

		return rep.Out, rep.Code, nil
	case <-rc.done:
		return nil, -1, fmt.Errorf("связь с %s оборвалась до ответа", node)
	case <-ctx.Done():
		return nil, -1, fmt.Errorf("%s не ответил вовремя: %w", node, ctx.Err())
	}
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
func relaySession(ctx context.Context, c RelayConfig, in io.Reader, out io.Writer, run runner) error {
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

	if err := write(relayHello{Hello: c.Node, V: 1}); err != nil {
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

			_ = write(relayServe(ctx, c, req, run))
		})
	}

	return sc.Err()
}

// relayServe runs one request: only an op of remoteMain, only for a crew file c lists, only under c's plugin name.
func relayServe(ctx context.Context, c RelayConfig, req relayReq, run runner) relayReply {
	switch {
	case !slices.Contains(c.Crews, req.Crew):
		return relayReply{ID: req.ID, Code: -1, Err: "this crew is not relayed here"}
	case !slices.Contains(relayOps, req.Op):
		return relayReply{ID: req.ID, Code: -1, Err: "this op is not relayed"}
	case req.Name != c.Name:
		return relayReply{ID: req.ID, Code: -1, Err: "this plugin's name is not the one relayed here"}
	}

	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	var buf bytes.Buffer

	if err := remoteMain(ctx, req.Crew, c.Name, req.Op, req.Args, bytes.NewReader(req.Stdin), &buf, run); err != nil {
		buf.WriteString(err.Error())

		return relayReply{ID: req.ID, Code: 1, Out: buf.Bytes()}
	}

	return relayReply{ID: req.ID, Code: 0, Out: buf.Bytes()}
}

// relayMain is `zmina-telegram relay`: it keeps the line to the hub open, again and again, waiting longer while it
// does not hold (5 seconds, doubled up to a minute; 5 again after one that lasted a minute).
func relayMain(ctx context.Context, c RelayConfig, logf func(string, ...any)) error {
	wait := 5 * time.Second

	for ctx.Err() == nil {
		began := time.Now()
		err := relayOnce(ctx, c)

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
func relayOnce(ctx context.Context, c RelayConfig) error {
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

	serr := relaySession(ctx, c, out, in, execRunner)

	cancel()

	werr := cmd.Wait()

	if s := strings.TrimSpace(stderr.String()); s != "" {
		lines := strings.Split(s, "\n")

		return fmt.Errorf("%s", cutRunes(lines[len(lines)-1], 200))
	}

	return errors.Join(serr, werr)
}
