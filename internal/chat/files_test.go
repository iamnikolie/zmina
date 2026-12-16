package chat

import (
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFilesAreImmutableRoleScopedAndKeepOriginalBytes(t *testing.T) {
	store := FileStore{Dir: t.TempDir(), Role: "dev"}
	file := Upload{ID: "abcdefab-1234-1234-1234-123456789abc", Name: "example.pdf", Data: []byte("%PDF-1.7\x00\xff\n")}
	first, err := store.Put(file)
	require.NoError(t, err)
	repeated, err := store.Put(file)
	require.NoError(t, err)
	require.Equal(t, first, repeated)
	meta, path, err := store.Get(file.ID)
	require.NoError(t, err)
	require.Equal(t, first, meta)
	bytes, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, file.Data, bytes)
	file.Data = []byte("changed")
	_, err = store.Put(file)
	require.ErrorContains(t, err, "different content")
	_, _, err = (FileStore{Dir: store.Dir, Role: "other"}).Get(file.ID)
	require.Error(t, err)
	require.NoError(t, os.Remove(path))
	require.NoError(t, os.Symlink(filepath.Join(t.TempDir(), "outside"), path))
	_, _, err = store.Get(file.ID)
	require.Error(t, err)
}

func TestFilesRefuseTraversalControlCharactersAndOversize(t *testing.T) {
	store := FileStore{Dir: t.TempDir(), Role: "dev"}
	for _, name := range []string{"../secret", "/secret", "..", "a\\b", "a\nb", strings.Repeat("x", 241)} {
		_, err := store.Put(Upload{ID: "abcdefab-1234-1234-1234-123456789abc", Name: name})
		require.Error(t, err, name)
	}
	_, err := store.Put(Upload{ID: "../../escape", Name: "plain.txt"})
	require.Error(t, err)
	_, err = store.Put(Upload{ID: "abcdefab-1234-1234-1234-123456789abc", Name: "big.bin", Data: make([]byte, MaxFileBytes+1)})
	require.Error(t, err)
}

func TestPrunePastedRemovesOnlyOldPastedImagesOfTheRole(t *testing.T) {
	dir := t.TempDir()
	store := FileStore{Dir: dir, Role: "dev"}
	put := func(s FileStore, id, name string) string {
		meta, err := s.Put(Upload{ID: id, Name: name, Data: []byte("\x89PNG\r\n\x1a\nx")})
		require.NoError(t, err)

		return filepath.Dir(mustPath(t, s, meta.ID))
	}
	age := func(dir string, by time.Duration) {
		then := time.Now().Add(-by)
		require.NoError(t, os.Chtimes(dir, then, then))
	}

	oldPasted := put(store, "aaaaaaaaaaaaaaaa", PastePrefix+"1.png")
	newPasted := put(store, "bbbbbbbbbbbbbbbb", PastePrefix+"2.png")
	oldAttached := put(store, "cccccccccccccccc", "photo.png")
	oldOther := put(FileStore{Dir: dir, Role: "other"}, "dddddddddddddddd", PastePrefix+"3.png")

	for _, d := range []string{oldPasted, oldAttached, oldOther} {
		age(d, 30*24*time.Hour)
	}

	require.NoError(t, store.PrunePasted(time.Now().Add(-7*24*time.Hour)))

	require.NoDirExists(t, oldPasted, "an old pasted image goes")
	require.DirExists(t, newPasted, "a new one stays")
	require.DirExists(t, oldAttached, "what the owner attached in Chat is never pruned")
	require.DirExists(t, oldOther, "another role's is not this one's")

	// A store that has nothing yet is no error.
	require.NoError(t, (FileStore{Dir: t.TempDir(), Role: "dev"}).PrunePasted(time.Now()))
}

func mustPath(t *testing.T, s FileStore, id string) string {
	t.Helper()

	_, path, err := s.Get(id)
	require.NoError(t, err)

	return path
}
