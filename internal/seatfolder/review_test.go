package seatfolder

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/space"
)

func journaled(t *testing.T, n *node) []space.Entry {
	t.Helper()

	l, err := n.sp.Journal().List()
	require.NoError(t, err)

	return l
}

// A folder gone (renamed away, its volume not mounted) is no removal of its files: the sync stops and says why, nothing is
// published, the other node keeps every file; once the folder is back, the sync goes on as if it never left.
func TestAFolderGoneIsNoRemoval(t *testing.T) {
	w := newWorld(t)
	write(t, w.alpha, "a.txt", "a\n")
	write(t, w.alpha, "sub/b.txt", "b\n")
	w.settle()

	away := w.alpha.folder + ".away"
	require.NoError(t, os.Rename(w.alpha.folder, away))

	_, err := Sync(w.cfg(w.alpha))
	require.ErrorIs(t, err, ErrFolderGone)
	assert.Empty(t, journaled(t, w.alpha))
	assert.Contains(t, state(t, w.alpha).Err, "is not there")
	assert.Len(t, state(t, w.alpha).Agreed, 2, "nothing agreed is forgotten")

	w.refresh(w.alpha)
	w.beat(w.beta)
	assert.Equal(t, []string{"a.txt", "sub/b.txt"}, files(t, w.beta))

	require.NoError(t, os.Rename(away, w.alpha.folder))
	w.settle()
	assert.Equal(t, []string{"a.txt", "sub/b.txt"}, files(t, w.beta))
	assert.Empty(t, state(t, w.alpha).Err)
}

// A folder in the folder that does not read is no removal of what it holds: the sync stops until it reads.
func TestAnUnreadableFolderIsNoRemoval(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a folder of mode 000")
	}

	w := newWorld(t)
	write(t, w.alpha, "a.txt", "a\n")
	write(t, w.alpha, "sub/b.txt", "b\n")
	w.settle()

	sub := filepath.Join(w.alpha.folder, "sub")
	require.NoError(t, os.Chmod(sub, 0o000))
	t.Cleanup(func() { _ = os.Chmod(sub, 0o755) })

	_, err := Sync(w.cfg(w.alpha))
	require.ErrorIs(t, err, ErrFolderGone)
	assert.Empty(t, journaled(t, w.alpha))

	require.NoError(t, os.Chmod(sub, 0o755))
	w.settle()
	assert.Equal(t, []string{"a.txt", "sub/b.txt"}, files(t, w.beta))
}

// More than half of the agreed files gone at once is held, never published as removals, and said; the owner's --allow-removals
// publishes them. A few removals among many go as always.
func TestAMassRemovalIsHeld(t *testing.T) {
	w := newWorld(t)
	for _, n := range []string{"a", "b", "c", "d", "e", "f"} {
		write(t, w.alpha, n+".txt", n+"\n")
	}

	w.settle()

	require.NoError(t, os.Remove(filepath.Join(w.alpha.folder, "a.txt")))

	rep := w.sync(w.alpha)
	assert.Equal(t, []Change{{Path: "a.txt", Action: space.ActionRm}}, rep.Queued, "one of six goes")
	assert.Empty(t, rep.Guard)
	w.settle()

	for _, n := range []string{"b", "c", "d", "e"} {
		require.NoError(t, os.Remove(filepath.Join(w.alpha.folder, n+".txt")))
	}

	rep = w.sync(w.alpha)
	assert.Empty(t, rep.Queued)
	assert.Contains(t, rep.Guard, "4 of the 5 files agreed are gone from the folder at once")
	assert.Contains(t, state(t, w.alpha).Guard, "--allow-removals")
	assert.Empty(t, w.sync(w.alpha).Queued)

	w.settle()
	assert.Len(t, files(t, w.beta), 5, "beta keeps them")

	cfg := w.cfg(w.alpha)
	cfg.AllowRemovals = true
	rep, err := Sync(cfg)
	require.NoError(t, err)
	assert.Len(t, rep.Queued, 4)
	assert.Empty(t, state(t, w.alpha).Guard)

	w.settle()
	assert.Equal(t, []string{"f.txt"}, files(t, w.beta))
}

// A folder folder_skip names is left out whole on both sides: what is under it is neither published nor removed, here or there.
func TestASkippedFolderIsNeitherPublishedNorRemoved(t *testing.T) {
	w := newWorld(t)
	write(t, w.alpha, "cache/x.txt", "x\n")
	write(t, w.alpha, "keep.txt", "k\n")
	w.settle()
	require.Equal(t, []string{"cache/x.txt", "keep.txt"}, files(t, w.beta))

	w.skip = []string{"cache"}
	write(t, w.alpha, "cache/y.txt", "y\n")

	rep := w.sync(w.alpha)
	assert.Empty(t, rep.Queued)
	assert.Empty(t, journaled(t, w.alpha))

	rep = w.beat(w.beta)
	assert.Empty(t, rep.Deleted)
	assert.Empty(t, rep.Queued)

	w.settle()
	assert.Equal(t, []string{"cache/x.txt", "keep.txt"}, files(t, w.beta))
	assert.Equal(t, []string{"cache/x.txt", "cache/y.txt", "keep.txt"}, files(t, w.alpha))
}

