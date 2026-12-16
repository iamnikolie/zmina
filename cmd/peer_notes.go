package cmd

import (
	"fmt"
	"path/filepath"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/peernote"
)

// Across crews only the dispatcher speaks, and only to the other crew's dispatcher (an address names no role). Inside a crew every
// role may reach every role. The rule is the CLI's: it stops an honest seat and a seat talked into writing elsewhere; a seat that runs
// the binary without its role's environment signs with the same node key and is not stopped (the key is the Linux user's).

// ownCrew reports whether to is the crew this command runs for: a tell to it stays inside the crew.
func (a *app) ownCrew(me *mesh.Node, to mesh.Address) bool {
	if me == nil || to.Node != me.Name {
		return false
	}

	c, err := cli.LocalCrew(to.Crew)
	if err != nil {
		return false
	}

	path := a.CrewPath()
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}

	return c.Path == path
}

// crossCrewSender refuses who, sending to another crew, unless who is the crew's dispatcher or the owner's hand. cr is the crew
// the command runs for; what names the command (tell, remind --to) for the refusal.
func crossCrewSender(cr *crew.Crew, who, what string, to mesh.Address) error {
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

// tellAllowed is crossCrewSender for zmina tell: nothing is refused for this crew itself, and a role of a crew in an organization
// tells the dispatcher of another crew of it (orgTells).
func (a *app) tellAllowed(me *mesh.Node, to mesh.Address, what string) error {
	if a.ownCrew(me, to) {
		return nil
	}

	who := a.Actor()
	if who == "hand" {
		return nil
	}

	cr, err := crew.Load(a.CrewPath())
	if err != nil {
		return fmt.Errorf("%s to %s: the crew file does not load, so its dispatcher is not known: %w", what, to, err)
	}

	refused := crossCrewSender(cr, who, what, to)
	if refused == nil || cr.Org == "" {
		return refused
	}

	// A role of a crew in an organization tells another member crew's dispatcher; outside one, or where it does not open, the
	// refusal is as before, with why the organization did not open it.
	why := a.orgTells(me, cr, who, to)
	if why == nil {
		return nil
	}

	return fmt.Errorf("%w (organization %s does not open it: %v)", refused, cr.Org, why)
}

// sayContent warns, on stderr, of a line to another crew that may carry this crew's data: notes between crews carry none unless
// the owner said to send it. The line still goes.
func (a *app) sayContent(body string, to mesh.Address) {
	if why := peernote.Content(body); why != "" {
		fmt.Fprintf(a.Err, "zmina: warning: the line to %s %s: notes between crews carry no crew's data (client files, prices, "+
			"contacts, credentials) unless the owner said to send it\n", to, why)
	}
}
