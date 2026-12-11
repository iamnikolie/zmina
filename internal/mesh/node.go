package mesh

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// Node is this ~/.zmina's member of the mesh: its directory, name, key, certificate and the owner's public key.
type Node struct {
	Dir   string
	Name  string
	Key   ed25519.PrivateKey
	Cert  Cert
	Owner ed25519.PublicKey
	// Health is how this node's crews stand, told in every hello; nil tells nothing.
	Health func() []CrewHealth
	// StrictRequests, set in node.json (zmina node strict on), refuses owner requests in the old form, the ones that
	// name no node: it is for once every node runs a zmina that sends the bound form.
	StrictRequests bool
	// Notice, when set, is told what the node should say to its owner (an event in the crews' logs): a kind and a
	// sentence. A caller of the node sets it; the mesh stays quiet without.
	Notice func(kind, detail string)
	// CrewLines, when set, takes the typed bodies (CrewBody) addressed to this node's crews; a typed body never reaches
	// Deliver. The node says crew_lines in its hellos only while it is set: a peer then hands it typed bodies, to take
	// or to carry on, and keeps them queued for a node that does not say it.
	CrewLines CrewDeliver
	// OrgLines, with CrewLines set, makes the node say org_lines (version 1) in its hellos: it takes typed bodies between
	// the crews of an organization, a line and its receipts, for itself and to carry on. A peer hands one only to a node
	// that says it, and keeps it queued with the reason for one that does not: never as a tell, nor under crew_lines alone.
	OrgLines bool
	// Orgs is the organizations this node holds the owner's declaration of, with their revs, told in every hello under org_v1;
	// nil tells none.
	Orgs func() []OrgRev
	// OrgHold, when set, says why a typed body between crews in this node's outbox waits there for now; "" lets it go.
	// It is asked on every hand, before the body goes to any peer or to a crew on this node (DeliverLocal): the command
	// layer holds a line this node wrote unless the organization and rev on the line itself can be read on here.
	OrgHold func(e Envelope) string
	// Answer, when set, are the services this node answers the live calls a peer it calls in to keeps for it (call/back): a node with
	// no address, which no peer can dial, sets it on its sync rounds so that a hop to it goes while it calls in. nil asks for none.
	Answer *TerminalServices
	// callEndWait, when set, replaces callEndWait (a test's).
	callEndWait time.Duration
}

// ErrNoNode is returned while this ~/.zmina has no node yet (`zmina node init`).
var ErrNoNode = errors.New("this machine is not a node yet: zmina node init")

// nodeFile is node.json: who this node is. The private key sits in node.key beside it, the owner's (on the owner's
// node only) in owner.key.
type nodeFile struct {
	Name  string            `json:"name"`
	Owner ed25519.PublicKey `json:"owner,omitempty"`
	Cert  *Cert             `json:"cert,omitempty"`
	// StrictRequests: refuse owner requests that name no node (see Node.StrictRequests).
	StrictRequests bool `json:"strict_requests,omitempty"`
}

// Request is what a new node hands the owner to sign: its name and public key.
type Request struct {
	Name string            `json:"name"`
	Key  ed25519.PublicKey `json:"key"`
}

// Grant is what the owner hands back: the certificate and the owner's public key.
type Grant struct {
	Cert  Cert              `json:"cert"`
	Owner ed25519.PublicKey `json:"owner"`
}

// Init makes this node's key under dir (once; a second call keeps the key and may rename an uncertified node) and
// returns the request for the owner to sign.
func Init(dir, name string) (Request, error) {
	if !ValidName(name) {
		return Request{}, fmt.Errorf("node name %q: use letters, digits, '.', '_' and '-'", name)
	}

	if err := fsx.MkdirAll(dir, 0o700); err != nil {
		return Request{}, err
	}

	key, err := readKey(filepath.Join(dir, "node.key"))
	if errors.Is(err, os.ErrNotExist) {
		if key, err = NewKey(); err == nil {
			err = writeKey(filepath.Join(dir, "node.key"), key)
		}
	}

	if err != nil {
		return Request{}, err
	}

	var nf nodeFile
	if err := readJSON(filepath.Join(dir, "node.json"), &nf); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Request{}, err
	}

	if nf.Cert != nil && nf.Name != name {
		return Request{}, fmt.Errorf("this node is %s already", nf.Name)
	}

	nf.Name = name
	if err := writeJSON(filepath.Join(dir, "node.json"), nf); err != nil {
		return Request{}, err
	}

	return Request{Name: name, Key: key.Public().(ed25519.PublicKey)}, nil
}

