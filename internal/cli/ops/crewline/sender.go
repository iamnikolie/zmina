package crewline

import (
	"fmt"
	"path/filepath"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
)

// OwnCrew reports whether to is the crew this command runs for: a tell to it stays inside the crew.
func OwnCrew(crewPath string, me *mesh.Node, to mesh.Address) bool {
	if me == nil || to.Node != me.Name {
		return false
	}

	c, err := localnode.LocalCrew(to.Crew)
	if err != nil {
		return false
	}

	path := crewPath
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}

	return c.Path == path
}

// CrossCrewSender refuses who, sending to another crew, unless who is the crew's dispatcher or the owner's hand. cr is the crew
// the command runs for; what names the command (tell, remind --to) for the refusal.
func CrossCrewSender(cr *crew.Crew, who, what string, to mesh.Address) error {
	if who == "hand" || (cr != nil && who == cr.Dispatcher) {
		return nil
	}

	disp, session := "", ""
	if cr != nil {
		disp = cr.Dispatcher
		if r, err := cr.Role(disp); err == nil {
			session = r.Session
		}
	}

	if disp == "" {
		return fmt.Errorf("%s to %s: across crews only the dispatcher sends, and this crew has none; a role (%s) does not%s",
			what, to, who, cli.CodexThreadWords(who))
	}

	named := disp
	if session != "" && session != disp {
		named += " (session " + session + ")"
	}

	return fmt.Errorf("%s to %s: across crews only the dispatcher sends, to the other crew's dispatcher; this crew's is %s, and a role "+
		"(%s) does not%s. Ask it: zmina send %s --when-idle \"<what to tell %s>\"", what, to, named, who, cli.CodexThreadWords(who), disp, to)
}
