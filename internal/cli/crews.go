package cli

import (
	"fmt"
	"io"
	"os"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/shift"
)

// A run aimed at another crew of this node.

// Aimed is this run of the command line aimed at one crew file: its output, verb and shift seams, wired as cmd wires
// a run (Wire), errors dropped.
func (a *App) Aimed(path string) *App {
	run := &App{Out: a.Out, Err: io.Discard, CrewFile: path, Verb: a.Verb, ShiftSeams: a.ShiftSeams, Root: a.Root, Wire: a.Wire}
	if a.Wire != nil {
		a.Wire(run)
	}

	return run
}

// CrewRun resolves a page call's crew key to one of the crews found, never to a path the page names.
func (a *App) CrewRun(key string) (*App, error) {
	for _, c := range localnode.LocalCrews(a.ExtraCrew()) {
		if c.Key == key {
			return a.Aimed(c.Path), nil
		}
	}

	return nil, fmt.Errorf("no crew %q", key)
}

// ExtraCrew is a crew file named on the command line or in $ZMINA_CREW, besides the ones under ~/.zmina.
func (a *App) ExtraCrew() string {
	if a.CrewFile != "" {
		return crew.ExpandHome(a.CrewFile)
	}

	if a.Config != "" {
		return crew.ConfigPath(a.Config)
	}

	return os.Getenv("ZMINA_CREW")
}

// WarnStanding tells whoever reads a crew's ledger, on stderr, that it is retired or stood still.
func (a *App) WarnStanding(s *shift.Shift) {
	if n := s.Standing(); n != "" {
		fmt.Fprintln(a.Err, "zmina: warning:", n)
	}
}