// A publication is based on the revision the sync decided on: a refresh between the decision and the publication that brings
// another node's edit makes home see the conflict, so the edit that landed first is never overwritten.
func TestAPublicationIsBasedOnTheRevisionDecidedOn(t *testing.T) {
	w := newWorld(t)
	write(t, w.alpha, "n.md", "v1\n")
	w.settle()

	write(t, w.beta, "n.md", "beta's v2\n")
	w.beat(w.beta)
	w.beat(w.beta)

	write(t, w.alpha, "n.md", "alpha's v2\n")

	beforePublish = func() { w.refresh(w.alpha) }
	t.Cleanup(func() { beforePublish = func() {} })

	rep := w.sync(w.alpha)
	require.Len(t, rep.Queued, 1, "decided on the copy before beta's edit: only alpha changed it")

	beforePublish = func() {}

	w.settle()

	assert.Equal(t, "beta's v2\n", read(t, w.beta, "n.md"), "beta's edit landed first and is never replaced")
	assert.Equal(t, "beta's v2\n", read(t, w.alpha, "n.md"))

	conflicts := state(t, w.alpha).Conflicts
	require.Len(t, conflicts, 1)
	assert.Equal(t, "alpha's v2\n", read(t, w.alpha, conflicts[0].Copy))
}

// A same-size edit whose modification time is set back (cp -p, rsync -t) is seen: the change time and the inode say it.
func TestASameSizeEditWithItsTimeKeptIsSeen(t *testing.T) {
	w := newWorld(t)
	write(t, w.alpha, "a.txt", "aaaa\n")
	w.settle()

	p := filepath.Join(w.alpha.folder, "a.txt")
	fi, err := os.Stat(p)
	require.NoError(t, err)

	time.Sleep(10 * time.Millisecond)
	require.NoError(t, os.WriteFile(p, []byte("bbbb\n"), 0o644))
	require.NoError(t, os.Chtimes(p, fi.ModTime(), fi.ModTime()))

	rep := w.sync(w.alpha)
	assert.Equal(t, []Change{{Path: "a.txt", Action: space.ActionPut, Size: 5}}, rep.Queued)

	w.settle()
	assert.Equal(t, "bbbb\n", read(t, w.beta, "a.txt"))
}

// A file of the space that cannot be written here (a folder where it goes) is held with why, said once, and gives the bound
// back: the files after it still come in the same sync.
func TestAFileThatCannotBeWrittenIsHeld(t *testing.T) {
	w := newWorld(t)
	write(t, w.alpha, "d.txt", "d\n")
	write(t, w.alpha, "e.txt", "e\n")
	w.beat(w.alpha)
	w.beat(w.alpha)

	require.NoError(t, os.Mkdir(filepath.Join(w.beta.folder, "d.txt"), 0o755))

	w.limit = Limit{Files: 1, Bytes: 1 << 20}
	rep := w.beat(w.beta)
	assert.Equal(t, []string{"e.txt"}, rep.Wrote, "the bound went to e.txt")
	require.Len(t, rep.Held, 1)
	assert.Equal(t, "d.txt", rep.Held[0].Path)
	assert.Equal(t, KindUnwritable, rep.Held[0].Kind)
	assert.Contains(t, rep.Held[0].Why, "a folder is where d.txt goes")

	assert.Empty(t, w.sync(w.beta).Held, "said once")
	assert.Equal(t, []string{"d.txt"}, state(t, w.beta).HeldOf(KindUnwritable))

	require.NoError(t, os.Remove(filepath.Join(w.beta.folder, "d.txt")))
	w.sync(w.beta)
	assert.Equal(t, "d\n", read(t, w.beta, "d.txt"))
	assert.Empty(t, state(t, w.beta).Held)
}

// A publication the journal took, whose step after failed, is queued all the same: the next sync does not queue it again.
func TestAPublicationJournaledBeforeAFailureIsQueuedOnce(t *testing.T) {
	w := newWorld(t)
	write(t, w.alpha, "a.txt", "a\n")

	publishOn = func(o space.Org, a space.Author, op space.Operation, blobs map[string][]byte, budget int64, base string) (space.Published, error) {
		pub, err := o.PublishOn(a, op, blobs, budget, base)
		if err == nil {
			err = errors.New("the usage does not read")
		}

		return pub, err
	}
	t.Cleanup(func() {
		publishOn = func(o space.Org, a space.Author, op space.Operation, blobs map[string][]byte, budget int64, base string) (space.Published, error) {
			return o.PublishOn(a, op, blobs, budget, base)
		}
	})

	rep := w.sync(w.alpha)
	assert.Len(t, rep.Queued, 1)
	assert.Empty(t, rep.Err)

	w.sync(w.alpha)
	assert.Len(t, journaled(t, w.alpha), 1)
}
