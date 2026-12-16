package cmd

import (
	"bytes"
	"errors"
	"testing"

	"github.com/iamnikolie/zmina/internal/cli/clitest"
	"github.com/iamnikolie/zmina/internal/doctor"
)

// zm runs one command line against a crew file, as a fresh process would.
func zm(t *testing.T, crewFile string, args ...string) (string, string, error) {
	t.Helper()

	var out, errb bytes.Buffer

	root := NewRoot(&out, &errb)
	root.SetArgs(append([]string{"--crew", crewFile}, args...))
	err := root.Execute()

	return out.String(), errb.String(), err
}

// The fixtures every area's tests share (internal/cli/clitest), by their old names here.
const fakeClaude = clitest.FakeClaude

var (
	mustRead  = clitest.MustRead
	mustCrew  = clitest.MustCrew
	stateOf   = clitest.StateOf
	signalsOf = clitest.SignalsOf
	withTop   = clitest.WithTop
)

// testCrew is clitest.Crew with what cmd's own beat would read of the machine kept out of the test: its free space and
// whether claude's login holds.
func testCrew(t *testing.T, roles string) string {
	t.Helper()

	path := clitest.Crew(t, roles)

	// The free space of the machine the tests run on is no business of theirs: a crew has room unless a test says not.
	keepFree := diskFree
	diskFree = func(string) (diskSpace, error) { return diskSpace{Free: 200 << 30, Total: 500 << 30, ID: "test"}, nil }
	t.Cleanup(func() { diskFree = keepFree })

	// Nor does the claude of the machine say whether its login holds: the ticker asks nothing of it unless a test says so.
	keepLogin := loginRead
	loginRead = func(string, string) (doctor.Login, error) { return doctor.Login{}, errors.New("not asked in tests") }
	t.Cleanup(func() { loginRead = keepLogin })

	return path
}

// The whole-tree fixtures (internal/cli/clitest) over cmd's root.
func nodeHome(t *testing.T) (def, ops string)        { return clitest.NodeHome(t, zm) }
func farBox(t *testing.T, homeA, from string) string { return clitest.FarBox(t, homeA, from, zm) }

var outboxBodies = clitest.OutboxBodies

func TestTellReceiptsHelperProcess(t *testing.T) { clitest.HelperProcess(t, NewRoot) }
