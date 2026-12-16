package cmd

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/turn"
)

// fakeGoCache is a Go build cache with entries in two subdirectories, a log, its README and a directory of another
// name, and a size the test sets in place of a measure.
func fakeGoCache(t *testing.T) (dir string, size *int64) {
	t.Helper()

	dir = t.TempDir()
	for p, body := range map[string]string{
		"README":     "This directory holds cached build artifacts from the Go build system.\nRun \"go clean -cache\" if the directory is getting too large.\n",
		"0a/0a12-d":  "entry",
		"ff/ff34-a":  "entry",
		"log.txt":    "log",
		"other/keep": "not the cache's",
	} {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, p), []byte(body), 0o600))
	}

	// The size the test sets, until the cache is emptied: then what is left.
	size = new(int64)
	oldSize, oldDelete := goCacheSize, goCacheDelete
	goCacheSize = func(d string) int64 {
		if goCacheEmptied(t, d) {
			return 3 << 20
		}

		return *size
	}
	goCacheDelete = func(glob string) {
		names, _ := filepath.Glob(glob)
		for _, n := range names {
			_ = os.RemoveAll(n)
		}
	}

	t.Cleanup(func() { goCacheSize, goCacheDelete = oldSize, oldDelete })

	return dir, size
}

func goCacheEmptied(t *testing.T, dir string) bool {
	t.Helper()

	_, a := os.Stat(filepath.Join(dir, "0a"))
	_, f := os.Stat(filepath.Join(dir, "ff"))
	_, l := os.Stat(filepath.Join(dir, "log.txt"))

	return os.IsNotExist(a) && os.IsNotExist(f) && os.IsNotExist(l)
}

// A cache past its cap is emptied only on a beat when no check runs: not while a slot of the machine's test turn is held
// (the ticker's own slot or one past it, a run with more slots), nor while a lock file go_cache.holds names is held.
// On the first free beat it is emptied as go clean -cache empties it, the turn is given back and the trim is logged.
func TestGoCacheBeatTrimsOnlyWithNoCheckRunning(t *testing.T) {
	prefix := machineTurn(t)
	cache, size := fakeGoCache(t)
	locks := t.TempDir()
	runLock := filepath.Join(locks, "run-3.lock")

	crewFile := testCrew(t, "go_cache:\n  max: 1G\n  every: 1h\n  dir: "+cache+"\n  holds: [\""+locks+"/run-<n>.lock\"]\n")

	var printed strings.Builder

	a := &app{App: &cli.App{Out: &printed, Err: io.Discard, CrewFile: crewFile}}
	state := func() goCacheState { return readGoCacheState(filepath.Dir(crewFile)) }
	now := time.Now()

	*size = 2 << 30

	// A check holds the ticker's own slot.
	free := holdSlot(t, prefix+".1")
	a.goCacheBeat(now)
	assert.False(t, goCacheEmptied(t, cache))
	assert.Contains(t, state().Waiting, "slot 1 held")
	assert.Equal(t, int64(2<<30), state().Bytes)
	free()

	// A run with sixteen slots holds slot 5.
	free = holdSlot(t, prefix+".5")
	a.goCacheBeat(now.Add(time.Minute))
	assert.False(t, goCacheEmptied(t, cache))
	assert.Contains(t, state().Waiting, "slot 5 held")
	free()

	// The crew's own script holds a run slot: a check outside the test turn.
	free = holdSlot(t, runLock)
	a.goCacheBeat(now.Add(2 * time.Minute))
	assert.False(t, goCacheEmptied(t, cache))
	assert.Contains(t, state().Waiting, runLock+" is held")
	free()

	assert.Empty(t, printed.String())

	// Nothing runs: emptied, though the hour to the next measure has not passed, and what is not the cache's stays. What
	// went is moved beside the cache, out of the turn, and deleted.
	a.goCacheBeat(now.Add(3 * time.Minute))
	assert.True(t, goCacheEmptied(t, cache))
	assert.FileExists(t, filepath.Join(cache, "README"))
	assert.FileExists(t, filepath.Join(cache, "other/keep"))

	trash, _ := filepath.Glob(trashGlob(cache))
	assert.Empty(t, trash)

	st := state()
	assert.Empty(t, st.Waiting)
	assert.Equal(t, int64(3<<20), st.Bytes)
	assert.Equal(t, int64(2<<30-3<<20), st.Freed)
	assert.Contains(t, printed.String(), "go-cache: the Go build cache "+cache+" was 2.0 GiB, past its cap 1G: emptied")

	events, err := os.ReadFile(filepath.Join(filepath.Dir(crewFile), "events.jsonl"))
	require.NoError(t, err)
	assert.Contains(t, string(events), `"go-cache"`)

	// The turn and the run lock are free again.
	m := turn.Machine{Prefix: prefix, Slots: goCacheTurnSlots}
	assert.Empty(t, m.Look().Held)
	assert.False(t, turn.Held(runLock))
}