// MakeOwner gives the node under dir an owner key and certifies the node with it: the first node of a mesh.
func MakeOwner(dir string, now time.Time) error {
	path := filepath.Join(dir, "owner.key")
	if _, err := os.Stat(path); err == nil {
		return errors.New("this node holds the owner key already")
	}

	var nf nodeFile
	if err := readJSON(filepath.Join(dir, "node.json"), &nf); err != nil {
		return err
	}

	if nf.Cert != nil {
		return errors.New("this node is certified by another owner")
	}

	key, err := readKey(filepath.Join(dir, "node.key"))
	if err != nil {
		return err
	}

	owner, err := NewKey()
	if err != nil {
		return err
	}

	if err := writeKey(path, owner); err != nil {
		return err
	}

	g, err := grant(owner, Request{Name: nf.Name, Key: key.Public().(ed25519.PublicKey)}, now, DefaultCertLife)
	if err != nil {
		return err
	}

	return AcceptAt(dir, g, now)
}

// SignRequest certifies another node with the owner key under dir, for DefaultCertLife.
func SignRequest(dir string, r Request, now time.Time) (Grant, error) {
	return SignRequestFor(dir, r, now, DefaultCertLife)
}

// SignRequestFor is SignRequest for another lifetime: 0 certifies with no expiry, which every zmina reads (see SignFor).
func SignRequestFor(dir string, r Request, now time.Time, life time.Duration) (Grant, error) {
	owner, err := readKey(filepath.Join(dir, "owner.key"))
	if errors.Is(err, os.ErrNotExist) {
		return Grant{}, errors.New("this node does not hold the owner key")
	}

	if err != nil {
		return Grant{}, err
	}

	return grant(owner, r, now, life)
}

func grant(owner ed25519.PrivateKey, r Request, now time.Time, life time.Duration) (Grant, error) {
	if len(r.Key) != ed25519.PublicKeySize {
		return Grant{}, errors.New("request: bad key")
	}

	c, err := SignFor(owner, r.Name, r.Key, now, life)
	if err != nil {
		return Grant{}, err
	}

	return Grant{Cert: c, Owner: owner.Public().(ed25519.PublicKey)}, nil
}

// Renew, on the owner's node, certifies this node again for life (0: with no expiry) and keeps the certificate: the
// same key and name, a new date and expiry.
func Renew(dir string, now time.Time, life time.Duration) (Cert, error) {
	var nf nodeFile
	if err := readJSON(filepath.Join(dir, "node.json"), &nf); errors.Is(err, os.ErrNotExist) {
		return Cert{}, ErrNoNode
	} else if err != nil {
		return Cert{}, err
	}

	if nf.Cert == nil {
		return Cert{}, errors.New("this node has no certificate to renew")
	}

	g, err := SignRequestFor(dir, Request{Name: nf.Name, Key: nf.Cert.Key}, now, life)
	if err != nil {
		return Cert{}, err
	}

	return g.Cert, AcceptAt(dir, g, now)
}

// Accept stores the owner's grant for the node under dir: it must certify this node's own key and name, and count now.
func Accept(dir string, g Grant) error { return AcceptAt(dir, g, time.Now()) }

// AcceptAt is Accept with the clock in the caller's hand.
func AcceptAt(dir string, g Grant, now time.Time) error {
	key, err := readKey(filepath.Join(dir, "node.key"))
	if err != nil {
		return fmt.Errorf("no node key here: %w", err)
	}

	var nf nodeFile
	if err := readJSON(filepath.Join(dir, "node.json"), &nf); err != nil {
		return err
	}

	if err := g.Cert.Verify(g.Owner); err != nil {
		return err
	}

	if err := g.Cert.Expired(now); err != nil {
		return err
	}

	if !g.Cert.Key.Equal(key.Public()) || g.Cert.Name != nf.Name {
		return fmt.Errorf("the certificate is for %s, not this node (%s)", g.Cert.Name, nf.Name)
	}

	if nf.Owner != nil && !nf.Owner.Equal(g.Owner) {
		return errors.New("this node already has another owner")
	}

	nf.Owner, nf.Cert = g.Owner, &g.Cert

	return writeJSON(filepath.Join(dir, "node.json"), nf)
}

