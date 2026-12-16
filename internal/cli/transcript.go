package cli

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/transcript"
)

// TranscriptStage is where this node gathers the chunks of the conversations other nodes send to a crew: next to its crew file.
func TranscriptStage(cr *crew.Crew) transcript.Stage {
	return transcript.Stage{Dir: filepath.Join(cr.StateDir(), "transcripts")}
}

// NewTransfer is the id of a new sending of a conversation: tr- and twelve hex digits.
func NewTransfer() string {
	var b [6]byte

	_, _ = rand.Read(b[:])

	return "tr-" + hex.EncodeToString(b[:])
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

// SendTranscript packs role name's conversation session from this node's namespace and directory dir (the role's own when "") and sends it to node, in
// transfer (one id for every try of the same hop, so a try cut short goes on where the target's copy ends). It returns where the
// target placed it.
func (a *App) SendTranscript(ctx context.Context, me *mesh.Node, cr *crew.Crew, name, node, session, transfer, dir string) (mesh.TranscriptResult, error) {
	r := cr.Roles[name]
	if why := TranscriptRefusal(cr, r, name, me.Name, node); why != "" {
		return mesh.TranscriptResult{}, errors.New(why)
	}

	if why := CrewSyncRefusal(PeerOf(me, node)); why != "" {
		return mesh.TranscriptResult{}, errors.New(why)
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return mesh.TranscriptResult{}, err
	}

	b, err := transcript.Pack(cr.Namespace, cmp.Or(dir, r.Dir), home, session)
	if err != nil {
		return mesh.TranscriptResult{}, err
	}

	return me.SendTranscript(ctx, a.Transport(), node, mesh.TranscriptSend{Crew: a.CrewKey(), Role: name, Session: session,
		Transfer: transfer, Data: b.Data})
}