// Under its cap the cache is never touched, the turn free or not; it is measured again only once every has passed. A
// crew without go_cache measures nothing.
func TestGoCacheBeatUnderTheCapAndOff(t *testing.T) {
	machineTurn(t)
	cache, size := fakeGoCache(t)

	measured, fake := 0, goCacheSize
	goCacheSize = func(d string) int64 { measured++; return fake(d) }

	crewFile := testCrew(t, "go_cache: {max: 1G, dir: "+cache+"}\n")
	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: crewFile}}
	now := time.Now()

	*size = 900 << 20
	a.goCacheBeat(now)
	a.goCacheBeat(now.Add(30 * time.Minute))
	assert.Equal(t, 1, measured)
	assert.False(t, goCacheEmptied(t, cache))

	// Past the cap by the next measure.
	*size = 1 << 30
	a.goCacheBeat(now.Add(61 * time.Minute))
	assert.Equal(t, 4, measured, "measured, again under the locks, emptied, measured again")
	assert.True(t, goCacheEmptied(t, cache))

	off := &app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: testCrew(t, "")}}
	off.goCacheBeat(now)
	assert.Equal(t, 4, measured)
	assert.NoFileExists(t, goCacheStatePath(filepath.Dir(off.CrewFile)))
}

// A directory without Go's README is never emptied, whatever go_cache.dir says.
func TestGoCacheBeatEmptiesOnlyAGoCache(t *testing.T) {
	machineTurn(t)
	cache, size := fakeGoCache(t)
	require.NoError(t, os.Remove(filepath.Join(cache, "README")))

	crewFile := testCrew(t, "go_cache: {max: 1G, dir: "+cache+"}\n")
	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: crewFile}}

	*size = 5 << 30
	a.goCacheBeat(time.Now())
	assert.False(t, goCacheEmptied(t, cache))
	assert.Contains(t, readGoCacheState(filepath.Dir(crewFile)).Waiting, "no README")
}

// The cap is judged again under the locks: a cache a check emptied while the beat waited is left as it is, and its new
// size is kept.
func TestGoCacheBeatMeasuresAgainBeforeItEmpties(t *testing.T) {
	prefix := machineTurn(t)
	cache, size := fakeGoCache(t)

	crewFile := testCrew(t, "go_cache: {max: 1G, dir: "+cache+"}\n")

	var printed strings.Builder

	a := &app{App: &cli.App{Out: &printed, Err: io.Discard, CrewFile: crewFile}}
	now := time.Now()

	*size = 14 << 30
	free := holdSlot(t, prefix+".1")
	a.goCacheBeat(now)
	assert.Equal(t, int64(14<<30), readGoCacheState(filepath.Dir(crewFile)).Bytes)
	free()

	// The check emptied the cache itself and rebuilt some of it.
	*size = 600 << 20
	a.goCacheBeat(now.Add(time.Minute))
	assert.False(t, goCacheEmptied(t, cache))
	assert.Empty(t, printed.String())

	st := readGoCacheState(filepath.Dir(crewFile))
	assert.Equal(t, int64(600<<20), st.Bytes)
	assert.Empty(t, st.Waiting)
	assert.True(t, st.Trimmed.IsZero())
}

