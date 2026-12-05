package cmd

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/shift"
)

// leadOf is the lead the role asking works under (the crew file's lead:), "" when it has none, is no role of the file, or its
// lead is not run on this node (placed elsewhere, or moving there): a question for a lead this node cannot reach goes to the
// owner, as every question did before leads.
func leadOf(s *shift.Shift, role string) string {
	r, err := s.Role(role)
	if err != nil || r.Lead == "" {
		return ""
	}

	if _, err := s.Role(r.Lead); err != nil || s.PlacedAway(r.Lead) != "" || s.MovingLine(r.Lead) != "" {
		return ""
	}

	return r.Lead
}

// baseRole is a role's name without its copy's number or its node: researcher#2 and lead@alpha (a role on another node, as a
// close or a reply from there names it) are researcher and lead.
func baseRole(name string) string {
	base, _, _ := strings.Cut(name, "#")
	base, _, _ = strings.Cut(base, "@")

	return base
}

// tellLead tells a worker's lead of a question the worker asked: one on its list (to answer, or lift to the owner), or one
// about security that went to the owner at once. A lead that is up is given a line that waits for its ack; one that is not is
// named to the dispatcher, whose send starts it, when the question waits on it (a security question is the owner's already, so
// nobody is told). It returns what the asker is told on stderr.
func tellLead(s *shift.Shift, lead string, ask asks.Ask) string {
	head := "«" + quoted(cmpTitle(ask), turnHeadMax) + "»"

	var line string

	if ask.ForOwner() {
		line = "[zmina] " + ask.Role + ", who works under you, asked the owner " + ask.ID + " " + head +
			": a question about security goes to him at once; his answer goes to " + ask.Role + "."
	} else {
		line = "[zmina] " + ask.Role + " asks you " + ask.ID + " " + head
		if ask.Rec != "" {
			line += " · recommended: «" + quoted(ask.Rec, turnAnswerMax) + "»"
		}

		line += ": answer it with zmina todo yes|done|answer " + ask.ID + ", or lift it to the owner with zmina todo lift " +
			ask.ID + " (zmina todo ls --to " + lead + " lists what waits on you; zmina show " + ask.ID + " shows it whole)."
	}

	where := ask.ID + " is on the list of your lead " + lead
	if ask.ForOwner() {
		where = ask.ID + " is on the owner's list (security), and your lead " + lead
	}

	if askerUp(s, lead) {
		if queueAsker(s, lead, ask, line) {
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

// cmpTitle is an ask's title, or its text when it has none.
func cmpTitle(a asks.Ask) string {
	if a.Title != "" {
		return a.Title
	}

	return a.Text
}

// leadAnswer closes an ask addressed to a role, answered by that role (a lead settling its worker's question): the worker is told
// as the owner's answer tells it, the dispatcher is not (the question was never on the owner's list). A park is the owner's list's,
// so a lead lifts what it cannot settle instead. The caller holds the state lock. It returns the line to print.
func leadAnswer(s *shift.Shift, from, action string, ask asks.Ask, words, recSum string) (string, error) {
	return answerAsLead(s, from, action, ask, words, recSum, false)
}

// farLeadAnswer is leadAnswer for a lead on another node, who reads no line printed here: the worker's line is owed in the same
// write as the close (asks.Store.CloseOwing) and queued whether the worker is up or not, so it reads it when it is next up; a full
// queue, or a state that does not save, leaves it owed, and each beat tries again (settleLapses).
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
		chose = "yes, your recommendation «" + quoted(ask.Rec, turnAnswerMax) + "»"
	case "done":
		chose = "done"
	case "answer":
		chose = "«" + quoted(words, turnAnswerMax) + "»"
	case "ignore":
		chose = "set aside"
	}

	note := ask.ID + " · " + action
	if action == "answer" {
		note += ": " + words
	}

	note += " — " + clip(ask.Text, 120) + " (answered by " + baseRole(from) + ", the asker's lead)"

	out := ask.ID + " · " + action
	asker := askerOf(s, ask, from)
	line := "[zmina] Your lead " + baseRole(from) + " answered your " + ask.ID + " («" + quoted(ask.Text, turnHeadMax) + "»): " +
		chose + ". It is recorded in the ledger (zmina log)."

	var err error

	switch {
	case owe && asker != "":
		l := asks.Lapse{Task: ask.Task, At: s.Now(), TaskDone: true, NoteDone: true, Asker: asker, Line: line}
		if ask, err = askStore(s.Crew).CloseOwing(ask.ID, st, words, answeredBy(s, from, ""), l, s.Now()); err != nil {
			return "", err
		}

		if settleAsker(s, ask) {
			out += " · told " + asker
		} else {
			out += " · " + asker + " is told by the next beat"
		}
	default:
		if ask, err = askStore(s.Crew).CloseBy(ask.ID, st, words, answeredBy(s, from, ""), s.Now()); err != nil {
			return "", err
		}

		if asker == "" {
			break
		}

		switch {
		case !askerUp(s, asker):
			out += " · " + asker + " is down: not told, send it the answer"
		case queueAsker(s, asker, ask, line):
			out += " · told " + asker

			s.Deliver()
		}
	}

	if err := markTaskAnswered(s, ask.ID, from, ""); err != nil {
		return "", err
	}

	s.Log(from, "answered", ask.Task, note)
	if err := ruleSettled(s, ask, false); err != nil {
		return "", err
	}

	return out, nil
}

// settleAsker queues the line closed ask still owes its asker (CloseOwing) and, once state.json holds it, takes the debt off the
// ask; what could not be queued or saved stays owed for the next beat (settleLapses). It reports whether the asker is told.
func settleAsker(s *shift.Shift, ask asks.Ask) bool {
	if ask.Lapse == nil {
		return true
	}

	l := *ask.Lapse
	if !tellLapsedAsker(s, ask, l) {
		return false
	}

	s.Deliver()

	ask.Lapse = nil
	if err := askStore(s.Crew).Put(ask); err != nil {
		s.Log("zmina", "lapse-failed", l.Task, ask.ID+": "+err.Error())
	}

	return true
}

// addressedAnswer is the check an answer to an ask addressed to a role passes: that role answers it (leadAnswer), and so does the
// owner (his hand, the page, a plugin in his voice), as any ask of his; nobody else does, nor records an answer for him on it.
// lead reports whether it is the addressee's own answer.
func addressedAnswer(ask asks.Ask, from, via string) (lead bool, err error) {
	to := ask.Addressee()

	switch {
	case to == "" || !ask.Open():
		return false, nil
	case baseRole(from) == to && via == "":
		return true, nil
	case from == "hand" || from == "ui" || via != "":
		return false, nil
	}

	return false, fmt.Errorf("%s is addressed to %s: %s answers it or lifts it to the owner (zmina todo lift %s)", ask.ID, to, to, ask.ID)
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
	case baseRole(s.Crew.Canonical(s.By)) != to:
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

	s.Log(s.By, "lifted", ask.Task, ask.ID+": from "+to+"'s list to the owner's — "+clip(ask.Text, 120))

	out := ask.ID + " · lifted to the owner"

	if asker := askerOf(s, ask, s.By); asker != "" && askerUp(s, asker) {
		line := "[zmina] Your lead " + to + " lifted your " + ask.ID + " («" + quoted(ask.Text, turnHeadMax) +
			"») to the owner: his answer comes to you when he gives it."
		if queueAsker(s, asker, ask, line) {
			out += " · told " + asker

			s.Deliver()
		}
	}

	return out, nil
}

// leadWaiting is how many open asks are addressed to role, the base of who runs the command: "" when none is or no role runs it.
func leadWaiting(s *shift.Shift) (role string, n int) {
	role = baseRole(s.Crew.Canonical(s.By))
	if role == "" || role == "hand" || role == "ui" {
		return "", 0
	}

	for _, a := range askStore(s.Crew).Pending() {
		if a.Addressee() == role {
			n++
		}
	}

	return role, n
}
