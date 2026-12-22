package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/onboarding"
	"github.com/stretchr/testify/require"
)

func TestTemplatesLoadAndNeverReplaceAnExistingDirectory(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	help, err := zmHelp(t, "--help")
	require.NoError(t, err)
	require.Contains(t, help, "zmina demo")
	require.Contains(t, help, "zmina template list")
	dir := t.TempDir()
	missing := filepath.Join(dir, "no-selected-crew")
	raw, _, err := zm(t, missing, "template", "list", "--json")
	require.NoError(t, err)
	var all []onboarding.Scenario
	require.NoError(t, json.Unmarshal([]byte(raw), &all))
	require.Len(t, all, 3)
	for _, sample := range all {
		dst := filepath.Join(dir, sample.Name+" sample")
		name := "sample-" + sample.Name
		out, _, err := zm(t, missing, "template", "new", sample.Name, dst, "--name", name)
		require.NoError(t, err)
		require.Contains(t, out, "work ls --all")
		file := filepath.Join(dst, "crew.yaml")
		require.Contains(t, out, "\n  cd '")
		require.Contains(t, out, "/"+sample.Name+" sample'\n")
		c, err := crew.LoadFileStrict(file)
		require.NoError(t, err)
		require.Empty(t, c.Warnings)
		require.Equal(t, name, c.Name)
		require.Equal(t, name+"-", c.Prefix)
		require.True(t, c.Spare)
		require.Len(t, c.Roles, 3)
		real, err := filepath.EvalSymlinks(dst)
		require.NoError(t, err)
		workDir, err := filepath.EvalSymlinks(c.Dir)
		require.NoError(t, err)
		require.Equal(t, filepath.Join(real, "work"), workDir)
		require.Equal(t, filepath.Join(real, "namespace"), c.Namespace)
		entries, err := os.ReadDir(c.Namespace)
		require.NoError(t, err)
		require.Empty(t, entries)
		require.Equal(t, crew.KeepAlways, c.Roles[c.Dispatcher].Keep)
		seen := map[string]bool{}
		for key, role := range c.Roles {
			if key != c.Dispatcher {
				require.Equal(t, crew.KeepManual, role.Keep)
			}
			require.NotEmpty(t, role.About)
			require.Contains(t, role.Boot, "../agents/"+key+"/AGENT.md")
			require.False(t, seen[role.About] || seen[role.Boot])
			seen[role.About], seen[role.Boot] = true, true
			doc, err := os.ReadFile(filepath.Join(c.Agents, key, "AGENT.md"))
			require.NoError(t, err)
			require.Contains(t, string(doc), sample.Check)
		}
		_, _, err = zm(t, file, "work", "ls", "--all")
		require.NoError(t, err)
		_, _, err = zm(t, missing, "template", "new", "research", dst)
		require.ErrorIs(t, err, os.ErrExist)
		again, err := crew.LoadFileStrict(file)
		require.NoError(t, err)
		require.Equal(t, name, again.Name)
	}
	require.NoDirExists(t, missing)
}
