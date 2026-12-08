package tmux

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A look sees each session as Probe, Attached and Capture would, in one list-panes and a capture each: a live role with
// a second window, a dead one, and a session that is not there.
func TestLookSeesWhatEachReadWould(t *testing.T) {
	c := server(t)
	c.Owner = "acme"

	require.NoError(t, c.Start("r", t.TempDir(), nil, []string{"cat"}))
	require.NoError(t, c.Type("r", "hello there"))
	eventually(t, func() bool { out, _ := c.Capture("r", 10); return strings.Count(out, "hello there") == 2 })

	// A second window, current: the role's own pane is still the one seen.
	_, err := c.run("new-window", "-t", "=r:", "--", "sleep", "30")
	require.NoError(t, err)

	require.NoError(t, c.Start("gone", t.TempDir(), nil, []string{"sh", "-c", "echo last words; exit 3"}))
	eventually(t, func() bool { return c.Dead("gone") })

	look, err := c.Look()
	require.NoError(t, err)
	assert.Len(t, look.Panes, 2)

	for _, name := range []string{"r", "gone"} {
		seen, ok := look.Panes[name]
		require.True(t, ok, name)

		p, err := c.Probe(name)
		require.NoError(t, err)
		assert.Equal(t, p, seen.Pane, name)

		attached, err := c.Attached(name)
		require.NoError(t, err)
		assert.Equal(t, attached, seen.Attached, name)

		for _, n := range []int{3, 30, LookLines} {
			want, err := c.Capture(name, n)
			require.NoError(t, err)

			got, ok := seen.Capture(n)
			require.True(t, ok)
			assert.Equal(t, want, got, "%s, %d lines", name, n)
		}

		_, ok = seen.Capture(LookLines + 1)
		assert.False(t, ok, "a longer screen than the look keeps is asked for")
	}

	assert.True(t, look.Panes["r"].Pane.Kept, "Start tagged it with this crew's owner")
	assert.Contains(t, look.Panes["gone"].Screen, "last words")

	// The input line by the pane's id is the input line by the session's name.
	d1, s1, ok1, err1 := c.Input("r")
	d2, s2, ok2, err2 := c.InputPane(look.Panes["r"].Pane.ID)
	assert.Equal(t, []any{d1, s1, ok1, err1}, []any{d2, s2, ok2, err2})
}

// A server that is not running is a look with no session in it, not a failure.
func TestLookOfNoServerIsEmpty(t *testing.T) {
	c := server(t)

	look, err := c.Look()
	require.NoError(t, err)
	assert.Empty(t, look.Panes)
}
