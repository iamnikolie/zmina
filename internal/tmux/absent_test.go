package tmux

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A server that died under the question is as gone as one that never ran; a failure to ask is not.
func TestAbsent(t *testing.T) {
	for _, msg := range []string{
		"tmux: no server running on /tmp/tmux-501/zmina",
		"tmux: server exited unexpectedly",
		"tmux: can't find session: =alex",
		"tmux: error connecting to /tmp/tmux-501/zmina (No such file or directory)",
	} {
		assert.True(t, absent(errors.New(msg)), msg)
	}

	for _, msg := range []string{"tmux: exit status 1", "tmux: open terminal failed: not a terminal", "context deadline exceeded"} {
		assert.False(t, absent(errors.New(msg)), msg)
	}
}
