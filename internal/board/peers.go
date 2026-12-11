package board

import (
	"context"
	"encoding/json"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/iamnikolie/zmina/internal/mesh"
)

// The cockpit is one page for every crew of the mesh: this node's crews, read as they are, and every peer's,
// read over the mesh in the background and cached, so a peer that is slow or down never holds the page.
const (
	// uiPeerEvery is how often a peer's crews are read; uiPeerCostEvery its spend (a transcript scan on the peer).
	uiPeerEvery     = 20 * time.Second
	uiPeerCostEvery = 3 * time.Minute
	// PeerStale is how old a peer's last good read may be before the page marks its crews stale.
	PeerStale = 2 * time.Minute
	// uiPeerTimeout bounds one read of a peer's crews; PeerCostTimeout one read of its spend.
	uiPeerTimeout   = 45 * time.Second
	PeerCostTimeout = 2 * time.Minute
	// Dormant is how long a crew's ticker may be silent before the page marks the crew silent.
	Dormant = time.Hour
)

// NotHereYet is what a call to start, stop or restart a session of another node's crew answers, and a peer's role offers as
// the reason it cannot be started from this page.
const NotHereYet = "not on this machine yet"

// uiPeerState is what the cache holds of one peer.
type uiPeerState struct {
	snap    *Snapshot
	cost    *Cost
	read    time.Time // last good read of its crews
	costAt  time.Time // last good read of its spend
	tried   time.Time
	triedC  time.Time
	err     string
	busy    bool
	busyC   bool
	session time.Time // the mesh's last good session with it (peers.json)
}

// PeerCache reads the peers in the background. Peers lists them (self is this node's name); Fetch reads one
// peer's crews (kind "") or spend (kind "cost") as that node's JSON.
type PeerCache struct {
	mu    sync.Mutex
	state map[string]*uiPeerState
	self  string
	why   string // why no peer is read (no mesh, not the owner's node), shown on each peer
	names []string

	Peers func() (self string, peers []mesh.Peer, why string)
	Fetch func(ctx context.Context, node, kind string) ([]byte, error)
	Now   func() time.Time
}

// NewPeerCache is a cache that lists the peers with peers and reads each one with fetch.
func NewPeerCache(peers func() (string, []mesh.Peer, string), fetch func(ctx context.Context, node, kind string) ([]byte, error)) *PeerCache {
	return &PeerCache{state: map[string]*uiPeerState{}, Peers: peers, Fetch: fetch, Now: time.Now}
}

// Refresh starts a read of every peer that is due and not already being read; it never waits for one.
func (c *PeerCache) Refresh() {
	self, peers, why := c.Peers()
	now := c.Now()

	c.mu.Lock()
	defer c.mu.Unlock()

	c.self, c.why, c.names = self, why, nil

	for _, p := range peers {
		if p.Name == "" || p.Name == self {
			continue
		}

		c.names = append(c.names, p.Name)

		st := c.state[p.Name]
		if st == nil {
			st = &uiPeerState{}
			c.state[p.Name] = st
		}

		st.session = p.OK

		if why != "" {
			continue
		}

		if !st.busy && now.Sub(st.tried) >= uiPeerEvery {
			st.busy, st.tried = true, now
			go c.read(p.Name, "")
		}

		if !st.busyC && now.Sub(st.triedC) >= uiPeerCostEvery {
			st.busyC, st.triedC = true, now
			go c.read(p.Name, "cost")
		}
	}

	sort.Strings(c.names)
}

