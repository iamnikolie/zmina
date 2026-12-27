package cmd

import "github.com/spf13/cobra"

// setAside are the commands kept out of the help: in a month of real work nobody typed them, the owner or a role. Each
// runs as before and keeps its own help; zmina help all, the owner's page and the reference's index do not list it
// (zmina skill set-aside names them). One that turns out to be needed leaves this list; one nobody misses is removed.
//
// plain and recovery are here as commands only: what they show is made and read by zmina itself every day.
var setAside = []string{"acceptance", "autonomy", "benchmark", "coord", "criteria", "decisions", "execution", "plain", "plan", "recovery"}

// hideSetAside hides every command of setAside on root. A name that is no command there is a mistake in the list.
func hideSetAside(root *cobra.Command) {
	for _, name := range setAside {
		c, _, err := root.Find([]string{name})
		if err != nil || c == root || c.Name() != name {
			panic("set aside: zmina has no command " + name)
		}

		c.Hidden = true
	}
}
