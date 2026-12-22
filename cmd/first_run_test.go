package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/testgit"
)

// A new reader is told what zmina up will ask for: the crew file in git.
func TestInitSaysTheCrewFileGoesIntoGitFirst(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	out, _, err := zm(t, filepath.Join(home, ".zmina", "crew.yaml"), "init")
	require.NoError(t, err)
	assert.Contains(t, out, "\n  git init ~/zmina-crew\n  zmina crew source ~/zmina-crew/crew.yaml\n")

	other := filepath.Join(home, "it's mine", "crew.yaml")
	out, _, err = zm(t, other, "init")
	require.NoError(t, err)
	assert.Contains(t, out, `it'"'"'s mine/crew.yaml' crew source ~/zmina-crew/crew.yaml`)

	repo := filepath.Join(home, "repo")
	require.NoError(t, os.Mkdir(repo, 0o755))
	testgit.Run(t, repo, "init", "-q", "-b", "main")
	out, _, err = zm(t, filepath.Join(repo, "crew.yaml"), "init")
	require.NoError(t, err)
	assert.Contains(t, out, "before zmina up: commit the crew file")
	assert.NotContains(t, out, "git init")
}

func TestShowOfAWorkNamesItsCommand(t *testing.T) {
	_, _, err := zm(t, testCrew(t, "  dev: {}\n"), "show", "w-012")
	require.ErrorContains(t, err, "zmina work show W-12")
}
