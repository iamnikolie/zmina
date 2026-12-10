package cmd

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/todoflow"
	"github.com/iamnikolie/zmina/internal/txt"
)

// tellLead tells a worker's lead of a question the worker asked: one on its list (to answer, or lift to the owner), or one
// about security that went to the owner at once. A lead that is up is given a line that waits for its ack; one that is not is
// named to the dispatcher, whose send starts it, when the question waits on it (a security question is the owner's already, so
// nobody is told). It returns what the asker is told on stderr.
func tellLead(s *shift.Shift, lead string, ask asks.Ask) string {
	head := "«" + todoflow.Quoted(todoflow.CmpTitle(ask), todoflow.TurnHeadMax) + "»"

	var line string

	if ask.ForOwner() {
		line = "[zmina] " + ask.Role + ", who works under you, asked the owner " + ask.ID + " " + head +
			": a question about security goes to him at once; his answer goes to " + ask.Role + "."
	} else {
		line = "[zmina] " + ask.Role + " asks you " + ask.ID + " " + head
		if ask.Rec != "" {
			line += " · recommended: «" + todoflow.Quoted(ask.Rec, turnAnswerMax) + "»"
		}

		line += ": answer it with zmina todo yes|done|answer " + ask.ID + ", or lift it to the owner with zmina todo lift " +
			ask.ID + " (zmina todo ls --to " + lead + " lists what waits on you; zmina show " + ask.ID + " shows it whole)."
	}

	where := ask.ID + " is on the list of your lead " + lead
	if ask.ForOwner() {
		where = ask.ID + " is on the owner's list (security), and your lead " + lead
	}

	if todoflow.AskerUp(s, lead) {
		if todoflow.QueueAsker(s, lead, ask, line) {
			s.Deliver()

			return where + " is told"
		}

		return where + " could not be told (zmina log)"
	}

	if ask.ForOwner() {
		return where + " is not up: not told"
	}

	note := ask.Role + "'s question " + ask.ID + " waits on its lead " + lead + ", which is not up: send it the question (zmina todo ls --to " + lead + ")"
	if _, err := s.Note("zmina", note, false); err != nil {
		s.Log(lead, "not-told", ask.Task, ask.ID+": "+err.Error())
	}

	return where + ", who is not up: the dispatcher is told"
}

// leadAnswer closes an ask addressed to a role, answered by that role (a lead settling its worker's question): the worker is told
// as the owner's answer tells it, the dispatcher is not (the question was never on the owner's list). A park is the owner's list's,
// so a lead lifts what it cannot settle instead. The caller holds the state lock. It returns the line to print.
func leadAnswer(s *shift.Shift, from, action string, ask asks.Ask, words, recSum string) (string, error) {
	return answerAsLead(s, from, action, ask, words, recSum, false)
}

// farLeadAnswer is leadAnswer for a lead on another node, who reads no line printed here: the worker's line is owed in the same
// write as the close (asks.Store.CloseOwing) and queued whether the worker is up or not, so it reads it when it is next up; a full
// queue, or a state that does not save, leaves it owed, and each beat tries again (todoflow.SettleLapses).
func farLeadAnswer(s *shift.Shift, from, action string, ask asks.Ask, words string) (string, error) {
	return answerAsLead(s, from, action, ask, words, "", true)
}

// answerAsLead is leadAnswer, and farLeadAnswer when owe is set.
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
		chose = "yes, your recommendation «" + todoflow.Quoted(ask.Rec, turnAnswerMax) + "»"
	case "done":
		chose = "done"
	case "answer":
		chose = "«" + todoflow.Quoted(words, turnAnswerMax) + "»"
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

func (a *app) todoLiftCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "lift <id>",
		Short: "Put a question addressed to you (a worker's, asked of its lead) on the owner's list",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// A worker's question kept on another node is lifted there, to the owner's list of that node (lead_across.go).
			ref, far, err := a.farID(args[0], "A-")

			switch {
			case err != nil:
				return err
			case far && !ref.here:
				return a.replyAcross(ref, "lift", "")
			case far:
				args[0] = ref.id
			}

			return a.withState(func(s *shift.Shift) error {
				out, err := a.liftAsk(s, args[0])
				if err != nil {
					return err
				}

				fmt.Fprintln(a.out, out)

				return nil
			})
		},
	}
}

// liftAsk puts an open ask addressed to a role on the owner's list: its addressee lifts it, or the owner's own hand. The ask keeps
// its id, class and words; a look's shelf counts from the lift (Looked), so it waits its whole shelf on him. The asker is told when
// it is up.
func (a *app) liftAsk(s *shift.Shift, id string) (string, error) {
	store := askStore(s.Crew)

	ask, err := store.Get(id)
	if err != nil {
		return "", err
	}

	to := ask.Addressee()

	switch {
	case !ask.Open():
		return "", fmt.Errorf("%s is %s already", ask.ID, ask.State)
	case to == "":
		return "", fmt.Errorf("%s is on the owner's list already", ask.ID)
	case todoflow.BaseRole(s.Crew.Canonical(s.By)) != to:
		if err := a.ownerHandIn(s, "todo lift of a question addressed to "+to); err != nil {
			return "", errors.Join(fmt.Errorf("%s is addressed to %s: %s lifts it, or the owner", ask.ID, to, to), err)
		}
	}

	ask.To = ""

	if ask.Looks() {
		ask.Looked = s.Now()
	}

	ask.Updated = s.Now()
	if err := store.Put(ask); err != nil {
		return "", err
	}

	s.Log(s.By, "lifted", ask.Task, ask.ID+": from "+to+"'s list to the owner's — "+txt.Clip(ask.Text, 120))

	out := ask.ID + " · lifted to the owner"

	if asker := todoflow.AskerOf(s, ask, s.By); asker != "" && todoflow.AskerUp(s, asker) {
		line := "[zmina] Your lead " + to + " lifted your " + ask.ID + " («" + todoflow.Quoted(ask.Text, todoflow.TurnHeadMax) +
			"») to the owner: his answer comes to you when he gives it."
		if todoflow.QueueAsker(s, asker, ask, line) {
			out += " · told " + asker

			s.Deliver()
		}
	}

	return out, nil
}
