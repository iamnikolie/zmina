package cli

import (
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/shift"
)

// Composition is what cmd gathers once from the areas' registries besides their commands: their work for the beat
// and their doctor checks by name, their parts of the services this node answers, their parts of a new shift.
type Composition struct {
	beats    map[string]func(*App, time.Time)
	checks   map[string]func(*App, *crew.Crew, *shift.State, Add)
	services []func(*App, *mesh.TerminalServices)
	composes []func(*App, *shift.Shift)
}

// Gather is the composition of the areas regs, in their order; a beat or doctor check two areas name panics.
func Gather(regs ...*Registry) *Composition {
	c := &Composition{beats: map[string]func(*App, time.Time){}, checks: map[string]func(*App, *crew.Crew, *shift.State, Add){}}

	for _, r := range regs {
		for _, b := range r.beats {
			if _, dup := c.beats[b.Name]; dup {
				panic("zmina: two beats named " + b.Name)
			}

			c.beats[b.Name] = b.Run
		}

		for _, k := range r.checks {
			if _, dup := c.checks[k.Name]; dup {
				panic("zmina: two doctor checks named " + k.Name)
			}

			c.checks[k.Name] = k.Run
		}

		c.services = append(c.services, r.services...)
		c.composes = append(c.composes, r.composes...)
	}

	return c
}

// HasBeat and HasCheck report whether an area registered the beat or doctor check name.
func (c *Composition) HasBeat(name string) bool { _, ok := c.beats[name]; return ok }

func (c *Composition) HasCheck(name string) bool { _, ok := c.checks[name]; return ok }

// Wire gives a what is composed: the beats and checks by name, and, unless a test set its own, the services it
// answers (App.Local) and what each shift it builds gets (App.Compose).
func (c *Composition) Wire(a *App) {
	a.composition = c

	if a.Local == nil {
		a.Local = c.Services
	}

	if a.Compose == nil {
		a.Compose = c.compose
	}
}

// Services are what this node answers its terminals and the mesh's peers over run: every area's part.
func (c *Composition) Services(run *App) *mesh.TerminalServices {
	svc := &mesh.TerminalServices{}
	for _, part := range c.services {
		part(run, svc)
	}

	return svc
}

// compose gives a new shift over a the run's own (its node, the other crews, the machine's duties, the peers that
// hold its roles) and then every area's part.
func (c *Composition) compose(a *App, s *shift.Shift) {
	cr := s.Crew

	if n, err := localnode.Open(); err == nil {
		s.Node = n.Name
	}

	s.OtherCrews = func() []string { return localnode.OtherCrews(a.CrewKey(), mesh.Address{}) }

	// What the crews of this machine share (a clone, a login, the node's certificates) is put on the owner's todo by one of them.
	s.Duties = MachineDuties{Crew: cr, Now: s.Now, Log: s.LogEvent}

	// A crew over nodes asks the address book which other nodes lately told its roles up (the backstop against one role on two).
	if cr.Spread() {
		s.PeerHeld = func() map[string][]string { return localnode.PeersHeld(a.CrewKey(), time.Now()) }
	}

	for _, part := range c.composes {
		part(a, s)
	}
}
