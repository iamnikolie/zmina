// Package orgops is what zmina does with an organization on this node: the places its crews are read at, the drift of the
// declaration between nodes, the push of it and what a node keeps of one pushed to it, the words that say why a line between
// the crews waits, and the shared files a line names. internal/org stays the pure part (the declaration, its rev, the
// admission rule: no crew file, no node, no clock); this package reads what the node holds (the declarations it keeps, its
// address book, the crew files and the copy of the space) and prints nothing, so the commands in cmd call it.
package orgops

import (
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/org"
)

// Store is the organizations' declarations this node holds: ~/.zmina/orgs/<org>/org.json.
func Store() org.Store { return org.Store{Dir: crew.ExpandHome("~/.zmina/orgs")} }
