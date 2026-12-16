package meshing

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/peercli"
	"github.com/iamnikolie/zmina/internal/transcript"
)

// NewTransfer is the id of a new sending of a conversation: tr- and twelve hex digits.
func NewTransfer() string {
	var b [6]byte

	_, _ = rand.Read(b[:])

	return "tr-" + hex.EncodeToString(b[:])
}

// SendTranscript packs role name's conversation session from this node's namespace and directory dir (the role's own when "") and sends it to node, in
// transfer (one id for every try of the same hop, so a try cut short goes on where the target's copy ends). It returns where the
// target placed it.
func (a *area) SendTranscript(ctx context.Context, me *mesh.Node, cr *crew.Crew, name, node, session, transfer, dir string) (mesh.TranscriptResult, error) {
	r := cr.Roles[name]
	if why := peercli.TranscriptRefusal(cr, r, name, me.Name, node); why != "" {
		return mesh.TranscriptResult{}, errors.New(why)
	}

	if why := cli.CrewSyncRefusal(peercli.PeerOf(me, node)); why != "" {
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

	return me.SendTranscript(ctx, a.MeshTransport(), node, mesh.TranscriptSend{Crew: a.CrewKey(), Role: name, Session: session,
		Transfer: transfer, Data: b.Data})
}
