package board

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"
)

// Poll is how often the page's stream looks at the shift; a snapshot goes out only when it changed.
const Poll = 2 * time.Second

// uiHubFresh is how old a shared snapshot may be when a stream asks for one: under Poll, so a stream ticking every
// Poll still sees each change within one tick, and every other stream that ticks meanwhile shares the same one.
const uiHubFresh = Poll * 3 / 4

// Hub makes the cockpit's snapshot once for every stream open at the time. A snapshot reads every crew's state and
// probes the screen of every role that is up; computed per tab, a phone, a desktop and a forgotten tab triple it.
type Hub struct {
	compute func() Snapshot
	now     func() time.Time

	// busy is held while a snapshot is computed: a stream that asks meanwhile waits for it instead of making another.
	busy sync.Mutex
	mu   sync.Mutex
	raw  []byte
	at   time.Time
	// gen counts drops: a snapshot whose computing began before a drop is not kept, it may predate the change.
	gen int
	// made counts snapshots computed, for the tests.
	made int
}

// NewHub is a hub whose snapshots are made by compute.
func NewHub(compute func() Snapshot) *Hub {
	return &Hub{compute: compute, now: time.Now}
}

// Get is a snapshot as JSON no older than uiHubFresh.
func (h *Hub) Get() []byte {
	if raw, ok := h.cached(); ok {
		return raw
	}

	h.busy.Lock()
	defer h.busy.Unlock()

	// Another stream may have made one while this one waited.
	if raw, ok := h.cached(); ok {
		return raw
	}

	h.mu.Lock()
	gen := h.gen
	h.mu.Unlock()

	raw, _ := json.Marshal(h.compute())

	h.mu.Lock()
	h.made++
	if h.gen == gen {
		h.raw, h.at = raw, h.now()
	}
	h.mu.Unlock()

	return raw
}

func (h *Hub) cached() ([]byte, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()

	return h.raw, h.raw != nil && h.now().Sub(h.at) < uiHubFresh
}

// Drop forgets the shared snapshot, so the next stream tick reads the shift again.
func (h *Hub) Drop() {
	h.mu.Lock()
	h.raw = nil
	h.gen++
	h.mu.Unlock()
}

// DropAfterChanges forgets the shared snapshot after every request that may change something (anything but GET or
// HEAD): what the owner just did shows on the next tick, not one shared snapshot later.
func (h *Hub) DropAfterChanges(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)

		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.Drop()
		}
	})
}
