package cmd

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Every beat and doctor check the code calls by name, and every step of the beat's order, is one an area registers:
// App.Beat and App.Check skip a name they do not know, so a misspelt one would run nothing.
func TestEveryBeatAndCheckCalledIsRegistered(t *testing.T) {
	call := regexp.MustCompile(`\.(Beat|Check)\("([a-z-]+)"`)

	var files []string

	for _, dir := range []string{".", "../internal/cli"} {
		require.NoError(t, filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(path, ".go") {
				files = append(files, path)
			}

			return err
		}))
	}

	seen := 0

	for _, f := range files {
		raw, err := os.ReadFile(f)
		require.NoError(t, err)

		for _, m := range call.FindAllStringSubmatch(string(raw), -1) {
			seen++

			switch m[1] {
			case "Beat":
				assert.True(t, composition.HasBeat(m[2]), "%s calls the beat %q", f, m[2])
			case "Check":
				assert.True(t, composition.HasCheck(m[2]), "%s calls the doctor check %q", f, m[2])
			}
		}
	}

	assert.NotZero(t, seen, "the calls are found")

	for _, step := range beatOrder {
		assert.True(t, composition.HasBeat(step.Name), "the beat's order names %q", step.Name)
	}
}
