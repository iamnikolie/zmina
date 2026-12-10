package todoanswer

import (
	"fmt"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/todoflow"
	"github.com/iamnikolie/zmina/internal/txt"
)

// LeadAnswer closes an ask addressed to a role, answered by that role (a lead settling its worker's question): the worker is told
// as the owner's answer tells it, the dispatcher is not (the question was never on the owner's list). A park is the owner's list's,
// so a lead lifts what it cannot settle instead. The caller holds the state lock. It returns the line to print.
func LeadAnswer(s *shift.Shift, from, action string, ask asks.Ask, words, recSum string) (string, error) {
	return answerAsLead(s, from, action, ask, words, recSum, false)
}

// FarLeadAnswer is LeadAnswer for a lead on another node, who reads no line printed here: the worker's line is owed in the same
// write as the close (asks.Store.CloseOwing) and queued whether the worker is up or not, so it reads it when it is next up; a full
// queue, or a state that does not save, leaves it owed, and each beat tries again (todoflow.SettleLapses).
func FarLeadAnswer(s *shift.Shift, from, action string, ask asks.Ask, words string) (string, error) {
	return answerAsLead(s, from, action, ask, words, "", true)
}

// answerAsLead is LeadAnswer, and FarLeadAnswer when owe is set.
func answerAsLead(s *shift.Shift, from, action string, ask asks.Ask, words, recSum string, owe bool) (string, error) {
	st, ok := map[string]asks.State{"yes": asks.Yes, "done": asks.Done, "answer": asks.Answered, "ignore": asks.Ignored}[action]
	if !ok {
		return "", fmt.Errorf("%s waits on you, not on the owner: answer it, or lift it to him (zmina todo lift %s)", ask.ID, ask.ID)
	}

	if action == "yes" && ask.Rec == "" {
		return "", fmt.Errorf("%s has no recommendation to say yes to: answer it", ask.ID)
	}

	if err := yesShown(ask, action, "", recSum); err != nil {
		return "", err
	}

	var chose string

	switch action {
	case "yes":
		chose = "yes, your recommendation «" + todoflow.Quoted(ask.Rec, todoflow.TurnAnswerMax) + "»"
	case "done":
		chose = "done"
	case "answer":
		chose = "«" + todoflow.Quoted(words, todoflow.TurnAnswerMax) + "»"
	case "ignore":
		chose = "set aside"
	}

	note := ask.ID + " · " + action
	if action == "answer" {
		note += ": " + words
	}

	note += " — " + txt.Clip(ask.Text, 120) + " (answered by " + todoflow.BaseRole(from) + ", the asker's lead)"

	out := ask.ID + " · " + action
	asker := todoflow.AskerOf(s, ask, from)
	line := "[zmina] Your lead " + todoflow.BaseRole(from) + " answered your " + ask.ID + " («" + todoflow.Quoted(ask.Text, todoflow.TurnHeadMax) + "»): " +
		chose + ". It is recorded in the ledger (zmina log)."

	var err error

	switch {
	case owe && asker != "":
		l := asks.Lapse{Task: ask.Task, At: s.Now(), TaskDone: true, NoteDone: true, Asker: asker, Line: line}
		if ask, err = askStore(s.Crew).CloseOwing(ask.ID, st, words, todoflow.AnsweredBy(s, from, ""), l, s.Now()); err != nil {
			return "", err
		}

		if todoflow.SettleAsker(s, ask) {
			out += " · told " + asker
		} else {
			out += " · " + asker + " is told by the next beat"
		}
	default:
		if ask, err = askStore(s.Crew).CloseBy(ask.ID, st, words, todoflow.AnsweredBy(s, from, ""), s.Now()); err != nil {
			return "", err
		}

		if asker == "" {
			break
		}

		switch {
		case !todoflow.AskerUp(s, asker):
			out += " · " + asker + " is down: not told, send it the answer"
		case todoflow.QueueAsker(s, asker, ask, line):
			out += " · told " + asker

			s.Deliver()
		}
	}

	if err := todoflow.MarkTaskAnswered(s, ask.ID, from, ""); err != nil {
		return "", err
	}

	s.Log(from, "answered", ask.Task, note)
	if err := rulework.RuleSettled(s, ask, false); err != nil {
		return "", err
	}

	return out, nil
}
