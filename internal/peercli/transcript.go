package peercli

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/transcript"
)

// TranscriptStage is where this node gathers the chunks of the conversations other nodes send to a crew: next to its crew file.
func TranscriptStage(cr *crew.Crew) transcript.Stage {
	return transcript.Stage{Dir: filepath.Join(cr.StateDir(), "transcripts")}
}

// TranscriptRefusal is why role r's conversation does not travel between node from and node to of crew cr, "" when it may: both are
// nodes of the file and places of the role, which is a Claude role and not the dispatcher. A role's place is the owner's consent to
// where it runs; a conversation goes nowhere else.
func TranscriptRefusal(cr *crew.Crew, r *crew.Role, name, from, to string) string {
	switch {
	case !cr.Spread():
		return "the crew file declares no nodes: at all"
	case from == to:
		return "a conversation does not travel from a node to itself"
	case !cr.HasNode(from) || !cr.HasNode(to):
		return fmt.Sprintf("nodes: does not list both %s and %s", from, to)
	case r == nil:
		return fmt.Sprintf("no role %q in the crew file", name)
	case name == cr.Dispatcher:
		return name + " is the dispatcher: its conversation stays on its node"
	case !r.IsClaude():
		return fmt.Sprintf("%s runs %s: only a Claude conversation travels", name, r.Runtime)
	case !slices.Contains(cr.PlacesOf(r), from) || !slices.Contains(cr.PlacesOf(r), to):
		// The place, not the holder: a roaming role runs on one node of its place, and its conversation goes to another of them.
		return fmt.Sprintf("%s is placed on %s: its conversation travels only between those nodes", name, strings.Join(cr.PlacesOf(r), ", "))
	}

	return ""
}
