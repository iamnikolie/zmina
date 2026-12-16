//go:build slow

// The copy of a pasted image to the far node, ended at its deadline while the command line it ran still holds the pipes:
// real processes and a wait on real time, which a loaded machine may stretch (see AGENTS.md, the slow tag).

package meshing

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli/clitest"

	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A --cmd address runs through sh -c, and what the command line starts may outlive the shell and keep the output open: the
// copy still ends at its deadline, the terminal's input not kept waiting for what the line left running.
func TestPasteUploadEndsAtItsDeadlineWhateverTheCommandLineStarted(t *testing.T) {
	far := filepath.Join(t.TempDir(), "far")
	require.NoError(t, os.WriteFile(far, []byte("#!/bin/sh\nsleep 6\necho /srv/x/data.png\n"), 0o700))

	old := pasteUploadTimeout
	pasteUploadTimeout = 300 * time.Millisecond

	t.Cleanup(func() { pasteUploadTimeout = old })

	to := &pasteTarget{node: "node-b", addr: mesh.Addr{Cmd: far}, role: "alex"}
	start := time.Now()

	_, err := to.upload(context.Background(), "/x/Screenshot.png", clitest.TinyPNG(t))

	took := time.Since(start)

	require.ErrorContains(t, err, "node-b did not answer in")
	assert.Less(t, took, 2*time.Second, "the sleep the command line started was not waited for")
}
