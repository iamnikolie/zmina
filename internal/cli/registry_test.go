package cli

import (
	"bytes"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A root's commands all run over the one App of that root; two roots never share one, so their flags stay apart.
func TestEveryCommandOfARootRunsOverItsOwnApp(t *testing.T) {
	var r Registry

	seen := map[string]*App{}

	for _, name := range []string{"one", "two"} {
		r.Add(GroupSetup, func(a *App) *cobra.Command {
			return &cobra.Command{Use: name, RunE: func(*cobra.Command, []string) error {
				seen[name] = a

				return nil
			}}
		})
	}

	root := func(crewFile string, args ...string) *App {
		var out bytes.Buffer

		a := &App{Out: &out, Err: &out}
		c := &cobra.Command{Use: "zmina"}
		Bind(c, a)
		AddGroups(c)
		require.NoError(t, AddTo(c, a, r.Commands()))
		c.SetArgs(append([]string{"--crew", crewFile}, args...))
		require.NoError(t, c.Execute())

		return a
	}

	first := root("first.yaml", "one")
	assert.Same(t, first, seen["one"])
	assert.Equal(t, "first.yaml", first.CrewFile)
	assert.Equal(t, "one", first.Verb)

	second := root("second.yaml", "two")
	assert.Same(t, second, seen["two"])
	assert.NotSame(t, first, second)
	assert.Equal(t, "first.yaml", first.CrewFile, "the second root's flags are its own")
	assert.Equal(t, "second.yaml", second.CrewFile)
}

// Two areas that register one name fail when the root is built, never leaving cobra to pick one.
func TestTwoCommandsOfOneNameFail(t *testing.T) {
	var r Registry

	for range 2 {
		r.Add(GroupSetup, func(*App) *cobra.Command { return &cobra.Command{Use: "same"} })
	}

	root := &cobra.Command{Use: "zmina"}
	AddGroups(root)
	err := AddTo(root, &App{}, r.Commands())
	require.ErrorContains(t, err, "two commands named same")
}

// The plumbing a hook runs is known by its name, and the SessionStart hook's brief by its flag.
func TestIsHookRun(t *testing.T) {
	assert.True(t, IsHookRun(&cobra.Command{Use: "_read-guard"}))
	assert.False(t, IsHookRun(&cobra.Command{Use: "read"}))

	unacked := &cobra.Command{Use: "unacked"}
	unacked.Flags().Bool("brief", false, "")
	assert.False(t, IsHookRun(unacked))
	require.NoError(t, unacked.Flags().Set("brief", "true"))
	assert.True(t, IsHookRun(unacked))
}
