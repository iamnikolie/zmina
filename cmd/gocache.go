package cmd

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/turn"
)

// The Go build cache grows by gigabytes a day on a machine where many worktrees build and test, and nothing in Go trims
// it by size. With go_cache in the crew file the ticker measures it and, past the cap, empties it as go clean -cache
// does, only while no check runs: emptying it under a running build breaks that build.

// goCacheTurnSlots is the least number of the machine's test-turn slots the trim holds: a run may take the turn with
// more slots than the ticker's own (ZMINA_TEST_SLOTS), and it takes the first free one, so every slot it could take is
// held, not only the slot files that are there.
const goCacheTurnSlots = 16

// goCacheSize measures the cache; a test sets a size of its own.
var goCacheSize = dirSize

// goCacheState is go-cache.json next to the crew file: the last measure, the last trim and why the last one waited.
type goCacheState struct {
	Measured time.Time `json:"measured"`
	Bytes    int64     `json:"bytes"`
	Trimmed  time.Time `json:"trimmed,omitzero"`
	Freed    int64     `json:"freed,omitempty"`
	Waiting  string    `json:"waiting,omitempty"`
}

func goCacheStatePath(dir string) string { return filepath.Join(dir, "go-cache.json") }

func readGoCacheState(dir string) goCacheState {
	var st goCacheState
	if raw, err := os.ReadFile(goCacheStatePath(dir)); err == nil {
		_ = json.Unmarshal(raw, &st)
	}

	return st
}

func writeGoCacheState(dir string, st goCacheState) {
	if raw, err := json.Marshal(st); err == nil {
		_ = fsx.WriteFile(goCacheStatePath(dir), append(raw, '\n'), 0o600)
	}
}

// goCacheBeat measures the Go build cache at most once a go_cache.every and, while it is past go_cache.max, empties it
// on a beat when no check runs: it holds every slot of the machine's test turn and every lock file go_cache.holds
// matches, without waiting, for as long as it empties the cache; a slot or a lock held, or a run waiting for the turn,
// and it waits for a later beat. Each trim goes to the log.
func (a *app) goCacheBeat(now time.Time) {
	c, err := crew.Load(a.crewPath())
	if err != nil || !c.GoCache.On() {
		return
	}

	cache := c.GoCache.CacheDir(os.Getenv)
	if cache == "" {
		return
	}

	dir := c.StateDir()
	st := readGoCacheState(dir)
	was := st

	if now.Sub(st.Measured) >= c.GoCache.Interval() || st.Measured.After(now) {
		st.Measured, st.Bytes = now, goCacheSize(cache)
	}

	if st.Bytes < c.GoCache.MaxBytes() {
		st.Waiting = ""
		if st != was {
			writeGoCacheState(dir, st)
		}

		return
	}

	if why := trimGoCache(c, cache); why != "" {
		st.Waiting = why
		if st != was {
			writeGoCacheState(dir, st)
		}

		return
	}

	left := goCacheSize(cache)
	freed := max(st.Bytes-left, 0)
	note := fmt.Sprintf("go-cache: the Go build cache %s was %s, past its cap %s: emptied while no check ran, %s left",
		cache, diskSize(uint64(max(st.Bytes, 0))), c.GoCache.Max, diskSize(uint64(max(left, 0))))
	st = goCacheState{Measured: now, Bytes: left, Trimmed: now, Freed: freed}
	writeGoCacheState(dir, st)

	_ = a.withState(func(s *shift.Shift) error {
		s.Log("", "go-cache", "", note)

		return nil
	})

	a.printTick([]string{note})
}

// trimGoCache empties the cache when no check runs; why, when it did not.
func trimGoCache(c *crew.Crew, cache string) (why string) {
	if !isGoCache(cache) {
		return cache + " has no README of Go's build cache: not emptied"
	}

	locks, err := turn.HoldFiles(c.GoCache.HoldGlobs())
	if err != nil {
		return err.Error()
	}

	defer locks.Release()

	m, err := turn.FromEnv(os.Getenv)
	if err != nil {
		return err.Error()
	}

	slots, err := m.TakeAll(turn.Who{Dir: cache, Cmd: "zmina tick: empties the Go build cache", Crew: c.Name}, goCacheTurnSlots)
	if err != nil {
		return "the machine's test turn: " + err.Error()
	}

	defer slots.Release()

	emptyGoCache(cache)

	return ""
}

// isGoCache says whether dir is a Go build cache: Go writes a README there that names go clean -cache. Only such a
// directory is emptied, whatever go_cache.dir or $GOCACHE says.
func isGoCache(dir string) bool {
	raw, err := os.ReadFile(filepath.Join(dir, "README"))

	return err == nil && strings.Contains(string(raw), "go clean -cache")
}

// emptyGoCache removes what go clean -cache removes: the cache's two-hex-digit subdirectories and its log.
func emptyGoCache(dir string) {
	subdirs, _ := filepath.Glob(filepath.Join(dir, "[0-9a-f][0-9a-f]"))

	for _, d := range append(subdirs, filepath.Join(dir, "log.txt")) {
		_ = os.RemoveAll(d)
	}
}

// dirSize is the bytes of the files under p (p itself when it is a file); what cannot be read counts nothing.
func dirSize(p string) int64 {
	var n int64

	_ = filepath.WalkDir(p, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // an unreadable entry counts nothing; the walk goes on
		}

		if d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				n += fi.Size()
			}
		}

		return nil
	})

	return n
}
