package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/cockpit"
	"github.com/iamnikolie/zmina/internal/mesh"
)

// fakeMesh is a mesh of this node (node-a) and peers whose reads the test decides.
type fakeMesh struct {
	mu    sync.Mutex
	now   time.Time
	why   string
	reads map[string]int
	fetch func(node, kind string) ([]byte, error)
}

func (f *fakeMesh) cache() *board.PeerCache {
	c := board.NewPeerCache(cockpit.MeshPeers, cockpit.MeshFetch)
	c.Now = func() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.now }
	c.Peers = func() (string, []mesh.Peer, string) {
		return "node-a", []mesh.Peer{{Name: "node-b"}, {Name: "node-c", OK: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}}, f.why
	}
	c.Fetch = func(ctx context.Context, node, kind string) ([]byte, error) {
		// The callback is copied under the lock (a test swaps it) and called outside it:
		// a read the test blocks must not hold the fake's other readers.
		f.mu.Lock()
		f.reads[node+"/"+kind]++
		fetch := f.fetch
		f.mu.Unlock()

		return fetch(node, kind)
	}

	return c
}

func cockpitServer(t *testing.T, peers *board.PeerCache) *httptest.Server {
	t.Helper()

	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard}}
	srv := httptest.NewUnstartedServer(nil)
	srv.Config.Handler = cockpit.Handler(a.wired(), srv.Listener.Addr().String(), true, "",
		filepath.Join(t.TempDir(), "ui-sessions.json"), peers)
	srv.Start()
	t.Cleanup(srv.Close)

	return srv
}

func getJSON(t *testing.T, url string, v any) {
	t.Helper()

	resp, err := http.Get(url)
	require.NoError(t, err)

	defer func() { _ = resp.Body.Close() }()

	require.NoError(t, json.NewDecoder(resp.Body).Decode(v))
}

func snapKeys(s board.Snapshot) []string {
	var keys []string
	for _, c := range s.Crews {
		keys = append(keys, c.Key)
	}

	return keys
}

func TestCockpitMergesPeersAndNeverWaitsForOne(t *testing.T) {
	uiHome(t)

	_, _, err := zm(t, crewPathOf(t, "ops"), "todo", "add", "--blocks", "dev", "rotate the key")
	require.NoError(t, err)

	// The peer's own answer to crew/status: its local crews, here the same two, live.
	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard}}
	var peer board.Snapshot
	raw, err := cockpit.Services(a.App).Status("")
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &peer))
	require.Len(t, peer.Crews, 2)
	for i := range peer.Crews {
		peer.Crews[i].LastTick = time.Now()
	}
	raw, _ = json.Marshal(peer)

	_, err = cockpit.Services(a.App).Status("anything")
	require.Error(t, err)

	block := make(chan struct{})
	t.Cleanup(func() { close(block) })

	f := &fakeMesh{now: time.Now(), reads: map[string]int{}, fetch: func(node, kind string) ([]byte, error) {
		switch {
		case node == "node-c":
			<-block // a peer that never answers

			return nil, errors.New("ssh: connect timed out")
		case kind == "cost":
			return json.Marshal(board.Cost{Ready: true, Today: 1.5, Week: 4, Crews: map[string]board.Spend{"ops": {Today: 1.5, Week: 4}},
				Roles: map[string]float64{"ops/dev": 1.5}, Tasks: map[string]float64{}})
		}

		return raw, nil
	}}
	srv := cockpitServer(t, f.cache())

	var snap board.Snapshot

	start := time.Now()
	getJSON(t, srv.URL+"/api/state", &snap)
	assert.Less(t, time.Since(start), 3*time.Second, "a peer that never answers does not hold the page")

	require.Eventually(t, func() bool {
		snap = board.Snapshot{}
		getJSON(t, srv.URL+"/api/state", &snap)

		return len(snap.Crews) == 4
	}, 5*time.Second, 50*time.Millisecond)

	assert.Equal(t, "node-a", snap.Self)
	assert.ElementsMatch(t, []string{"node-b/default", "node-b/ops", "default", "ops"}, snapKeys(snap))

	for _, c := range snap.Crews {
		if c.Node == "node-b" {
			assert.True(t, c.Remote)
			assert.False(t, c.Dormant, "its ticker beats")
			assert.False(t, c.Stale)
		} else {
			assert.Equal(t, "node-a", c.Node)
			assert.False(t, c.Remote)
			assert.False(t, c.Dormant, "not stopped on purpose: stays")
			assert.True(t, c.Silent, "no ticker beat here")
		}
	}

	var crews []string
	for _, item := range snap.Todo {
		crews = append(crews, item.Crew)
	}
	assert.ElementsMatch(t, []string{"ops", "node-b/ops"}, crews, "each item labelled with its node/crew")

	require.Len(t, snap.Nodes, 3)
	assert.Equal(t, board.Node{Name: "node-a", Self: true, State: "self", Seen: snap.Nodes[0].Seen, Crews: []string{"default", "ops"}}, snap.Nodes[0])
	assert.Equal(t, "node-b", snap.Nodes[1].Name)
	assert.Equal(t, "fresh", snap.Nodes[1].State)
	assert.ElementsMatch(t, []string{"node-b/default", "node-b/ops"}, snap.Nodes[1].Crews)
	assert.Equal(t, "node-c", snap.Nodes[2].Name)
	assert.Equal(t, "offline", snap.Nodes[2].State)
	assert.Equal(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), snap.Nodes[2].Seen.UTC(), "last mesh session")

	var spend board.Cost
	require.Eventually(t, func() bool {
		spend = board.Cost{}
		getJSON(t, srv.URL+"/api/cost", &spend)

		return spend.Crews["node-b/ops"].Week == 4
	}, 5*time.Second, 50*time.Millisecond)
	assert.InDelta(t, 1.5, spend.Roles["node-b/ops/dev"], 1e-9)

	// Two minutes on with the peer unread: its crews stay, marked stale.
	f.mu.Lock()
	f.now = f.now.Add(board.PeerStale + time.Second)
	f.fetch = func(string, string) ([]byte, error) { return nil, errors.New("no route") }
	f.mu.Unlock()

	require.Eventually(t, func() bool {
		snap = board.Snapshot{}
		getJSON(t, srv.URL+"/api/state", &snap)

		return len(snap.Nodes) == 3 && snap.Nodes[1].State == "stale" && snap.Nodes[1].Error == "no route"
	}, 5*time.Second, 50*time.Millisecond)

	for _, c := range snap.Crews {
		if c.Node == "node-b" {
			assert.True(t, c.Stale)
		}
	}
}

