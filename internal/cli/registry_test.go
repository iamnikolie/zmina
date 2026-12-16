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

func TestChildCannotShadowSiblingAlias(t *testing.T) {
	parent := &cobra.Command{Use: "task"}
	parent.AddCommand(&cobra.Command{Use: "list", Aliases: []string{"ls"}})
	root := &cobra.Command{Use: "zmina"}
	root.AddCommand(parent)
	var r Registry
	r.AddUnder("task", func(*App) *cobra.Command { return &cobra.Command{Use: "ls"} })
	require.ErrorContains(t, AddTo(root, &App{}, r.Commands()), "two commands named ls under zmina task")
}

// A command registered under a parent is added to that parent alone, never to the root; a second one of its word fails.
func TestACommandUnderAParentHangsThereOnly(t *testing.T) {
	var r Registry

	leaf := func(name string) func(*App) *cobra.Command {
		return func(*App) *cobra.Command { return &cobra.Command{Use: name} }
	}
	r.Add(GroupSetup, leaf("top"))
	r.AddUnder("sys", leaf("sim"))

	a := &App{}
	root := &cobra.Command{Use: "zmina"}
	AddGroups(root)
	sys := &cobra.Command{Use: "sys"}
	root.AddCommand(sys)

	require.NoError(t, AddTo(root, a, r.Commands()))

	var top, under []string
	for _, c := range root.Commands() {
		top = append(top, c.Name())
	}

	for _, c := range sys.Commands() {
		under = append(under, c.Name())
	}

	assert.ElementsMatch(t, []string{"sys", "top"}, top)
	assert.Equal(t, []string{"sim"}, under)

	r.AddUnder("sys", leaf("sim"))
	another := &cobra.Command{Use: "zmina"}
	another.AddCommand(&cobra.Command{Use: "sys"})
	assert.ErrorContains(t, AddTo(another, a, r.Commands()), "two commands named sim")
	assert.ErrorContains(t, AddTo(&cobra.Command{Use: "zmina"}, a, r.Commands()), "no parent command named sys")
}

func TestIsHookRun(t *testing.T) {
	assert.True(t, IsHookRun(&cobra.Command{Use: "_read-guard"}))
	assert.False(t, IsHookRun(&cobra.Command{Use: "read"}))

	unacked := &cobra.Command{Use: "unacked"}
	unacked.Flags().Bool("brief", false, "")
	assert.False(t, IsHookRun(unacked))
	require.NoError(t, unacked.Flags().Set("brief", "true"))
	assert.True(t, IsHookRun(unacked))
}