func (c *PeerCache) read(node, kind string) {
	timeout := uiPeerTimeout
	if kind == "cost" {
		timeout = PeerCostTimeout
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	raw, err := c.Fetch(ctx, node, kind)

	var (
		snap Snapshot
		cost Cost
	)

	if err == nil {
		if kind == "cost" {
			err = json.Unmarshal(raw, &cost)
		} else {
			err = json.Unmarshal(raw, &snap)
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	st := c.state[node]
	if st == nil {
		return
	}

	if kind == "cost" {
		st.busyC = false
		if err == nil {
			st.cost, st.costAt = &cost, c.Now()
		}

		return
	}

	st.busy = false

	if err != nil {
		st.err = err.Error()

		return
	}

	st.snap, st.read, st.err = &snap, c.Now(), ""
}

// Nodes is the mesh as the page shows it, and a copy of each peer's last snapshot and spend.
func (c *PeerCache) Nodes() (string, []Node, map[string]*Snapshot, map[string]*Cost) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.Now()
	snaps, costs := map[string]*Snapshot{}, map[string]*Cost{}

	var out []Node

	for _, name := range c.names {
		st := c.state[name]
		n := Node{Name: name, Crews: []string{}, Error: st.err}

		if c.why != "" {
			n.Error = c.why
		}

		n.Seen = st.read
		if st.session.After(n.Seen) && !st.read.IsZero() {
			n.Seen = st.session
		}

		switch {
		case st.snap == nil:
			n.State = "offline"
			n.Seen = st.session
		case now.Sub(st.read) > PeerStale:
			n.State = "stale"
		default:
			n.State = "fresh"
		}

		if st.snap != nil {
			snaps[name] = st.snap
		}

		if st.cost != nil {
			costs[name] = st.cost
		}

		out = append(out, n)
	}

	return c.self, out, snaps, costs
}

// MergePeer adds a peer's snapshot to snap, every crew key as node/crew.
func MergePeer(snap *Snapshot, p Snapshot, node string, stale bool) {
	key := func(k string) string { return node + "/" + k }

	// Older peers counted unread results as requests. Recount only crews with
	// receipts so a partial snapshot cannot erase other crews' waiting counts.
	waiting := map[string]int{}
	receipts := map[string]bool{}
	for _, it := range p.Todo {
		if it.Result() {
			receipts[it.Crew] = true
		} else if it.Waits() {
			waiting[it.Crew]++
		}
	}

	for _, cv := range p.Crews {
		if receipts[cv.Key] {
			cv.Waiting = waiting[cv.Key]
		}
		cv.Key, cv.Node, cv.Remote, cv.Stale = key(cv.Key), node, true, stale
		// A session of a peer's crew is not started from here yet: its roles offer none (a copy of the slice, the peer's is cached).
		cv.Roles = slices.Clone(cv.Roles)
		for i := range cv.Roles {
			if cv.Roles[i].Instances > 0 {
				cv.Roles[i].NextCopy, cv.Roles[i].CanUp = "", NotHereYet
			}
		}

		snap.Crews = append(snap.Crews, cv)
	}

	for _, w := range p.Work {
		w.Crew = key(w.Crew)
		if w.Needs != nil {
			n := *w.Needs
			n.Crew = key(n.Crew)
			w.Needs = &n
		}

		snap.Work = append(snap.Work, w)
	}

	for _, w := range p.Works {
		w.Crew = key(w.Crew)
		snap.Works = append(snap.Works, w)
	}

	for _, t := range p.Todo {
		t.Crew = key(t.Crew)
		if t.Result() {
			t.Overdue = false
		}
		snap.Todo = append(snap.Todo, t)
	}

	for _, l := range p.Later {
		l.Crew = key(l.Crew)
		snap.Later = append(snap.Later, l)
	}

	for _, al := range p.Alarms {
		al.Crew = key(al.Crew)
		snap.Alarms = append(snap.Alarms, al)
	}

	for _, t := range p.Tasks {
		t.Crew = key(t.Crew)
		snap.Tasks = append(snap.Tasks, t)
	}

	for _, e := range p.Log {
		e.Crew = key(e.Crew)
		snap.Log = append(snap.Log, e)
	}

	for project, tint := range p.Tints {
		if _, ok := snap.Tints[project]; !ok {
			snap.Tints[project] = tint
		}
	}
}

// MarkDormant folds away a crew stopped on purpose that holds nothing waiting on the owner; a crew not stopped
// whose ticker has been silent past Dormant stays, marked silent.
func MarkDormant(snap *Snapshot) {
	for i, c := range snap.Crews {
		silent := c.LastTick.IsZero() || snap.Now.Sub(c.LastTick) > Dormant
		snap.Crews[i].Dormant = !c.Stopped.IsZero() && c.Waiting == 0
		snap.Crews[i].Silent = c.Stopped.IsZero() && silent && !c.Spare
	}

	sort.SliceStable(snap.Crews, func(i, j int) bool { return !snap.Crews[i].Dormant && snap.Crews[j].Dormant })
}

// CockpitCost is this node's spend and every peer's last read, each peer's keys named node/crew.
func CockpitCost(local Cost, peers *PeerCache) Cost {
	if peers == nil {
		return local
	}

	_, _, _, costs := peers.Nodes()

	out := local
	out.Crews, out.Roles, out.Tasks = map[string]Spend{}, map[string]float64{}, map[string]float64{}

	for k, v := range local.Crews {
		out.Crews[k] = v
	}

	for k, v := range local.Roles {
		out.Roles[k] = v
	}

	for k, v := range local.Tasks {
		out.Tasks[k] = v
	}

	for node, c := range costs {
		out.Today += c.Today
		out.Week += c.Week

		for k, v := range c.Crews {
			out.Crews[node+"/"+k] = v
		}

		for k, v := range c.Roles {
			out.Roles[node+"/"+k] = v
		}

		for k, v := range c.Tasks {
			out.Tasks[node+"/"+k] = v
		}
	}

	return out
}
