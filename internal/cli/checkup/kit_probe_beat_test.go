package checkup

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
)

// A Claude Code release comes by itself, and until its kit probe ran doctor fails the crew. The beat starts the probe: once for a
// release, asking claude its release every half hour at most, and again some hours on while nothing was recorded. A release whose
// probe is recorded starts nothing more.
func TestKitProbeBeatProbesAReleaseNothingWasProbedOn(t *testing.T) {
	crewFile := probeCrew(t, probeTestRoles)
	dir := filepath.Dir(crewFile)

	var spawned [][]string

	beatAt := func(now time.Time) {
		a := over(&cli.App{CrewFile: crewFile, Out: io.Discard, Err: io.Discard, Spawn: func(args []string) error {
			spawned = append(spawned, args)

			return nil
		}})
		a.kitProbeBeat(now)
	}

	now := time.Now()

	beatAt(now)
	require.Len(t, spawned, 1, "no probe on the installed release: one is started")
	assert.Equal(t, []string{"--crew", crewFile, "kit", "probe"}, spawned[0])

	beatAt(now.Add(time.Minute))
	beatAt(now.Add(kitProbeLook + time.Minute))
	assert.Len(t, spawned, 1, "the same release is not probed again while the first try may still run")

	beatAt(now.Add(kitProbeAgain + time.Minute))
	assert.Len(t, spawned, 2, "nothing was recorded for hours: once more")

	// The probe ran and recorded its verdict: the beat has nothing left to start, and doctor passes the kit.
	out, _, err := zm(t, crewFile, "kit", "probe")
	require.NoError(t, err, out)

	beatAt(now.Add(2*kitProbeAgain + 2*time.Minute))
	assert.Len(t, spawned, 2)

	out, _, _ = zm(t, crewFile, "doctor")
	assert.NotContains(t, out, "no kit probe on this release")

	// The next release: probed by itself again.
	claude := filepath.Join(dir, "claude")

	raw, err := os.ReadFile(claude)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(claude, []byte(strings.ReplaceAll(string(raw), "2.1.336", "2.1.337")), 0o700))

	beatAt(now.Add(3*kitProbeAgain + 3*time.Minute))
	assert.Len(t, spawned, 3)
}

// A crew with no Claude kit role here asks claude nothing and starts nothing.
func TestKitProbeBeatLeavesACrewWithoutAKitAlone(t *testing.T) {
	crewFile := probeCrew(t, "  sam:\n    runtime: codex\n    kit: {skills: [review]}\nkit_from: [library, namespace]\n")

	a := over(&cli.App{CrewFile: crewFile, Out: io.Discard, Err: io.Discard, Spawn: func([]string) error {
		t.Fatal("nothing to probe")

		return nil
	}})
	a.kitProbeBeat(time.Now())

	assert.NoFileExists(t, kitProbeStampPath(filepath.Dir(crewFile)))
}
