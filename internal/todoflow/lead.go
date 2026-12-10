package todoflow

import (
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/shift"
)

// LeadOf is the lead the role asking works under (the crew file's lead:), "" when it has none, is no role of the file, or its
// lead is not run on this node (placed elsewhere, or moving there): a question for a lead this node cannot reach goes to the
// owner, as every question did before leads.
func LeadOf(s *shift.Shift, role string) string {
	r, err := s.Role(role)
	if err != nil || r.Lead == "" {
		return ""
	}

	if _, err := s.Role(r.Lead); err != nil || s.PlacedAway(r.Lead) != "" || s.MovingLine(r.Lead) != "" {
		return ""
	}

	return r.Lead
}

// BaseRole is a role's name without its copy's number or its node: researcher#2 and lead@alpha (a role on another node, as a
// close or a reply from there names it) are researcher and lead.
func BaseRole(name string) string {
	base, _, _ := strings.Cut(name, "#")
	base, _, _ = strings.Cut(base, "@")

	return base
}

// CmpTitle is an ask's title, or its text when it has none.
func CmpTitle(a asks.Ask) string {
	if a.Title != "" {
		return a.Title
	}

	return a.Text
}

// SettleAsker queues the line closed ask still owes its asker (CloseOwing) and, once state.json holds it, takes the debt off the
// ask; what could not be queued or saved stays owed for the next beat (SettleLapses). It reports whether the asker is told.
func SettleAsker(s *shift.Shift, ask asks.Ask) bool {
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

// AddressedAnswer is the check an answer to an ask addressed to a role passes: that role answers it (todoanswer.LeadAnswer), and so does the
// owner (his hand, the page, a plugin in his voice), as any ask of his; nobody else does, nor records an answer for him on it.
// lead reports whether it is the addressee's own answer.
func AddressedAnswer(ask asks.Ask, from, via string) (lead bool, err error) {
	to := ask.Addressee()

	switch {
	case to == "" || !ask.Open():
		return false, nil
	case BaseRole(from) == to && via == "":
		return true, nil
	case from == "hand" || from == "ui" || via != "":
		return false, nil
	}

	return false, fmt.Errorf("%s is addressed to %s: %s answers it or lifts it to the owner (zmina todo lift %s)", ask.ID, to, to, ask.ID)
}

// LeadWaiting is how many open asks are addressed to role, the base of who runs the command: "" when none is or no role runs it.
func LeadWaiting(s *shift.Shift) (role string, n int) {
	role = BaseRole(s.Crew.Canonical(s.By))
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

// TellLead tells a worker's lead of a question the worker asked: one on its list (to answer, or lift to the owner), or one
// about security that went to the owner at once. A lead that is up is given a line that waits for its ack; one that is not is
// named to the dispatcher, whose send starts it, when the question waits on it (a security question is the owner's already, so
// nobody is told). It returns what the asker is told on stderr.
func TellLead(s *shift.Shift, lead string, ask asks.Ask) string {
	head := "«" + Quoted(CmpTitle(ask), TurnHeadMax) + "»"

	var line string

	if ask.ForOwner() {
		line = "[zmina] " + ask.Role + ", who works under you, asked the owner " + ask.ID + " " + head +
			": a question about security goes to him at once; his answer goes to " + ask.Role + "."
	} else {
		line = "[zmina] " + ask.Role + " asks you " + ask.ID + " " + head
		if ask.Rec != "" {
			line += " · recommended: «" + Quoted(ask.Rec, TurnAnswerMax) + "»"
		}

		line += ": answer it with zmina todo yes|done|answer " + ask.ID + ", or lift it to the owner with zmina todo lift " +
			ask.ID + " (zmina todo ls --to " + lead + " lists what waits on you; zmina show " + ask.ID + " shows it whole)."
	}

	where := ask.ID + " is on the list of your lead " + lead
	if ask.ForOwner() {
		where = ask.ID + " is on the owner's list (security), and your lead " + lead
	}

	if AskerUp(s, lead) {
		if QueueAsker(s, lead, ask, line) {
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