// A check that starts on a run slot not yet made while the trim measures under its locks finds that slot held: the
// trim made and holds every numbered slot, not only the ones that were there. Were it to get the slot, the cache is
// not emptied under it.
func TestGoCacheBeatHoldsARunSlotNotYetMade(t *testing.T) {
	machineTurn(t)
	cache, size := fakeGoCache(t)
	locks := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(locks, "run-1.lock"), nil, 0o600))

	crewFile := testCrew(t, "go_cache: {max: 1G, dir: "+cache+", holds: [\""+locks+"/run-<n>.lock\"]}\n")
	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: crewFile}}

	*size = 2 << 30

	var (
		calls   int
		started *os.File
		tried   error
	)

	fake := goCacheSize
	goCacheSize = func(d string) int64 {
		calls++
		if calls == 2 { // the measure under the locks: a check probes run-1, finds it busy, and starts on run-2
			assert.True(t, turn.Held(filepath.Join(locks, "run-1.lock")))

			f, err := os.OpenFile(filepath.Join(locks, "run-2.lock"), os.O_RDWR|os.O_CREATE, 0o600)
			require.NoError(t, err)

			if tried = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); tried == nil {
				started = f
			} else {
				_ = f.Close()
			}
		}

		return fake(d)
	}

	a.goCacheBeat(time.Now())

	if started != nil {
		defer func() { _ = started.Close() }()

		assert.False(t, goCacheEmptied(t, cache), "the cache was emptied under a check that holds run-2")
	}

	require.ErrorIs(t, tried, unix.EWOULDBLOCK, "the check started on run-2 during the trim")
	assert.True(t, goCacheEmptied(t, cache))

	for n := 1; n <= 4; n++ {
		p := filepath.Join(locks, fmt.Sprintf("run-%d.lock", n))
		assert.FileExists(t, p)
		assert.False(t, turn.Held(p), "given back")
	}
}

// A run slot held by the lock tool a check script uses (lockf(1) on macOS, flock(1) on Linux; both are flock(2) on the
// file) keeps the trim off; once the script ends, the next beat empties the cache.
func TestGoCacheBeatWaitsForASlotTheLockToolHolds(t *testing.T) {
	var tool []string

	// A wait, not -t 0: the test's own look at the slot is a lock too, and a script that met it would give up.
	for _, c := range [][]string{{"lockf", "-k", "-t", "10"}, {"flock", "-w", "10"}} {
		if _, err := exec.LookPath(c[0]); err == nil {
			tool = c

			break
		}
	}

	if tool == nil {
		t.Skip("neither lockf(1) nor flock(1) here")
	}

	machineTurn(t)
	cache, size := fakeGoCache(t)
	locks := t.TempDir()
	slot := filepath.Join(locks, "run-2.lock")

	crewFile := testCrew(t, "go_cache: {max: 1G, dir: "+cache+", holds: [\""+locks+"/run-<n>.lock\"]}\n")
	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: crewFile}}
	now := time.Now()

	*size = 2 << 30

	// Made first: turn.Held takes a name it cannot open on trust, so it says held only once the tool holds it.
	require.NoError(t, os.WriteFile(slot, nil, 0o600))

	// The script's own command is a cat on a pipe the test holds: closing the pipe ends it, and the lock tool after it.
	// Killing the tool would not do: flock(1)'s child keeps the locked descriptor. Its own process group, so a failed
	// test kills the tool and its child together.
	script := exec.Command(tool[0], append(tool[1:], slot, "cat")...)
	script.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := script.StdinPipe()
	require.NoError(t, err)
	require.NoError(t, script.Start())

	done := make(chan struct{})

	go func() { _ = script.Wait(); close(done) }()
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = syscall.Kill(-script.Process.Pid, syscall.SIGKILL)
		<-done
	})

	require.Eventually(t, func() bool { return turn.Held(slot) }, 10*time.Second, 10*time.Millisecond, "%s holds %s", tool[0], slot)

	a.goCacheBeat(now)
	assert.False(t, goCacheEmptied(t, cache))
	assert.Contains(t, readGoCacheState(filepath.Dir(crewFile)).Waiting, slot+" is held")

	// The script ends: its command's input closes, cat and then the lock tool exit, and the slot is free.
	require.NoError(t, stdin.Close())

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the lock tool did not end when its command did")
	}

	require.False(t, turn.Held(slot), "the slot is free once the script has ended")

	a.goCacheBeat(now.Add(time.Minute))
	assert.True(t, goCacheEmptied(t, cache))
}
