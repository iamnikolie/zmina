package cockpit

import (
	"errors"
	"os"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/peercli"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/transcript"
)

// A Claude role's conversation between the nodes of its place: this node packs it and sends it (sendTranscript), and takes one another
// node of the crew sends (localTranscript, the mesh's transcript/stage). A hop drives both. Neither deletes anything on the node the
// conversation leaves; the node it comes to places it under its own namespace and working directory, so claude --resume <id> goes on
// there with what was said.

// localTranscript takes a chunk of a conversation another node of a crew sends (transcript/stage). The mesh has checked the request's
// signature, its sequence, its names and its sizes; this checks that the sender and this node are both places of the role, stages the
// chunk, and once the whole conversation is there and matches its sum, places it for the role's working directory here. A chunk sent
// again after the conversation was placed is answered where it was placed, and places nothing again.
func (a *area) localTranscript(call mesh.TranscriptCall) (mesh.TranscriptResult, error) {
	if err := mesh.CheckTranscriptCall(call); err != nil {
		return mesh.TranscriptResult{}, err
	}

	c, err := a.crewArea(call.Crew)
	if err != nil {
		return mesh.TranscriptResult{}, err
	}

	cr, err := crew.Load(c.CrewPath())
	if err != nil {
		return mesh.TranscriptResult{}, err
	}

	r := cr.Roles[call.Role]
	if why := peercli.TranscriptRefusal(cr, r, call.Role, call.Node, cr.Here); why != "" {
		return mesh.TranscriptResult{}, errors.New(why)
	}

	st := peercli.TranscriptStage(cr)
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
