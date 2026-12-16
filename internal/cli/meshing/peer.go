package meshing

import (
	"fmt"
	"slices"
	"time"

	"github.com/iamnikolie/zmina/internal/mesh"
)

// peerTimeout bounds one session with one peer, on top of its hold.
const peerTimeout = 30 * time.Second

// refusedf is a refusal for good: a rejected receipt with the reason goes back to the writer.
func refusedf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", mesh.ErrRefused, fmt.Sprintf(format, args...))
}

// stamp is a time as a close's refusal says it.
func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// Queued says whether the line id still waits in this node's outbox.
func Queued(me *mesh.Node, id string) bool {
	out, _ := me.Outbox()

	return slices.ContainsFunc(out, func(e mesh.Envelope) bool { return e.ID == id })
}