// Open reads the certified node under dir.
func Open(dir string) (*Node, error) {
	var nf nodeFile
	if err := readJSON(filepath.Join(dir, "node.json"), &nf); errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoNode
	} else if err != nil {
		return nil, err
	}

	if nf.Cert == nil {
		return nil, fmt.Errorf("node %s waits for the owner's certificate: zmina node sign on the owner's node, "+
			"then zmina node accept here", nf.Name)
	}

	key, err := readKey(filepath.Join(dir, "node.key"))
	if err != nil {
		return nil, err
	}

	return &Node{Dir: dir, Name: nf.Name, Key: key, Cert: *nf.Cert, Owner: nf.Owner, StrictRequests: nf.StrictRequests}, nil
}

// SetStrictRequests turns the refusal of owner requests that name no node on or off for the node under dir.
func SetStrictRequests(dir string, on bool) error {
	var nf nodeFile
	if err := readJSON(filepath.Join(dir, "node.json"), &nf); errors.Is(err, os.ErrNotExist) {
		return ErrNoNode
	} else if err != nil {
		return err
	}

	nf.StrictRequests = on

	return writeJSON(filepath.Join(dir, "node.json"), nf)
}

// NoticeDue says whether the notice called key may be made now, and counts it as made when so: once per every. The
// stamps are a file of the node, because each session is a process of its own.
func (n *Node) NoticeDue(key string, now time.Time, every time.Duration) bool {
	due := false

	_ = n.locked(func() error {
		m := map[string]time.Time{}
		if err := readJSON(n.path("noticed.json"), &m); err != nil && !errors.Is(err, os.ErrNotExist) {
			m = map[string]time.Time{}
		}

		if last, ok := m[key]; ok && now.Sub(last) < every && !now.Before(last) {
			return nil
		}

		for k, at := range m {
			if now.Sub(at) > 30*24*time.Hour {
				delete(m, k)
			}
		}

		m[key] = now
		due = writeJSON(n.path("noticed.json"), m) == nil

		return nil
	})

	return due
}

// IsOwner reports whether this node holds the owner key.
func (n *Node) IsOwner() bool {
	_, err := os.Stat(filepath.Join(n.Dir, "owner.key"))

	return err == nil
}

