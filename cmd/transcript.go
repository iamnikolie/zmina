package cmd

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
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/transcript"
)

// A Claude role's conversation between the nodes of its place: this node packs it and sends it (sendTranscript), and takes one another
// node of the crew sends (localTranscript, the mesh's transcript/stage). A hop drives both. Neither deletes anything on the node the
// conversation leaves; the node it comes to places it under its own namespace and working directory, so claude --resume <id> goes on
// there with what was said.

// transcriptStage is where this node gathers the chunks of the conversations other nodes send to a crew: next to its crew file.
func transcriptStage(cr *crew.Crew) transcript.Stage {
	return transcript.Stage{Dir: filepath.Join(cr.StateDir(), "transcripts")}
}

// newTransfer is the id of a new sending of a conversation: tr- and twelve hex digits.
func newTransfer() string {
	var b [6]byte

	_, _ = rand.Read(b[:])

	return "tr-" + hex.EncodeToString(b[:])
}

// transcriptRefusal is why role r's conversation does not travel between node from and node to of crew cr, "" when it may: both are
// nodes of the file and places of the role, which is a Claude role and not the dispatcher. A role's place is the owner's consent to
// where it runs; a conversation goes nowhere else.
func transcriptRefusal(cr *crew.Crew, r *crew.Role, name, from, to string) string {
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

// localTranscript takes a chunk of a conversation another node of a crew sends (transcript/stage). The mesh has checked the request's
// signature, its sequence, its names and its sizes; this checks that the sender and this node are both places of the role, stages the
// chunk, and once the whole conversation is there and matches its sum, places it for the role's working directory here. A chunk sent
// again after the conversation was placed is answered where it was placed, and places nothing again.
func (a *app) localTranscript(call mesh.TranscriptCall) (mesh.TranscriptResult, error) {
	if err := mesh.CheckTranscriptCall(call); err != nil {
		return mesh.TranscriptResult{}, err
	}

	c, err := a.CrewApp(call.Crew)
	if err != nil {
		return mesh.TranscriptResult{}, err
	}

	cr, err := crew.Load(c.CrewPath())
	if err != nil {
		return mesh.TranscriptResult{}, err
	}

	r := cr.Roles[call.Role]
	if why := transcriptRefusal(cr, r, call.Role, call.Node, cr.Here); why != "" {
		return mesh.TranscriptResult{}, errors.New(why)
	}

	st := transcriptStage(cr)
	t := transcript.Transfer{ID: call.Transfer, Session: call.Session, Sum: call.SHA256, Size: call.Size, From: call.Node, Role: call.Role}

	have, done, err := st.Put(t, call.Offset, call.Data)
	if err != nil {
		return mesh.TranscriptResult{}, err
	}

	if done != nil {
		return mesh.TranscriptResult{Have: have, Placed: true, Path: done.Placed.Path}, nil
	}

	if have < t.Size {
		return mesh.TranscriptResult{Have: have}, nil
	}

	data, err := st.Data(t)
	if err != nil {
		return mesh.TranscriptResult{}, err
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return mesh.TranscriptResult{}, err
	}

	if err := r.DirErr(); err != nil {
		return mesh.TranscriptResult{}, err
	}

	placed, err := transcript.Place(cr.Namespace, r.Dir, home, data, t.Sum, liveSession(cr.Namespace))
	if err != nil {
		return mesh.TranscriptResult{}, err
	}

	if _, err := st.Finish(t, placed, time.Now()); err != nil {
		return mesh.TranscriptResult{}, err
	}

	return mesh.TranscriptResult{Have: have, Placed: true, Path: placed.Path}, nil
}

// liveSession reports whether a claude of namespace runs a conversation now.
func liveSession(namespace string) func(string) bool {
	return func(id string) bool { return (&registry.Registry{Namespace: namespace}).LiveBySession(id) != nil }
}

// sendTranscript packs role name's conversation session from this node's namespace and directory dir (the role's own when "") and sends it to node, in
// transfer (one id for every try of the same hop, so a try cut short goes on where the target's copy ends). It returns where the
// target placed it.
func (a *app) sendTranscript(ctx context.Context, me *mesh.Node, cr *crew.Crew, name, node, session, transfer, dir string) (mesh.TranscriptResult, error) {
	r := cr.Roles[name]
	if why := transcriptRefusal(cr, r, name, me.Name, node); why != "" {
		return mesh.TranscriptResult{}, errors.New(why)
	}

	if why := cli.CrewSyncRefusal(cli.PeerOf(me, node)); why != "" {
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
