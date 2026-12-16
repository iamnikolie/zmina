package meshing

import (
	"fmt"

	"github.com/iamnikolie/zmina/internal/cli/ops/crewline"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/peernote"
)

// Across crews only the dispatcher speaks, and only to the other crew's dispatcher (an address names no role). Inside a crew every
// role may reach every role. The rule is the CLI's: it stops an honest seat and a seat talked into writing elsewhere; a seat that runs
// the binary without its role's environment signs with the same node key and is not stopped (the key is the Linux user's).

// tellAllowed is crossCrewSender for zmina tell: nothing is refused for this crew itself, and a role of a crew in an organization
// tells the dispatcher of another crew of it (orgTells).
func (a *area) tellAllowed(me *mesh.Node, to mesh.Address, what string) error {
	if crewline.OwnCrew(a.CrewPath(), me, to) {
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

	refused := crewline.CrossCrewSender(cr, who, what, to)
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
func (a *area) sayContent(body string, to mesh.Address) {
	if why := peernote.Content(body); why != "" {
		fmt.Fprintf(a.Err, "zmina: warning: the line to %s %s: notes between crews carry no crew's data (client files, prices, "+
			"contacts, credentials) unless the owner said to send it\n", to, why)
	}
}