// Peer is one other node this node knows: from the owner's hand (`zmina node peer add`, `enroll`) or told by
// another node.
type Peer struct {
	Name   string `json:"name"`
	Cert   *Cert  `json:"cert,omitempty"`
	Addrs  []Addr `json:"addrs,omitempty"`
	Source string `json:"source,omitempty"` // hand, told, called
	// OK is the last time a session with it went through, Tried the last attempt, Err why that attempt failed.
	OK    time.Time `json:"ok,omitzero"`
	Tried time.Time `json:"tried,omitzero"`
	Err   string    `json:"err,omitempty"`
	// Through are the relays that told this node they reach it directly: who may carry an envelope or a tunnel for
	// it. Only a peer the owner marked Relay is ever added (or used).
	Through []string `json:"through,omitempty"`
	// Relay is the owner's word that this peer may carry for the nodes it says it reaches (`zmina node peer add
	// --relay`). Set by hand only: what a peer tells never sets it, so a certified node cannot draw another node's
	// envelopes or tunnels to itself by claiming it reaches that node.
	Relay bool `json:"relay,omitempty"`
	// Direct is what a node tells a peer: it reaches this one itself (only on the wire).
	Direct bool `json:"direct,omitempty"`
	// BodyMax is the longest body the peer said it takes in its last hello; 0 for an older zmina, or one not met.
	BodyMax   int  `json:"body_max,omitempty"`
	ReportsV1 bool `json:"reports_v1,omitempty"`
	ReportsV2 bool `json:"reports_v2,omitempty"`
	// TellReceipts: the peer authenticated tell_receipts in its last session with this node — it takes receipts
	// for the plain lines it sent, and sends them for the lines it took.
	TellReceipts bool `json:"tell_receipts,omitempty"`
	// TerminalV2: the peer authenticated terminal_v2 in its last session with this node — it takes owner requests
	// bound to the node they are for, and the owner's node sends them so.
	TerminalV2 bool `json:"terminal_v2,omitempty"`
	// CrewSync: the peer authenticated crew_sync in its last session with this node — it takes the owner's push of a
	// crew file (zmina crew push).
	CrewSync bool `json:"crew_sync,omitempty"`
	// CrewLines: the peer authenticated crew_lines in its last session with this node — it takes typed bodies between
	// roles (CrewBody), for itself and to carry on.
	// In a told entry (on the wire), it is the teller's word that this node said crew_lines to it in their last session.
	CrewLines bool `json:"crew_lines,omitempty"`
	// CrewLinesVia are the relays of Through that told, in their last session with this node, that this one said
	// crew_lines to them: who may carry a typed body on toward it. Kept like Through: only from a relay the owner named.
	CrewLinesVia []string `json:"crew_lines_via,omitempty"`
	// OrgLines: the peer authenticated org_lines in its last session with this node — it takes typed bodies between the
	// crews of an organization, for itself and to carry on. In a told entry, the teller's word that this node said it to it.
	OrgLines bool `json:"org_lines,omitempty"`
	// OrgLinesVia are the relays of Through that told this one said org_lines to them, as CrewLinesVia.
	OrgLinesVia []string `json:"org_lines_via,omitempty"`
	// Crews is how the peer's crews stood in its last session with this node, CrewsAt when that was; none from an
	// older zmina.
	Crews   []CrewHealth `json:"crews,omitempty"`
	CrewsAt time.Time    `json:"crews_at,omitzero"`
	// OrgV1: the peer authenticated org_v1 in its last session with this node — it takes the owner's push of an organization's
	// declaration (zmina org push), and Orgs are the declarations it said it holds then, with their revs (signed with the word).
	OrgV1 bool     `json:"org_v1,omitempty"`
	Orgs  []OrgRev `json:"orgs,omitempty"`
	// OrgSpace: the peer authenticated org_space in its last session with this node — it speaks the shared space of an
	// organization (a home serves it, a member node refreshes from it).
	OrgSpace bool `json:"org_space,omitempty"`
	// OrgDispatch: the peer authenticated org_dispatch in its last session with this node — it takes a crew's batch for its
	// dispatcher on the organization's home (KindDispatch). A home that does not is sent none: the crew's node there
	// dispatches for itself.
	OrgDispatch bool `json:"org_dispatch,omitempty"`
	// WorkAct: the peer authenticated work_act in its last session with this node — it takes the owner's write to a work of one
	// of its crews (zmina work done|drop|reopen <node>/<crew>/W-n).
	WorkAct bool `json:"work_act,omitempty"`
	// CallBack: the peer authenticated call_back in its last session with this node — its zmina asks, when it calls in, for the live
	// calls this node keeps for it, and answers them (callback.go).
	CallBack bool `json:"call_back,omitempty"`
}

// Takes is the longest body the peer takes: what it told, else what an older zmina takes.
func (p Peer) Takes() int {
	if p.BodyMax > 0 {
		return p.BodyMax
	}

	return OldBodyMax
}

// StoresLong reports a peer known to store a body too long to type whole (it told its cap): an older one types
// the first part only.
func (p Peer) StoresLong() bool { return p.BodyMax > 0 }

// direct reports whether this node reaches the peer itself: it has an address and the last try did not fail.
func (p Peer) direct() bool { return len(p.Addrs) > 0 && p.Err == "" }

// relays is who may carry for p: the peers of its Through that the owner marked Relay in book.
func (p Peer) relays(book []Peer) []string {
	var out []string
	for _, name := range p.Through {
		if isRelay(book, name) {
			out = append(out, name)
		}
	}

	return out
}

// isRelay reports whether book marks the peer called name as a relay.
func isRelay(book []Peer, name string) bool {
	return slices.ContainsFunc(book, func(b Peer) bool { return b.Name == name && b.Relay })
}

// Peers reads the address book.
func (n *Node) Peers() ([]Peer, error) {
	var ps []Peer
	if err := readJSON(n.path("peers.json"), &ps); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	return ps, nil
}

// UpdatePeers changes the address book under the node's lock.
func (n *Node) UpdatePeers(fn func(ps []Peer) []Peer) error {
	return n.locked(func() error {
		ps, err := n.Peers()
		if err != nil {
			return err
		}

		ps = fn(ps)
		sort.Slice(ps, func(i, j int) bool { return ps[i].Name < ps[j].Name })

		return writeJSON(n.path("peers.json"), ps)
	})
}

