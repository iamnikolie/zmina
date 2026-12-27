package cmd

import "github.com/iamnikolie/zmina/internal/cli"

// beatOrder is the order zmina tick runs the areas' work in, after the roles' own: composition, so cmd's. Crew marks
// the work that runs only on a node that runs the crew (crew.Runs).
var beatOrder = []cli.BeatStep{
	{Name: "mesh"},
	// A later holder record of a roaming role a peer told in the sync is taken before the beats that start roles.
	{Name: "roam"},
	// The clone the crew file is in is fetched now and then, so that the next beat sees it behind its remote.
	{Name: "source-fetch"},
	// The crew file goes on from here by itself: its commits pushed, a peer's other file fetched at once, a start the
	// commits taken ask of this node made.
	{Name: "source-share"},
	// The shared space of the crew's organization: what waits goes to home, the copy comes from it.
	{Name: "space"},
	// The tasks roles on other nodes asked of this node's roles are made from their records, and their ids go back.
	{Name: "task-request", Crew: true},
	// A move of a role to another node goes on: on the node the role leaves, and on the owner's node, which drives it.
	{Name: "move", Crew: true},
	// A hop of a roaming role held here begins at its idle moment and goes on to its end.
	{Name: "hop", Crew: true},
	// What waits of a twin's stream goes to its other nodes; one that is away gets it at a later beat.
	{Name: "twin", Crew: true},
	// The crew's own jobs run on a node that runs the crew: a crew over nodes does none on a machine whose node name
	// cannot be read, or that the file does not list. On a listed node each runs on that node's own ledger (Placement).
	{Name: "budget", Crew: true},
	{Name: "morning", Crew: true},
	{Name: "push", Crew: true},
	{Name: "lessons", Crew: true},
	{Name: "prune", Crew: true},
	{Name: "learn", Crew: true},
	{Name: "memory", Crew: true},
	{Name: "plain", Crew: true},
	{Name: "worktrees", Crew: true},
	{Name: "later-sweep", Crew: true},
	{Name: "after-merge", Crew: true},
	{Name: "far-close", Crew: true},
	{Name: "loop", Crew: true},
	{Name: "pace", Crew: true},
	{Name: "rules", Crew: true},
	{Name: "seat-back", Crew: true},
	{Name: "todo", Crew: true},
	{Name: "review", Crew: true},
	{Name: "work", Crew: true},
	{Name: "login", Crew: true},
	{Name: "dispatch", Crew: true},
	{Name: "retention"},
	{Name: "versions"},
	{Name: "disk"},
	{Name: "gocache"},
	// What closed tasks left on this machine, and the crew's daily commands: started in a process of its own.
	{Name: "cleanup", Crew: true},
	// A Claude Code release no kit role here was probed on: the probe is started in a process of its own.
	{Name: "kit-probe", Crew: true},
	{Name: "plugins", Crew: true},
}
