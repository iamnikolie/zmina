package mesh

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

// KindDispatch is what one node of a crew hands the crew's dispatcher on its organization's home: the lines its own
// dispatcher seat took and does not act on while home is reached, or, from a node that stood in while home was not
// reached, what it did meanwhile (Back) with the steps it left for home.
const KindDispatch = "dispatch"

// DispatchLinesMax is how many lines one dispatch body carries.
const DispatchLinesMax = 60

// Dispatch is the payload of a dispatch body. Lines are lines for the dispatcher as the giver's took them, zmina's marks
// and ack ids removed: home notes each again as its own, to act on. Back is set on a stand-in's hand-back only.
type Dispatch struct {
	Lines []string  `json:"lines,omitempty"`
	Back  *HandBack `json:"back,omitempty"`
}

// HandBack is what a node that stood in for home did while it acted: told home as info, and added to home's counts so
// that the day's caps hold for the organization. ID names the stand-in (the node and a word of its own) and is the key
// home takes it once under; Span is when, as the giver's clock read it, for people only: no clock of one node is
// compared with another's. Owner is how many questions it put to the owner, Cost what its model runs cost, Steps the
// ladder's steps it took by seat (as home names it, role@node) and op, Done its last steps in a line each, More how many
// more it took. Its size is bounded (HandBackDoneMax, HandBackLineMax, HandBackSeatsMax), whatever the stand-in did.
type HandBack struct {
	ID    string                    `json:"id"`
	Span  string                    `json:"span,omitempty"`
	Owner int                       `json:"owner,omitempty"`
	Cost  float64                   `json:"cost,omitempty"`
	Steps map[string]map[string]int `json:"steps,omitempty"`
	Done  []string                  `json:"done,omitempty"`
	More  int                       `json:"more,omitempty"`
}

// The bounds of a hand-back.
const (
	HandBackDoneMax  = 20
	HandBackLineMax  = 300
	HandBackSeatsMax = 32
	HandBackSeatMax  = 64
)

// Validate checks a dispatch payload as its receiver does.
func (p Dispatch) Validate() error {
	if len(p.Lines) == 0 && p.Back == nil {
		return errors.New("dispatch: no lines and no hand-back")
	}

	if len(p.Lines) > DispatchLinesMax {
		return fmt.Errorf("dispatch: %d lines, at most %d", len(p.Lines), DispatchLinesMax)
	}

	for _, l := range p.Lines {
		if strings.TrimSpace(l) == "" {
			return errors.New("dispatch: an empty line")
		}
	}

	if b := p.Back; b != nil {
		if !requestIDRe.MatchString(b.ID) {
			return fmt.Errorf("dispatch: hand-back id %q", b.ID)
		}

		if b.Owner < 0 || b.Cost < 0 || b.More < 0 {
			return errors.New("dispatch: a hand-back counts nothing below zero")
		}

		if len(b.Done) > HandBackDoneMax || len(b.Steps) > HandBackSeatsMax || len(b.Span) > 64 {
			return fmt.Errorf("dispatch: a hand-back of %d steps in words and %d seats, at most %d and %d", len(b.Done),
				len(b.Steps), HandBackDoneMax, HandBackSeatsMax)
		}

		for _, d := range b.Done {
			if len(d) > HandBackLineMax {
				return fmt.Errorf("dispatch: a hand-back's step of %d bytes, at most %d", len(d), HandBackLineMax)
			}
		}

		for seat, ops := range b.Steps {
			if len(seat) > HandBackSeatMax || len(ops) > 3 {
				return fmt.Errorf("dispatch: a hand-back's seat %.64q", seat)
			}

			for _, n := range ops {
				if n < 0 {
					return errors.New("dispatch: a hand-back counts nothing below zero")
				}
			}
		}
	}

	return nil
}

// DispatchEnvelopeID is the id of the dispatch body crew on node queues under key: the same for every try.
func DispatchEnvelopeID(node, crew, key string) string {
	sum := sha256.Sum256([]byte(crew + "\x00" + key))

	return node + "-dsp-" + hex.EncodeToString(sum[:12])
}

// QueueDispatch writes, signs and queues a dispatch body from crew's dispatcher (role) on this node to the same crew's
// on to.Node. The envelope's id is fixed by key: queueing the same key again replaces the first in the outbox, and the
// far side's seen list takes only one, so a giver that died after queueing and queues again is taken once.
func (n *Node) QueueDispatch(crew, role string, to Address, key string, p Dispatch, now time.Time) (Envelope, error) {
	if err := p.Validate(); err != nil {
		return Envelope{}, err
	}

	id := DispatchEnvelopeID(n.Name, crew, key)

	b, err := NewCrewBody(KindDispatch, strings.TrimPrefix(id, n.Name+"-"), role, role, "", p)
	if err != nil {
		return Envelope{}, err
	}

	body, err := EncodeCrewBody(b)
	if err != nil {
		return Envelope{}, err
	}

	e, err := n.newEnvelope(id, crew, to, body, now)
	if err != nil {
		return Envelope{}, err
	}

	return e, n.Queue(e)
}

func orgDispatchCapabilityMessage(side string, nonce []byte) []byte {
	return []byte(fmt.Sprintf("zmina-org-dispatch-v1\x00%s\x00%x", side, nonce))
}

func (n *Node) orgDispatchSig(side string, nonce []byte) []byte {
	if n.CrewLines == nil {
		return nil
	}

	return ed25519.Sign(n.Key, orgDispatchCapabilityMessage(side, nonce))
}
