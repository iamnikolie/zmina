package rulework

import (
	"fmt"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/todoflow"
	"github.com/iamnikolie/zmina/internal/txt"
)

// ruleShadowLog writes the event that an answer was compared with the rule's verdict: what the rule said, who answered and how,
// and whether they agree. Nothing when it was not compared.
func ruleShadowLog(s *shift.Shift, a asks.Ask) {
	r := a.Rule
	if r == nil || r.Agreed == "" {
		return
	}

	answered := map[asks.State]string{asks.Yes: "yes", asks.Answered: "in words", asks.Done: "done", asks.Parked: "later",
		asks.Ignored: "set aside"}[a.State]

	s.Log("zmina", "rule-shadow", a.Task, fmt.Sprintf("%s · rule %s v%d said %s, %s answered %s: %s", a.ID, r.Kind, r.Version,
		r.Answer, txt.Dash(a.ClosedBy), txt.Dash(answered), r.Agreed))
}

// OwnerDecided reports whether the answer an ask's rule is compared with is the owner's: his own ask answered (by him, through
// a plugin or the page, or a role recording what he said), or his redo of a decided item. A decided item a role took, and a
// worker's ask its lead answered, are a role's.
func OwnerDecided(a asks.Ask) bool {
	if a.Kind == asks.Decided {
		return a.State == asks.Answered
	}

	return a.To == "" || !strings.HasPrefix(a.ClosedBy, "role "+todoflow.BaseRole(a.To))
}

// RuleSettled is what follows a shadow rule's comparison: the rule-shadow event; on a look, its answer carried to the item it is
// about (the owner's answer is that item's baseline); on an item a role or a lead decided and the rule did not agree with, one
// look for the owner, the verdict kept from it until he answers. An agreement adds none. byOwner: the answer compared is his.
func RuleSettled(s *shift.Shift, a asks.Ask, byOwner bool) error {
	r := a.Rule
	if r == nil || r.Agreed == "" {
		return nil
	}

	ruleShadowLog(s, a)

	switch {
	case r.Of != "":
		item, err := (&asks.Store{Dir: s.Crew.Layout().Asks(), Rename: s.Crew.Canonical}).Get(r.Of)
		if err != nil || item.Rule == nil {
			return nil //nolint:nilerr // the item is gone: nothing to carry the answer to
		}

		item.Rule.Agreed = r.Agreed

		return (&asks.Store{Dir: s.Crew.Layout().Asks(), Rename: s.Crew.Canonical}).Put(item)
	case byOwner || r.Agreed == asks.RuleAgree || r.Look != "":
		return nil
	}

	look, err := s.Asks.Add(ruleLook(a, lookRole(s, a)), s.Now())
	if err != nil {
		return err
	}

	a.Rule.Look = look.ID
	if err := (&asks.Store{Dir: s.Crew.Layout().Asks(), Rename: s.Crew.Canonical}).Put(a); err != nil {
		return err
	}

	s.Log("zmina", "rule-look", a.Task, look.ID+" · a look for the owner on "+a.ID)

	return nil
}

// lookRole is the role a seat item is about (its task's role, without the copy number); "" for any other kind or a task gone.
func lookRole(s *shift.Shift, a asks.Ask) string {
	if a.Rule == nil || a.Rule.Kind != rule.KindSeat {
		return ""
	}

	t, err := (&task.Store{Dir: s.Crew.Layout().Tasks(), Rename: s.Crew.Canonical}).Get(a.Task)
	if err != nil {
		return ""
	}

	base, _, _ := shift.SplitInstance(t.Role)

	return base
}

// ruleLook is the look put to the owner on an item a role decided otherwise than the rule: the same question, put to him, with
// what the decider did, and the verdict kept on it hidden until he answers. On accept a yes takes the work into local main; on
// seat (role: the task's role) it is one more instance of the role; on crew-sync the push to the ask's node.
func ruleLook(a asks.Ask, role string) asks.Ask {
	took, _ := a.Baseline()

	decider, did := todoflow.BaseRole(a.Role), "took it"
	if a.Kind != asks.Decided {
		decider = strings.TrimPrefix(a.ClosedBy, "role ")
	}

	if !took {
		did = "did not take it"
		if a.Answer != "" {
			did = "answered «" + txt.Clip(a.Answer, 120) + "»"
		}
	}

	rr := *a.Rule
	rr.Agreed, rr.Look, rr.Of, rr.Facts = "", "", a.ID, slices.Clone(a.Rule.Facts)

	title, question, rec := "Look: "+a.Task+" into local main?", "Should "+a.Task+"'s reviewed work go into local main?",
		"merge it into local main"
	switch {
	case rr.Branch != "":
		// A batch: how many tasks only; which, and the facts that failed, he sees after he answers.
		n := BatchMembers(rr.Facts)
		batch := fmt.Sprintf("%s (%d %s)", rr.Branch, n, txt.Plural(n, "task", "tasks"))
		title, question = "Look: "+batch+" into local main?", "Should "+batch+" go into local main?"
	case rr.Kind == rule.KindSeat:
		role = txt.Dash(role)
		title, question, rec = "Look: one more "+role+" for "+a.Task+"?",
			"Should "+role+" get one more instance for "+a.Task+", queued at a busy one?", "add one instance of "+role
	case MeaningKind(rr.Kind):
		k, _ := rule.MeaningOf(rr.Kind)
		title, question, rec = "Look: accept the "+k+" draft?", "Should the "+k+" draft "+txt.Dash(rr.Draft)+" be accepted?", "accept it"
	case rr.Kind == rule.KindCrewSync:
		node := "the node"
		if a.Action != nil && a.Action.Node != "" {
			node = a.Action.Node
		}

		title, question, rec = "Look: crew push "+node+"?", "Should this crew's file have been pushed to "+node+"?", "push it"
	}

	return asks.Ask{Kind: asks.Decision, Class: asks.Look, Role: "zmina", By: "zmina rules", Task: a.Task, Project: a.Project,
		Title: title,
		Text: fmt.Sprintf("%s (%s) decided by %s, who %s. %s Your answer is the one the rule is measured by.", a.ID,
			txt.Clip(oneLine(a.Text), 160), txt.Dash(decider), did, question),
		Rec: rec, Rule: &rr}
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
