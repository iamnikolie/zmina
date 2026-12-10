package board

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// Five streams that tick within one poll share one snapshot; the next poll makes one more.
func TestUIHubSharesOneSnapshotAcrossStreams(t *testing.T) {
	clock := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	computed := 0
	hub := NewHub(func() Snapshot {
		computed++
		time.Sleep(10 * time.Millisecond) // a slow shift: streams that ask meanwhile wait for this one

		return Snapshot{Version: "v"}
	})
	hub.now = func() time.Time { return clock }

	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)

		go func() {
			defer wg.Done()
			assert.Contains(t, string(hub.Get()), `"version":"v"`)
		}()
	}
	wg.Wait()
	assert.Equal(t, 1, computed, "five streams at once")

	clock = clock.Add(uiHubFresh / 2)
	hub.Get()
	assert.Equal(t, 1, computed, "a stream ticking later in the same poll")

	clock = clock.Add(Poll)
	hub.Get()
	assert.Equal(t, 2, computed, "the next poll reads the shift again")
}

// What the owner just did shows on the next tick: a request that may change something drops the shared snapshot.
func TestUIHubDropsTheSnapshotAfterAChange(t *testing.T) {
	computed := 0
	hub := NewHub(func() Snapshot { computed++; return Snapshot{} })
	h := hub.DropAfterChanges(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))

	hub.Get()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/state", nil))
	hub.Get()
	assert.Equal(t, 1, computed, "a read keeps it")

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/todo/answer", nil))
	hub.Get()
	assert.Equal(t, 2, computed, "a write drops it")
}

// A snapshot that was being made when a change came in is not kept: the next tick makes one after the change.
func TestUIHubKeepsNoSnapshotBegunBeforeAChange(t *testing.T) {
	var mu sync.Mutex
	state := "old"
	started, release := make(chan struct{}), make(chan struct{})
	first := true

	hub := NewHub(func() Snapshot {
		mu.Lock()
		seen, wait := state, first
		first = false
		mu.Unlock()

		if wait {
			close(started)
			<-release
		}

		return Snapshot{Version: seen}
	})
	changes := hub.DropAfterChanges(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		mu.Lock()
		state = "new"
		mu.Unlock()
	}))

	done := make(chan []byte)
	go func() { done <- hub.Get() }()

	<-started
	changes.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/x", nil))
	close(release)
	assert.Contains(t, string(<-done), `"version":"old"`, "the tick that began before the change")

	assert.Contains(t, string(hub.Get()), `"version":"new"`, "the next tick")
}
