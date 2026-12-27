package meshing_test

import (
	"errors"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli/meshing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// renewRig is a zmina file on disk as the pass sees it, a clock, and what the pass was replaced with.
type renewRig struct {
	sig   meshing.FileSig
	err   error
	now   time.Time
	execs []string
	fail  error
}

func newRenewRig(t *testing.T) *renewRig {
	t.Helper()

	r := &renewRig{sig: meshing.FileSig{Present: true, Mtime: 1, Size: 100, Inode: 7}, now: time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)}
	exec := *meshing.PassExec
	*meshing.PassExec = func(path string, env []string) error {
		require.Contains(t, env, "ZMINA_PASS_RENEWED=1", "the new one is told it went on from an older zmina")

		r.execs = append(r.execs, path)

		return r.fail
	}

	t.Cleanup(func() { *meshing.PassExec = exec })

	return r
}

func (r *renewRig) renewer() func() error {
	return meshing.PassRenewer(func() (meshing.FileSig, error) { return r.sig, r.err }, "/opt/bin/zmina", func() time.Time { return r.now })
}

// The pass goes on as a newly installed zmina only once the file has stood unchanged for the settle time: the same
// program is nothing to do, and an install still being written is waited out.
func TestPassRenewsOnceTheNewZminaHasSettled(t *testing.T) {
	r := newRenewRig(t)
	renew := r.renewer()
	require.NotNil(t, renew)

	require.NoError(t, renew())
	assert.Empty(t, r.execs, "the program it started from")

	// An install begins: a first write, seen; then more of it, seen anew.
	r.sig.Mtime, r.sig.Size = 2, 40
	require.NoError(t, renew())

	r.now = r.now.Add(meshing.PassSettle)
	r.sig.Size = 120
	require.NoError(t, renew())
	assert.Empty(t, r.execs, "a file still changing is not started")

	r.now = r.now.Add(meshing.PassSettle - time.Second)
	require.NoError(t, renew())
	assert.Empty(t, r.execs, "not yet settled")

	r.now = r.now.Add(time.Second)
	require.NoError(t, renew())
	assert.Equal(t, []string{"/opt/bin/zmina"}, r.execs, "settled: the pass goes on as it")
}

// A new zmina that could not be started is an error each time it is asked, and a later install is started like any
// other; a file that is gone for a moment (an install that removes before it writes) changes nothing.
func TestPassRenewSaysANewZminaThatDoesNotStart(t *testing.T) {
	r := newRenewRig(t)
	renew := r.renewer()

	r.sig.Inode = 8
	require.NoError(t, renew())

	r.now = r.now.Add(meshing.PassSettle)
	r.fail = errors.New("exec format error")

	err := renew()
	require.ErrorContains(t, err, "could not be started (exec format error)")
	require.ErrorContains(t, err, "zmina restart")
	require.Error(t, renew(), "asked again, it is tried again")
	assert.Len(t, r.execs, 2)

	r.sig = meshing.FileSig{}
	require.NoError(t, renew(), "no file now: nothing to start")

	r.sig = meshing.FileSig{Present: true, Mtime: 3, Size: 130, Inode: 9}
	r.fail = nil
	require.NoError(t, renew())

	r.now = r.now.Add(meshing.PassSettle)
	require.NoError(t, renew())
	assert.Len(t, r.execs, 3, "the next install is started")

	r.err = errors.New("stat: permission denied")
	require.NoError(t, renew(), "a file that cannot be stat'ed is not a new one")
}

// A program whose file cannot be stat'ed when the pass starts is not watched.
func TestPassRenewNeedsItsOwnFileAtTheStart(t *testing.T) {
	r := newRenewRig(t)
	r.sig = meshing.FileSig{}
	assert.Nil(t, r.renewer())

	r.sig, r.err = meshing.FileSig{Present: true}, errors.New("stat: permission denied")
	assert.Nil(t, r.renewer())
}
