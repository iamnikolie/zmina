package clitest

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
)

// tree is the whole command tree the whole-tree fixtures run (cmd's NewRoot and Wire), given by the test package's
// TestMain (UseTree): this layer is below cmd and cannot import it.
var tree struct {
	root func(out, errw io.Writer) *cobra.Command
	wire func(run *cli.App) *cli.App
}

// UseTree gives the whole-tree fixtures the tree they run: root builds it over a fresh run, wire composes a run as
// cmd composes its own.
func UseTree(root func(out, errw io.Writer) *cobra.Command, wire func(run *cli.App) *cli.App) {
	tree.root, tree.wire = root, wire
}

// Zm runs one command line of the whole tree against a crew file, as a fresh process would.
func Zm(t *testing.T, crewFile string, args ...string) (string, string, error) {
	t.Helper()

	var out, errb bytes.Buffer

	root := tree.root(&out, &errb)
	root.SetArgs(append([]string{"--crew", crewFile}, args...))
	err := root.Execute()

	return out.String(), errb.String(), err
}

// Wired is run composed as cmd composes its own (its seams, Compose, Root, Wire).
func Wired(run *cli.App) *cli.App { return tree.wire(run) }

// TreeOver is the whole tree over run, composed first.
func TreeOver(run *cli.App) *cobra.Command {
	w := Wired(run)

	return w.Root(w)
}

// ZmIn is Zm with something on stdin.
func ZmIn(t *testing.T, crewFile, stdin string, args ...string) (string, error) {
	t.Helper()

	var out bytes.Buffer

	root := tree.root(&out, io.Discard)
	root.SetIn(strings.NewReader(stdin))
	root.SetArgs(append([]string{"--crew", crewFile}, args...))
	err := root.Execute()

	return out.String(), err
}

// DoctorReport is zmina doctor's report of the crew file, every line.
func DoctorReport(t *testing.T, file string) []cli.DoctorCheck {
	t.Helper()

	out, _, _ := Zm(t, file, "doctor", "--json")

	var checks []cli.DoctorCheck
	require.NoError(t, json.Unmarshal([]byte(out), &checks), out)

	return checks
}

// ExitCode is a command's exit code by its error: cli.ExitError's code, 1 for any other error, 0 for none.
func ExitCode(err error) int {
	var ee *cli.ExitError
	if errors.As(err, &ee) {
		return ee.Code
	}

	if err != nil {
		return 1
	}

	return 0
}

// AsRole runs a command line on crewFile as role ("" for the owner's hand).
func AsRole(t *testing.T, crewFile, role string, args ...string) (string, error) {
	t.Helper()

	t.Setenv("ZMINA_ROLE", role)
	defer t.Setenv("ZMINA_ROLE", "")

	out, errOut, err := Zm(t, crewFile, args...)
	if err != nil {
		return out, &CmdErr{Err: err, ErrOut: errOut}
	}

	return out, nil
}

// CmdErr is a command's error with what it wrote to stderr.
type CmdErr struct {
	Err    error
	ErrOut string
}

func (e *CmdErr) Error() string { return e.Err.Error() + ": " + e.ErrOut }
