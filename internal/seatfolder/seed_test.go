package seatfolder

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/space"
)

// beatErr is a node's beat that the folder's sync may refuse: the refresh, then the sync's error.
func (w *world) beatErr(n *node) error {
	w.t.Helper()
	w.refresh(n)

	_, err := Sync(w.cfg(n))

	return err
}

func seeded(t *testing.T, n *node) bool {
	t.Helper()

	ok, err := Seeded(n.state)
	require.NoError(t, err)

	return ok
}

// A folder just given to a role syncs nothing on the beat until it is seeded here: the beat queues nothing and keeps no state;
// a dry seed lists what the first sync would publish, refuse and leave out, and writes nothing; the seed releases the hold.
func TestANewFolderWaitsForItsSeed(t *testing.T) {
	w := newBareWorld(t)
	w.skip = []string{"data/**"}
	write(t, w.alpha, "a.txt", "a\n")
	write(t, w.alpha, "id.txt", "-----BEGIN "+"RSA PRIVATE KEY-----\nMIIE\n")
	write(t, w.alpha, "data/x.csv", "1,2\n")

	require.ErrorIs(t, w.beatErr(w.alpha), ErrSeedFirst)

	pending, err := w.alpha.sp.Journal().List()
	require.NoError(t, err)
	assert.Empty(t, pending)
	assert.False(t, seeded(t, w.alpha), "a beat keeps no state for a folder never seeded")

	cfg := w.cfg(w.alpha)
	cfg.Seed, cfg.Dry = true, true

	rep, err := Sync(cfg)
	require.NoError(t, err)
	assert.Equal(t, []Change{{Path: "a.txt", Action: space.ActionPut, Size: 2}}, rep.Queued)

	held := map[string]string{}
	for _, h := range rep.Held {
		held[h.Path] = h.Kind
	}

	assert.Equal(t, map[string]string{"id.txt": KindRefused, "data/": KindNotCarried}, held)
	assert.False(t, seeded(t, w.alpha), "a dry seed writes no state")

	require.ErrorIs(t, w.beatErr(w.alpha), ErrSeedFirst, "a dry seed releases nothing")

	rep = w.seed(w.alpha)
	assert.Equal(t, []Change{{Path: "a.txt", Action: space.ActionPut, Size: 2}}, rep.Queued)
	assert.True(t, seeded(t, w.alpha))

	rep = w.beat(w.alpha)
	assert.Equal(t, 1, rep.Landed)
}

// A seed that fails before its first write (here the folder is a link) leaves the folder waiting for its seed: no state of the
// failure is kept that the beat would take for a seed.
func TestASeedThatFailsFirstKeepsTheHold(t *testing.T) {
	w := newBareWorld(t)

	target := t.TempDir()
	require.NoError(t, os.Remove(w.alpha.folder))
	require.NoError(t, os.Symlink(target, w.alpha.folder))

	cfg := w.cfg(w.alpha)
	cfg.Seed = true
	_, err := Sync(cfg)
	require.ErrorContains(t, err, "symbolic link")

	assert.False(t, seeded(t, w.alpha))
	require.ErrorIs(t, w.beatErr(w.alpha), ErrSeedFirst)
}

// A seed cut short after its state took a publication, before the journal did: the folder counts as seeded, and the beat
// finishes what the seed began, publishing the file once.
func TestASeedCutShortIsFinishedByTheBeat(t *testing.T) {
	w := newBareWorld(t)
	write(t, w.alpha, "a.txt", "a\n")

	beforePublish = func() { panic("cut short") }

	t.Cleanup(func() { beforePublish = func() {} })

	assert.Panics(t, func() { w.seed(w.alpha) })

	beforePublish = func() {}

	assert.True(t, seeded(t, w.alpha))
	assert.Len(t, state(t, w.alpha).Pending, 1)

	w.seed(w.beta)
	w.settle()
	assert.Equal(t, "a\n", read(t, w.beta, "a.txt"))
	assert.Equal(t, 1, puts(t, w.alpha, "a.txt"))
}

// Both nodes seed, either first: the second's beat touches nothing until its own seed, whose dry run lists what it would write,
// publish and keep as a conflict copy; then a path both hold with other content keeps the first node's version.
func TestBothNodesSeedInEitherOrder(t *testing.T) {
	for _, firstName := range []string{"alpha", "beta"} {
		t.Run(firstName+" first", func(t *testing.T) {
			w := newBareWorld(t)
			first, second := w.alpha, w.beta

			if firstName == "beta" {
				first, second = w.beta, w.alpha
			}

			write(t, first, "one.txt", "first's own\n")
			write(t, first, "same.txt", "same\n")
			write(t, first, "both.txt", "first's\n")
			write(t, second, "two.txt", "second's own\n")
			write(t, second, "same.txt", "same\n")
			write(t, second, "both.txt", "second's\n")

			w.seed(first)
			w.refresh(first) // hands it to home
			w.refresh(first) // and takes the revision back

			require.ErrorIs(t, w.beatErr(second), ErrSeedFirst)
			assert.ElementsMatch(t, []string{"two.txt", "same.txt", "both.txt"}, files(t, second), "the beat wrote nothing here")
			assert.Equal(t, "second's\n", read(t, second, "both.txt"))

			cfg := w.cfg(second)
			cfg.Seed, cfg.Dry = true, true

			rep, err := Sync(cfg)
			require.NoError(t, err)
			assert.Equal(t, []string{"both.txt", "one.txt"}, rep.Wrote, "both.txt takes the first node's version")
			assert.Equal(t, []Change{{Path: "two.txt", Action: space.ActionPut, Size: 13}}, rep.Queued)
			require.Len(t, rep.Conflicts, 1)
			assert.Equal(t, "both.txt", rep.Conflicts[0].Path)
			assert.ElementsMatch(t, []string{"two.txt", "same.txt", "both.txt"}, files(t, second), "the dry seed wrote nothing")

			w.seed(second)
			w.settle()

			for _, n := range []*node{first, second} {
				assert.Equal(t, "first's own\n", read(t, n, "one.txt"))
				assert.Equal(t, "second's own\n", read(t, n, "two.txt"))
				assert.Equal(t, "same\n", read(t, n, "same.txt"))
				assert.Equal(t, "first's\n", read(t, n, "both.txt"))
			}

			conflicts := state(t, second).Conflicts
			require.Len(t, conflicts, 1)
			assert.Equal(t, "second's\n", read(t, second, conflicts[0].Copy))
			assert.Equal(t, 1, puts(t, first, "same.txt"))
		})
	}
}

// A node that synced the folder before the seed came first, with a state file of that build, goes on syncing on the beat.
func TestANodeThatSyncedBeforeIsNotHeld(t *testing.T) {
	w := newBareWorld(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(w.alpha.state), 0o700))
	require.NoError(t, os.WriteFile(w.alpha.state, []byte(`{"v": 1, "agreed": {}, "synced": "2026-12-01T10:00:00Z"}`+"\n"), 0o600))
	write(t, w.alpha, "a.txt", "a\n")

	rep := w.beat(w.alpha)
	assert.Equal(t, []Change{{Path: "a.txt", Action: space.ActionPut, Size: 2}}, rep.Queued)
}
