package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/iamnikolie/zmina/internal/txt"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/usage"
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
	for _, c := range LocalCrews(a.ExtraCrew()) {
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

// OpenNode is this machine's node, telling its peers how its crews stand in every hello.
func OpenNode() (*mesh.Node, error) {
	n, err := mesh.Open(MeshDir())
	if err != nil {
		return nil, err
	}

	n.Health = CrewHealth
	n.Orgs = func() []mesh.OrgRev { return HeldOrgRevs(n.Owner) }
	n.OrgHold = func(e mesh.Envelope) string { return OrgLineHold(n, e) }

	return n, nil
}

// CrewHealth is how every crew of this node stands, from its crew file and state; a crew that does not read is left
// out, which says nothing about it.
func CrewHealth() []mesh.CrewHealth {
	out := []mesh.CrewHealth{}

	for _, c := range LocalCrews("") {
		if h, ok := HealthOf(c); ok {
			out = append(out, h)
		}
	}

	return out
}

func HealthOf(c usage.Crew) (mesh.CrewHealth, bool) {
	// The crew file alone: what a peer is told is of the file every node holds, never of this node's temporary roles.
	cr, err := crew.LoadFile(c.Path)
	if err != nil {
		return mesh.CrewHealth{}, false
	}

	st, err := shift.Read(cr.StateDir())
	if err != nil {
		return mesh.CrewHealth{}, false
	}

	now := time.Now()
	h := mesh.CrewHealth{Crew: c.Key, TickAge: -1, Retired: cr.IsRetired(), MovedTo: cr.MovedTo}

	if !st.LastTick.IsZero() {
		h.TickAge = max(int64(now.Sub(st.LastTick).Seconds()), 0)
	}

	if !st.Stopped.IsZero() {
		h.Stopped = max(int64(now.Sub(st.Stopped).Seconds()), 1)
	}

	// Only a crew whose file declares nodes: tells its file's sum and the roles it has up: for any other crew the hello is
	// what it always was. The file is one for every node there, so a peer's sum that differs is drift, and a role up on two
	// nodes is the split brain placement exists to prevent.
	if cr.Spread() {
		h.Sum = cr.Sum()

		for _, name := range cr.Names() {
			if rs := st.Roles[name]; name != cr.Dispatcher && rs != nil && rs.Up {
				h.Held = append(h.Held, name)
			}
		}

		// The holder records of its roaming roles, so a peer that missed a hop takes the later one. A crew with no roaming
		// role tells none, and its hello is what it was.
		for _, name := range cr.Roaming() {
			if hr := cr.HolderOf(cr.Roles[name]); hr.Node != "" {
				h.Roam = append(h.Roam, mesh.RoamHolder{Role: name, Holder: hr.Node, Epoch: hr.Epoch, Hop: hr.Hop})
			}
		}
	}

	return h, true
}

// WarnCrewHistory says on stderr that a change was made but its version could not be kept.
func (a *App) WarnCrewHistory(s crew.Saved) {
	if s.HistoryErr != nil {
		fmt.Fprintln(a.Err, "zmina: warning:", s.HistoryErr)
	}

	if s.SourceErr != nil {
		fmt.Fprintln(a.Err, "zmina: warning:", s.SourceErr)
	}
}

// PushKey is the name the other node knows this crew by: its directory under ~/.zmina (default for the default crew). A crew
// file anywhere else has no name there to push to.
func (a *App) PushKey() (string, error) {
	path := a.CrewPath()
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}

	for _, c := range LocalCrews("") {
		if c.Path == path {
			return c.Key, nil
		}
	}

	return "", fmt.Errorf("%s is not one of this node's crews (~/.zmina/crew.yaml, or ~/.zmina/<name>/crew.yaml): a push goes to the crew "+
		"of the same name on the other node", path)
}

// PushedLine says what the node did.
func PushedLine(target, key string, res mesh.CrewPutResult) string {
	switch {
	case res.Status == mesh.PutSame:
		return fmt.Sprintf("%s already holds this file (%s): nothing written", target, txt.Short12(res.Sum))
	case res.Was == "":
		return fmt.Sprintf("pushed %s to %s: crew made, file %s", key, target, txt.Short12(res.Sum))
	}

	return fmt.Sprintf("pushed %s to %s: file %s, which replaced %s (kept in its history: zmina crew history there)", key, target,
		txt.Short12(res.Sum), txt.Short12(res.Was))
}
