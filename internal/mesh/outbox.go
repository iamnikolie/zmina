package mesh

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// WaitsLong is how long an envelope may wait for a node this one has not reached before it is said to be stuck.
const WaitsLong = 3 * 24 * time.Hour

// Dest is the node an envelope is for.
func (e Envelope) Dest() string { return e.dest() }

// Stuck says why an envelope in the outbox looks like it will not leave by itself, "" when nothing says so: its node
// is not in the address book (no round ever hands it to anyone), or it has waited over WaitsLong for a node this one
// has not reached in that time. An observation for whoever reads the outbox: nothing is removed on it.
func Stuck(e Envelope, book []Peer, now time.Time) string {
	i := slices.IndexFunc(book, func(p Peer) bool { return p.Name == e.dest() })
	if i < 0 {
		return fmt.Sprintf("no node %s in the address book", e.dest())
	}

	sent := e.SentAt()
	if sent.IsZero() || now.Sub(sent) <= WaitsLong {
		return ""
	}

	switch ok := book[i].OK; {
	case ok.IsZero():
		return fmt.Sprintf("%s was never reached", e.dest())
	case now.Sub(ok) > WaitsLong:
		return fmt.Sprintf("%s not reached for %dd", e.dest(), int(now.Sub(ok).Hours()/24))
	}

	return ""
}

// Drop takes an envelope out of the outbox by the owner's word: it is never handed to anyone after. The file is kept
// under dropped/, so a drop by mistake is put back by moving it to outbox/.
func (n *Node) Drop(id string) (Envelope, error) {
	if !ValidID(id) {
		return Envelope{}, fmt.Errorf("envelope id %q does not read", id)
	}

	var e Envelope
	if err := readJSON(n.outboxPath(id), &e); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Envelope{}, fmt.Errorf("no envelope %s in the outbox", id)
		}

		return Envelope{}, err
	}

	if err := fsx.MkdirAll(n.path("dropped"), 0o700); err != nil {
		return Envelope{}, err
	}

	if err := os.Rename(n.outboxPath(id), n.path("dropped", id+".json")); err != nil {
		return Envelope{}, err
	}

	return e, n.setPendingError(id, "")
}
