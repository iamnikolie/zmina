package todoflow

import (
	"errors"
	"regexp"
	"slices"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/shift"
)

// ErrAskShape is what a role's question to the owner is refused with when he could only answer it in words: a question
// goes as a decision with the answers he can pick, so he weighs them on his phone instead of writing one or taking a
// yes he did not read.
var ErrAskShape = errors.New("a question to the owner")

// ShapeAsk refuses a question a role puts to the owner itself in a shape he can only answer in words: a decision with
// fewer than two --option, a recommendation that is none of its options, or a check (something only he can do) whose
// words ask him something. The owner's hand, a session of another crew and a name the crew does not know ask as
// before, as do a question to a lead and a typed ask (the caller passes neither).
func ShapeAsk(s *shift.Shift, ask asks.Ask) error {
	if _, err := s.Crew.Role(route.Base(s.Crew.Canonical(ask.By))); err != nil {
		return nil //nolint:nilerr // not a role of this crew: its question goes as before
	}

	how := "give each answer the owner can pick with --option, a few words each (2 to 4), and the one you recommend " +
		"with --rec, word for word one of them; what each answer leads to goes in the text or the option's words"

	switch {
	case ask.Kind == asks.Check && asksSomething(ask.Title+" "+ask.Text):
		return errors.Join(ErrAskShape, errors.New("a check is something only the owner can do, and this one asks him "+
			"something: ask it as a decision: "+how))
	case ask.Kind == asks.Decision && len(ask.Options) < 2:
		return errors.Join(ErrAskShape, errors.New("a decision needs the answers he can pick: "+how))
	case ask.Kind == asks.Decision && ask.Rec != "" && !slices.Contains(ask.Options, ask.Rec):
		return errors.Join(ErrAskShape, errors.New("--rec must be one of the --option texts, word for word"))
	}

	return nil
}

// questionEnd is a question mark that ends a sentence: before a space or the end, never one inside a link's query.
var questionEnd = regexp.MustCompile(`[?？](\s|$)`)

// asksSomething reports whether the words put a question: a question mark ends one of their sentences.
func asksSomething(s string) bool { return questionEnd.MatchString(s) }