// Outbox lists the envelopes waiting to leave this node, oldest first.
func (n *Node) Outbox() ([]Envelope, error) {
	files, err := filepath.Glob(n.path("outbox", "*.json"))
	if err != nil {
		return nil, err
	}

	sort.Strings(files)

	var out []Envelope

	for _, f := range files {
		var e Envelope
		if err := readJSON(f, &e); err != nil {
			continue // half-written or removed meanwhile
		}

		out = append(out, e)
	}

	return out, nil
}

// Queue puts an envelope in the outbox.
func (n *Node) Queue(e Envelope) error {
	if err := fsx.MkdirAll(n.path("outbox"), 0o700); err != nil {
		return err
	}

	return writeJSON(n.outboxPath(e.ID), e)
}

// Unqueue removes envelopes from the outbox once another node holds them.
func (n *Node) Unqueue(ids []string) {
	for _, id := range ids {
		if ValidID(id) {
			_ = os.Remove(n.outboxPath(id))
			_ = n.setPendingError(id, "")
		}
	}
}

func (n *Node) outboxPath(id string) string { return n.path("outbox", id+".json") }

// ValidID reports whether id can name an outbox file.
func ValidID(id string) bool {
	return id != "" && !strings.ContainsAny(id, `/\`) && !strings.HasPrefix(id, ".")
}

// seenKeep is how long a delivered or carried envelope's id is remembered against a second copy.
const seenKeep = 30 * 24 * time.Hour

// seen and markSeen read and write seen.json, the ids already taken; callers hold the lock.
func (n *Node) seen() (map[string]time.Time, error) {
	m := map[string]time.Time{}
	if err := readJSON(n.path("seen.json"), &m); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	return m, nil
}

func (n *Node) markSeen(m map[string]time.Time, now time.Time) error {
	for id, at := range m {
		if now.Sub(at) > seenKeep {
			delete(m, id)
		}
	}

	return writeJSON(n.path("seen.json"), m)
}

func (n *Node) path(parts ...string) string {
	return filepath.Join(append([]string{n.Dir}, parts...)...)
}

// locked runs fn holding the node's lock (lock next to node.json), waiting for it up to a minute.
func (n *Node) locked(fn func() error) error {
	f, err := os.OpenFile(n.path("lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	deadline := time.Now().Add(time.Minute)

	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}

		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return err
		}

		if time.Now().After(deadline) {
			return fmt.Errorf("%s is held by another zmina", n.path("lock"))
		}

		time.Sleep(50 * time.Millisecond)
	}

	return fn()
}

// TrySync takes the sync lock without waiting: false when another zmina is syncing this node already. The returned
// func releases it.
func (n *Node) TrySync() (func(), bool) {
	f, err := os.OpenFile(n.path("sync.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false
	}

	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		_ = f.Close()

		return nil, false
	}

	return func() { _ = f.Close() }, true
}

// LastSync is when this node last ran a sync round (the mtime of its synced stamp).
func (n *Node) LastSync() time.Time {
	fi, err := os.Stat(n.path("synced"))
	if err != nil {
		return time.Time{}
	}

	return fi.ModTime()
}

// MarkSync records that a sync round ran now.
func (n *Node) MarkSync() { _ = os.WriteFile(n.path("synced"), nil, 0o600) }

func readKey(path string) (ed25519.PrivateKey, error) {
	var seed []byte
	if err := readJSON(path, &seed); err != nil {
		return nil, err
	}

	if len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("%s: not a key", path)
	}

	return ed25519.NewKeyFromSeed(seed), nil
}

func writeKey(path string, k ed25519.PrivateKey) error { return writeJSON(path, k.Seed()) }

func readJSON(path string, v any) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}

	return nil
}

// writeJSON replaces path whole (temp file, then rename), owner-only.
func writeJSON(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}

	return fsx.WriteFile(path, append(raw, '\n'), 0o600)
}

// OwnerSign signs msg with the owner's key, on the owner's node only: the key this node's owner certified it with. It is how
// the owner's word other than a certificate is signed (an organization's declaration).
func (n *Node) OwnerSign(msg []byte) ([]byte, error) {
	key, err := readKey(filepath.Join(n.Dir, "owner.key"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("this node does not hold the owner key (owner.key): sign from the owner's node")
	}

	if err != nil {
		return nil, err
	}

	if !key.Public().(ed25519.PublicKey).Equal(n.Owner) {
		return nil, errors.New("this node's owner.key is not its owner's")
	}

	return ed25519.Sign(key, msg), nil
}
