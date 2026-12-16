package meshing

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/iamnikolie/zmina/internal/cli/clitest"

	"github.com/iamnikolie/zmina/internal/chat"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFarPastePath(t *testing.T) {
	got, err := farPastePath("note from the far shell\n/srv/x/chat-files/h/i/data.png\n")
	require.NoError(t, err)
	assert.Equal(t, "/srv/x/chat-files/h/i/data.png", got)

	for _, out := range []string{"", "\n", "relative/data.png", "/a/\x1b[2Jb.png", "ok\n"} {
		_, err = farPastePath(out)
		assert.Error(t, err, "%q", out)
	}
}

func TestPasteExplainsWhyAnImageWasNotTaken(t *testing.T) {
	to := &pasteTarget{node: "node-b"}
	boom := errors.New("exit status 1")

	assert.EqualError(t, to.explain(boom, "Error: unknown command \"_paste-put\" for \"zmina\"\nRun 'zmina --help'"),
		"zmina on node-b is too old to take pasted images: update it there")
	assert.EqualError(t, to.explain(boom, "Error: image is over 8 MiB\n"), "image is over 8 MiB")
	assert.EqualError(t, to.explain(boom, ""), "exit status 1")
}

// What is told to upload is checked before any command runs, whoever asks.
func TestPasteUploadChecksTheBytesBeforeRunningAnything(t *testing.T) {
	dir := t.TempDir()
	ran := filepath.Join(dir, "ran")
	far := filepath.Join(dir, "far")
	require.NoError(t, os.WriteFile(far, []byte("#!/bin/sh\ncat > "+ran+"\necho /srv/x/data.png\n"), 0o700))

	to := &pasteTarget{node: "node-b", addr: mesh.Addr{Cmd: far}, role: "alex"}

	for name, data := range map[string][]byte{
		"text":  []byte("hello"),
		"empty": nil,
		"huge":  append(clitest.TinyPNG(t), make([]byte, chat.MaxFileBytes)...),
	} {
		_, err := to.upload(context.Background(), "/x/Screenshot.png", data)
		require.Error(t, err, name)
		assert.NoFileExists(t, ran, name)
	}

	path, err := to.upload(context.Background(), "/x/Screenshot.png", clitest.TinyPNG(t))
	require.NoError(t, err)
	assert.Equal(t, "/srv/x/data.png", path)
	assert.Equal(t, clitest.TinyPNG(t), clitest.MustRead(t, ran))
}
