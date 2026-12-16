package checkup

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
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
// on a beat when no check runs (trimGoCache): a slot of the machine's test turn or a lock go_cache.holds names held,
// or a run waiting for the turn, and it waits for a later beat. Each trim goes to the log.
func (a *area) goCacheBeat(now time.Time) {
	c, err := crew.Load(a.CrewPath())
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

	size, trash, why := trimGoCache(c, cache)

	switch {
	case why != "":
		st.Waiting = why
	case trash == "":
		// Under the cap by the measure taken under the locks: a check emptied it meanwhile, or it shrank.
		st.Measured, st.Bytes, st.Waiting = now, size, ""
	}

	if trash == "" {
		if st != was {
			writeGoCacheState(dir, st)
		}

		return
	}

	goCacheDelete(trashGlob(cache))

	left := goCacheSize(cache)
	note := fmt.Sprintf("go-cache: the Go build cache %s was %s, past its cap %s: emptied while no check ran, %s left",
		cache, diskSize(uint64(max(size, 0))), c.GoCache.Max, diskSize(uint64(max(left, 0))))
	st = goCacheState{Measured: now, Bytes: left, Trimmed: now, Freed: max(size-left, 0)}
	writeGoCacheState(dir, st)

	_ = a.WithState(func(s *shift.Shift) error {
		s.Log("", "go-cache", "", note)

		return nil
	})

	a.PrintTick([]string{note})
}

// trimGoCache empties the cache when no check runs: under the hold locks and every slot of the machine's test turn it
// measures the cache again and, still past the cap, moves what go clean -cache removes into a trash directory beside it,
// which it names; the locks and the turn go back on return, before anything is deleted. size is that measure; why says
// why it did not look.
func trimGoCache(c *crew.Crew, cache string) (size int64, trash, why string) {
	if !isGoCache(cache) {
		return 0, "", cache + " has no README of Go's build cache: not emptied"
	}

	locks, err := turn.HoldFiles(c.GoCache.HoldPaths())
	if err != nil {
		return 0, "", err.Error()
	}

	defer locks.Release()

	m, err := turn.FromEnv(os.Getenv)
	if err != nil {
		return 0, "", err.Error()
	}

	slots, err := m.TakeAll(turn.Who{Dir: cache, Cmd: "zmina tick: empties the Go build cache", Crew: c.Name}, goCacheTurnSlots)
	if err != nil {
		return 0, "", "the machine's test turn: " + err.Error()
	}

	defer slots.Release()

	if size = goCacheSize(cache); size < c.GoCache.MaxBytes() {
		return size, "", ""
	}

	trash, err = moveGoCache(cache)
	if err != nil {
		return size, "", err.Error()
	}

	return size, trash, ""
}

// isGoCache says whether dir is a Go build cache: Go writes a README there that names go clean -cache. Only such a
// directory is emptied, whatever go_cache.dir or $GOCACHE says.
func isGoCache(dir string) bool {
	raw, err := os.ReadFile(filepath.Join(dir, "README"))

	return err == nil && strings.Contains(string(raw), "go clean -cache")
}

// trashGlob matches the trash directories beside the cache: this trim's, and any an earlier one left undeleted.
func trashGlob(cache string) string { return cache + ".trash-*" }

// moveGoCache moves what go clean -cache removes (the cache's two-hex-digit subdirectories and its log) into a new trash
// directory beside the cache: a rename on the same filesystem, quick however big the cache is. What cannot be renamed
// (the cache is a mount of its own) is removed in place.
func moveGoCache(cache string) (string, error) {
	trash, err := os.MkdirTemp(filepath.Dir(cache), filepath.Base(cache)+".trash-")
	if err != nil {
		return "", fmt.Errorf("a trash directory beside %s: %w", cache, err)
	}

	subdirs, _ := filepath.Glob(filepath.Join(cache, "[0-9a-f][0-9a-f]"))

	for _, d := range append(subdirs, filepath.Join(cache, "log.txt")) {
		if os.Rename(d, filepath.Join(trash, filepath.Base(d))) != nil {
			_ = os.RemoveAll(d)
		}
	}

	return trash, nil
}

// goCacheDelete deletes the trash directories glob matches in a process of its own, so the beat does not wait for a
// delete of tens of GiB; a test deletes them at once.
var goCacheDelete = func(glob string) {
	names, _ := filepath.Glob(glob)
	if len(names) == 0 {
		return
	}

	cmd := exec.Command("rm", append([]string{"-rf", "--"}, names...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	if cmd.Start() == nil {
		_ = cmd.Process.Release()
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
