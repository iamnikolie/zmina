package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"regexp"
	"time"

	"github.com/iamnikolie/zmina/internal/plugin"
)

// Card is what the hub keeps of one item (or dialog) of one crew: the last event it took of it, as bound, and what it
// did with it. One file per card, cards/<key>.json. A closed card stays, so an event told again after the close sends
// nothing.
type Card struct {
	// Crew is the label of the crew in the config.
	Crew string `json:"crew"`
	// Event is the last ask, blocking, dialog or reminder event of the item, its answers bound (bind).
	Event plugin.Event `json:"event"`
	// Msgs are the messages the hub sent of it, oldest first (none: left out).
	Msgs []Msg `json:"msgs,omitempty"`
	// Sending is a send begun and not yet recorded: found on a card read later (the hub stopped in between), it says the
	// message may have gone, and it is never sent again blindly (Uncertain).
	Sending *time.Time `json:"sending,omitempty"`
	// Uncertain: a send that may or may not have reached the phone. The digest lists the item as not seen; a dialog, on no
	// list, is shown from its card in the digest and /todo until it is closed.
	Uncertain bool `json:"uncertain,omitempty"`
	// Closed is how it ended; a closed card takes no press and is not reopened but by an item opened later.
	Closed *Closed `json:"closed,omitempty"`
}

// Msg is one message the hub sent of a card, and the content it showed (rev of the event then): an answer to it, a press
// or words in reply, is taken only while the card is still of that content.
type Msg struct {
	ID  int64     `json:"id"`
	At  time.Time `json:"at"`
	Rev string    `json:"rev"`
	// Decide: it went as a decide, and counts to the day's cap.
	Decide bool `json:"decide,omitempty"`
}

// Closed is how a card ended: How and By as the answered event says (or the owner's press here), Text the answer, At
// when; Edited once every message of it shows the end and has no buttons.
type Closed struct {
	At     time.Time `json:"at"`
	How    string    `json:"how"`
	By     string    `json:"by,omitempty"`
	Text   string    `json:"text,omitempty"`
	Edited bool      `json:"edited,omitempty"`
}

var revRe = regexp.MustCompile(`^[0-9a-f]{8}$`)

// cardPath is the card's file.
func (h *hub) cardPath(k string) string { return filepath.Join(h.State, "cards", k+".json") }

// checkCard is everything a card must be: of a crew the config has, its event one this hub takes and bound exactly as
// the hub binds it for that crew, its file name its key, its messages and times real.
func (h *hub) checkCard(k string) func(Card) error {
	return func(c Card) error {
		cc, ok := h.crews[c.Crew]
		if !ok {
			return fmt.Errorf("crew %q: not in the config", c.Crew)
		}

		if c.Event.Event == plugin.Answered {
			return errors.New("event: an answered event is no card's")
		}

		if err := checkEvent(c.Event); err != nil {
			return fmt.Errorf("event: %w", err)
		}

		if k != "" && key(c.Crew, c.Event.ID) != k {
			return errors.New("not the card of its file name")
		}

		bound, dropped := h.argvs(cc).bind(c.Event)
		if len(dropped) > 0 || !reflect.DeepEqual(bound, c.Event) {
			return fmt.Errorf("event: answers not as the hub builds them (%v)", dropped)
		}

		for i, m := range c.Msgs {
			if m.ID <= 0 || m.At.IsZero() {
				return fmt.Errorf("msgs %d: no message", i)
			}

			if !revRe.MatchString(m.Rev) {
				return fmt.Errorf("msgs %d: rev %q", i, m.Rev)
			}
		}

		if c.Sending != nil && c.Sending.IsZero() {
			return errors.New("sending: no time")
		}

		if c.Closed != nil {
			if c.Closed.At.IsZero() {
				return errors.New("closed: no time")
			}

			switch c.Closed.How {
			case plugin.HowAnswered, plugin.HowDone, plugin.HowDropped, plugin.HowChosen, plugin.HowGone:
			default:
				return fmt.Errorf("closed: how %q", c.Closed.How)
			}

			if c.Sending != nil {
				return errors.New("closed while sending")
			}
		}

		return nil
	}
}

// argvs is how answers are built for a crew.
func (h *hub) argvs(cc CrewConf) argvs { return argvs{crew: cc.Crew, name: h.Name} }

// readCard reads a card: (card, true, nil), (zero, false, nil) when there is none, or the error (a *Corrupt one leaves
// the file as it is).
func (h *hub) readCard(k string) (Card, bool, error) {
	c, err := load(h.cardPath(k), h.checkCard(k))
	if missing(err) {
		return Card{}, false, nil
	}

	if err != nil {
		return Card{}, false, err
	}

	return c, true, nil
}

// writeCard saves a card, checked as it will be read.
func (h *hub) writeCard(c Card) error {
	k := key(c.Crew, c.Event.ID)

	return save(h.cardPath(k), c, h.checkCard(k))
}

// lastSent is when the card last went as its own message (zero: never).
func (c Card) lastSent() time.Time {
	if len(c.Msgs) == 0 {
		return time.Time{}
	}

	return c.Msgs[len(c.Msgs)-1].At
}

// msg is the card's message id, when it is one of its own.
func (c Card) msg(id int64) (Msg, bool) {
	for _, m := range c.Msgs {
		if m.ID == id {
			return m, true
		}
	}

	return Msg{}, false
}
