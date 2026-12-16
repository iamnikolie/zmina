package cmd

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/host"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/spf13/cobra"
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

	scheduled := map[string]bool{}
	for _, step := range beatOrder {
		assert.False(t, scheduled[step.Name], "duplicate beat step %q", step.Name)
		scheduled[step.Name] = true
		assert.True(t, composition.HasBeat(step.Name), "the beat's order names %q", step.Name)
	}
	for _, area := range areas {
		for _, beat := range area.Beats() {
			// Plugin delivery runs separately in a detached process.
			if beat.Name != "deliver" {
				assert.True(t, scheduled[beat.Name], "unscheduled beat %q", beat.Name)
			}
		}
	}
}

func TestRunAndCopyKeepTheirOwnBeatOrder(t *testing.T) {
	first := Wire(&cli.App{})
	second := Wire(&cli.App{})
	original := second.BeatOrder[0]
	first.BeatOrder[0].Name = "first"
	require.Equal(t, original, second.BeatOrder[0])
	require.Equal(t, original, Wire(&cli.App{}).BeatOrder[0])
	var seen *cli.App
	first.Compose = func(a *cli.App, _ *shift.Shift) { seen = a }
	copyRun := first.Copy()
	copyRun.BeatOrder[0].Name = "copy"
	require.Equal(t, "first", first.BeatOrder[0].Name)
	copyRun.Compose(copyRun, &shift.Shift{})
	require.Same(t, copyRun, seen)
}

func TestTickRunsRetentionAndDiskChecks(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	c := mustCrew(t, file)
	writeCards(t, file, "dev", shift.Card{ID: "in-000000000001", Closed: &shift.CardClosed{At: time.Now().Add(-8 * 24 * time.Hour), How: shift.ClosedLanded}})
	require.Len(t, shift.ReadCards(c.Layout(), "dev"), 1)
	keep := host.DiskFree
	t.Cleanup(func() { host.DiskFree = keep })
	host.DiskFree = func(string) (host.DiskSpace, error) {
		return host.DiskSpace{Free: 50 << 20, Total: 100 << 30, ID: "test"}, nil
	}
	_, _, err := zm(t, file, "tick")
	require.NoError(t, err)
	assert.Empty(t, shift.ReadCards(c.Layout(), "dev"))
	assert.FileExists(t, filepath.Join(c.StateDir(), "retention.json"))
	assert.Contains(t, string(mustRead(t, c.Layout().Events())), `"event":"disk-low"`)
}

func TestAreaCommandsCannotShadowOldNames(t *testing.T) {
	for _, name := range []string{"tick", "move", "start"} {
		t.Run(name, func(t *testing.T) {
			var extra cli.Registry
			extra.Add(cli.GroupOwner, func(*cli.App) *cobra.Command { return &cobra.Command{Use: name} })
			root := &cobra.Command{Use: "zmina"}
			a := &app{App: &cli.App{}}
			require.PanicsWithError(t, "zmina: two commands named "+name+" under zmina", func() {
				a.addCommands(root, append([]*cli.Registry{&extra}, areas...))
			})
		})
	}
}