func TestCockpitOffTheOwnersNodeReadsNoPeer(t *testing.T) {
	uiHome(t)

	f := &fakeMesh{now: time.Now(), why: "read from the owner's node", reads: map[string]int{},
		fetch: func(string, string) ([]byte, error) { return nil, errors.New("must not be called") }}
	srv := cockpitServer(t, f.cache())

	var snap board.Snapshot
	getJSON(t, srv.URL+"/api/state", &snap)

	// A read, if the cache started one, is a goroutine of the refresh the request made. The pause is a window for it to count itself, so
	// what is asserted can fail only on a read that was started, however slow the machine is.
	time.Sleep(100 * time.Millisecond)

	f.mu.Lock()
	reads := len(f.reads)
	f.mu.Unlock()

	assert.Zero(t, reads, "no peer is read off the owner's node")
	require.Len(t, snap.Nodes, 3)
	assert.Equal(t, "offline", snap.Nodes[1].State)
	assert.Equal(t, "read from the owner's node", snap.Nodes[1].Error)
	assert.Len(t, snap.Crews, 2)
}

func TestCockpitWithoutMeshIsThisNodeOnly(t *testing.T) {
	uiHome(t)

	srv, _ := uiServer(t, true, "")

	var snap board.Snapshot
	getJSON(t, srv.URL+"/api/state", &snap)

	assert.Empty(t, snap.Self)
	assert.Empty(t, snap.Nodes)
	assert.Len(t, snap.Crews, 2)
}

func TestOnlyACrewStoppedOnPurposeLeavesAll(t *testing.T) {
	now := time.Now()
	snap := board.Snapshot{Now: now, Crews: []board.CrewView{
		{Key: "stopped", Stopped: now.Add(-time.Hour), LastTick: now.Add(-time.Hour)},
		{Key: "live", LastTick: now.Add(-time.Minute)},
		{Key: "silent", LastTick: now.Add(-board.Dormant - time.Minute)},
		{Key: "stopped-but-asks", Stopped: now.Add(-time.Hour), Waiting: 1},
	}}

	board.MarkDormant(&snap)

	got := map[string][2]bool{}
	for _, c := range snap.Crews {
		got[c.Key] = [2]bool{c.Dormant, c.Silent}
	}

	assert.Equal(t, map[string][2]bool{"stopped": {true, false}, "live": {false, false}, "silent": {false, true},
		"stopped-but-asks": {false, false}}, got)
	assert.Equal(t, "stopped", snap.Crews[len(snap.Crews)-1].Key, "folded crews last")
}
