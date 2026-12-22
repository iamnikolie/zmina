package cmd

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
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

// Every command the README and the examples name goes by its present name: an old one works, and tells the reader it moved.
func TestReadersDocsNameNoOldCommands(t *testing.T) {
	word := regexp.MustCompile("(?:^|[`(])zmina((?: --(?:crew|config) \\S+)?)((?: [a-z]+)+)")

	files := []string{"../README.md"}
	require.NoError(t, filepath.WalkDir("../examples", func(path string, d os.DirEntry, err error) error {
		if err == nil && filepath.Ext(path) == ".md" {
			files = append(files, path)
		}

		return err
	}))

	root := NewRoot(io.Discard, io.Discard)
	seen := 0

	for _, file := range files {
		raw, err := os.ReadFile(file)
		require.NoError(t, err)

		for _, line := range strings.Split(string(raw), "\n") {
			for _, m := range word.FindAllStringSubmatch(line, -1) {
				c, _, err := root.Find(strings.Fields(m[2]))
				if err != nil || c == root {
					continue // prose, or a crew's name
				}

				seen++
				assert.False(t, c.Hidden, "%s: %q is an old or hidden name: %s", file, m[0], c.Short)
			}
		}
	}

	assert.Greater(t, seen, 40)
}
