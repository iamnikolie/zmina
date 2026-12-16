package cmd

import (
	"github.com/iamnikolie/zmina/internal/cli"

	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUnknownCrewKeyWarnsOncePerVersion(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	raw := mustRead(t, file)
	first := append(append([]byte{}, raw...), []byte("no_such_key: 1\n")...)
	require.NoError(t, os.WriteFile(file, first, 0600))
	load := func() string {
		var errb bytes.Buffer
		a := &app{App: &cli.App{CrewFile: file, Err: &errb, Out: io.Discard}}
		_, e := a.LoadCrew()
		require.NoError(t, e)
		return errb.String()
	}
	assert.Contains(t, load(), "unknown key")
	for range 4 {
		assert.Empty(t, load(), "a fresh command must not repeat it")
	}
	require.NoError(t, os.WriteFile(file, append(raw, []byte("no_such_key: 2\n")...), 0600))
	assert.Contains(t, load(), "unknown key")
	assert.Empty(t, load())
	require.NoError(t, os.WriteFile(file, first, 0600))
	assert.Empty(t, load(), "same version already warned of")
	c, e := (&app{App: &cli.App{CrewFile: file, Err: io.Discard}}).LoadCrew()
	require.NoError(t, e)
	assert.NotEmpty(t, c.Warnings, "doctor and validation still have the warnings")
}

func TestNoiseClaimAcrossConcurrentCommands(t *testing.T) {
	dir := t.TempDir()
	var winners atomic.Int32
	var wg sync.WaitGroup
	for range 24 {
		wg.Go(func() {
			if cli.FirstNoiseNotice(dir, "test", "same") {
				winners.Add(1)
			}
		})
	}
	wg.Wait()
	assert.EqualValues(t, 1, winners.Load())
	assert.True(t, cli.FirstNoiseNotice(dir, "test", "other"))
}

func TestTickLinesFoldAcrossCommands(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "crew.yaml")
	var out bytes.Buffer
	for range 34 {
		a := &app{App: &cli.App{CrewFile: file, Out: &out}}
		a.printTick([]string{"same failure"})
	}
	// Original plus powers 1,2,4,8,16,32, rather than 34 full lines.
	assert.Equal(t, 7, strings.Count(out.String(), "\n"))
	assert.Contains(t, out.String(), "previous line repeated 32 times: same failure")
	out.Reset()
	(&app{App: &cli.App{CrewFile: file, Out: &out}}).printTick([]string{"recovered"})
	assert.Contains(t, out.String(), "previous line repeated 33 times: same failure")
	assert.Contains(t, out.String(), "recovered")
	out.Reset()
	(&app{App: &cli.App{CrewFile: file, Out: &out}}).printTick([]string{"same failure"})
	assert.Contains(t, out.String(), "same failure")
	assert.NotContains(t, out.String(), "repeated")
}

func TestTickCommandFoldsRepeatedErrorsWithoutHidingFailure(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	require.NoError(t, os.WriteFile(file, []byte("roles: [broken\n"), 0600))
	var lines strings.Builder
	for range 21 {
		_, stderr, err := zm(t, file, "tick")
		require.Error(t, err, "folding never turns a failure into success")
		lines.WriteString(stderr)
	}
	assert.Equal(t, 6, strings.Count(lines.String(), "\n"), lines.String())
	assert.Contains(t, lines.String(), "previous line repeated 16 times: Error:")
}
