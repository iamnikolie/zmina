package bridge

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/registry"
)

func TestInboxPostTakeDelivered(t *testing.T) {
	dir := InboxDir(t.TempDir(), "zm-dev")
	require.NoError(t, OpenInbox(dir))
	s := &registry.Session{Inbox: dir}

	assert.True(t, Inbox{}.Usable(s))
	assert.False(t, Inbox{}.Usable(&registry.Session{}))

	reserved, err := Inbox{}.NewPostID()
	require.NoError(t, err)
	a, err := Inbox{}.PostWithID("", s, "first", reserved)
	require.Equal(t, reserved, a)
	require.NoError(t, err)
	b, err := Inbox{}.Post("", s, "second")
	require.NoError(t, err)

	l, path, err := NextLine(dir)
	require.NoError(t, err)
	require.NotNil(t, l)
	assert.Equal(t, "first", l.Text, "oldest first")

	ok, err := Inbox{}.Delivered(dir, "", a)
	require.NoError(t, err)
	assert.False(t, ok)

	require.NoError(t, Take(dir, path, l.ID))
	ok, err = Inbox{}.Delivered(dir, "", a)
	require.NoError(t, err)
	assert.True(t, ok)

	l, _, err = NextLine(dir)
	require.NoError(t, err)
	assert.Equal(t, b, l.ID)

	_, err = Inbox{}.Post("", &registry.Session{}, "x")
	require.Error(t, err)
}

func TestInboxSetsABrokenFileAside(t *testing.T) {
	dir := InboxDir(t.TempDir(), "zm-dev")
	require.NoError(t, OpenInbox(dir))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "1-x.line"), []byte("not json"), 0o600))

	l, _, err := NextLine(dir)
	require.NoError(t, err)
	assert.Nil(t, l)
	assert.FileExists(t, filepath.Join(dir, "1-x.line.broken"))
}

func TestInboxWaitingUntilTaken(t *testing.T) {
	dir := InboxDir(t.TempDir(), "zm-dev")
	require.NoError(t, OpenInbox(dir))

	id, err := Inbox{}.Post("", &registry.Session{Inbox: dir}, "first")
	require.NoError(t, err)

	assert.True(t, Inbox{}.Waiting(dir, id))
	assert.False(t, Inbox{}.Waiting(dir, "0000000000000000"), "another line")
	assert.False(t, Inbox{}.Waiting(dir, ""))
	assert.False(t, Inbox{}.Waiting("", id))
	assert.False(t, Inbox{}.Waiting(dir, "*"), "an id is no pattern")
	assert.False(t, Inbox{}.Waiting(dir, "../"+id))

	l, path, err := NextLine(dir)
	require.NoError(t, err)
	require.NoError(t, Take(dir, path, l.ID))
	assert.False(t, Inbox{}.Waiting(dir, id), "taken")
}

func TestInboxWithdraw(t *testing.T) {
	dir := InboxDir(t.TempDir(), "zm-dev")
	require.NoError(t, OpenInbox(dir))
	s := &registry.Session{Inbox: dir}

	id, err := Inbox{}.Post("", s, "first")
	require.NoError(t, err)
	other, err := Inbox{}.Post("", s, "second")
	require.NoError(t, err)

	assert.False(t, Inbox{}.Withdraw(dir, ""))
	assert.False(t, Inbox{}.Withdraw("", id))
	assert.False(t, Inbox{}.Withdraw(dir, "*"), "an id is no pattern")
	assert.False(t, Inbox{}.Withdraw(dir, "../"+id))
	assert.True(t, Inbox{}.Waiting(dir, id), "none of that touched it")

	assert.True(t, Inbox{}.Withdraw(dir, id))
	assert.False(t, Inbox{}.Waiting(dir, id))
	assert.False(t, Inbox{}.Withdraw(dir, id), "once")
	assert.True(t, Inbox{}.Waiting(dir, other), "another line is left")

	l, _, err := NextLine(dir)
	require.NoError(t, err)
	require.NotNil(t, l)
	assert.Equal(t, "second", l.Text, "the bridge never sees the withdrawn line")

	// A line the bridge already started a turn with (its taken mark is there) is not touched, whatever file is left.
	files, _ := filepath.Glob(filepath.Join(dir, "*-"+other+".line"))
	require.Len(t, files, 1)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "taken", other), nil, 0o600))
	assert.False(t, Inbox{}.Withdraw(dir, other))

	_, err = os.Stat(files[0])
	assert.NoError(t, err, "its file stays")
}
