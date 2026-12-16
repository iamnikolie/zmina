package cockpit

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/clitest"
	"github.com/iamnikolie/zmina/internal/doctor"
	"github.com/iamnikolie/zmina/internal/screenview"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

// version is the zmina version the tests' runs carry.
var version = "test"

// testCrew is clitest.Crew with the machine's claude login kept out of the test: the login beat asks nothing of it
// unless a test says so.
func testCrew(t *testing.T, roles string) string {
	t.Helper()

	path := clitest.Crew(t, roles)

	keepLogin := LoginRead
	LoginRead = func(string, string) (doctor.Login, error) { return doctor.Login{}, errors.New("not asked in tests") }
	t.Cleanup(func() { LoginRead = keepLogin })

	return path
}

// zm runs one command line of this area against a crew file, as a fresh process would.
func zm(t *testing.T, crewFile string, args ...string) (string, string, error) {
	t.Helper()

	return clitest.Run(t, crewFile, commands.Commands(), args...)
}

// over is the area over a run of this zmina's version.
func over(run *cli.App) *area {
	run.Version = version
	if run.Local == nil {
		run.Local = Services
	}

	// Each shift holds the duties the machine's crews share, as cmd composes it.
	if run.Compose == nil {
		run.Compose = func(_ *cli.App, s *shift.Shift) {
			s.Duties = cli.MachineDuties{Crew: s.Crew, Now: s.Now, Log: s.LogEvent}
		}
	}

	return &area{App: run}
}

// newRoot is a root of this area's commands over a run the test made, with its seams.
func newRoot(a *area) *cobra.Command { return clitest.RootOver(a.App, commands.Commands()) }

// overArea is over for an area the test made with what zmina ui keeps (its logins, sessions, peers).
func overArea(a *area) *area {
	a.App = over(a.App).App

	return a
}

// The fixtures and screen readers these tests share with cmd's, by the names they use.
var (
	mustCrew = clitest.MustCrew
)

func activeDialog(screen, question string) ([]screenview.DialogOption, bool) {
	return screenview.Reader{}.ActiveDialog(screen, question)
}

func dialogLines(screen string) []string { return screenview.Reader{}.DialogLines(screen) }

func onScreen(screen, want string, options ...string) bool {
	return screenview.Reader{}.OnScreen(screen, want, options...)
}

// ageDuties makes every duty this machine's crews share look claimed by ago, as the beats of a crew that stopped leave them.
func ageDuties(t *testing.T, by time.Duration) {
	t.Helper()

	path := filepath.Join(cli.ZminaHome(), "claims.json")

	raw, err := os.ReadFile(path)
	require.NoError(t, err)

	var book map[string]any
	require.NoError(t, json.Unmarshal(raw, &book))

	duties, _ := book["duties"].(map[string]any)
	require.NotEmpty(t, duties)

	for _, v := range duties {
		v.(map[string]any)["at"] = time.Now().Add(-by).UTC().Format(time.RFC3339Nano)
	}

	raw, err = json.Marshal(book)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, raw, 0o600))
}

// The crews under a home the tests make (internal/cli/clitest), by the names these tests use.
var (
	uiHome        = clitest.CrewsHome
	crewPathOf    = clitest.CrewPathOf
	crewUnderHome = clitest.CrewUnderHome
	zminaItems    = clitest.HousekeepingAsks
)

var usageZoneCrew = clitest.UsageZoneCrew
