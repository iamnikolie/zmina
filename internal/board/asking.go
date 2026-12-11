package board

import (
	"strings"

	"github.com/iamnikolie/zmina/internal/shift"
)

// AskingOf is every role of the snapshot's crews that stands at a question on its own screen, by crew key and role:
// up, its session waiting, and its screen showing a dialog or its session saying it waits on a question put to the
// owner. A peer's roles are read the same way, from the views its crew/status sent.
func AskingOf(s Snapshot) map[[2]string]*Asking {
	out := map[[2]string]*Asking{}

	for i := range s.Crews {
		cv := &s.Crews[i]
		if cv.Retired {
			continue
		}

		for _, r := range cv.Roles {
			if r.State != shift.PresenceUp || r.Status != "waiting" || r.Dialog == nil && r.WaitingFor != shift.WaitQuestion {
				continue
			}

			t := talkOf(cv, r.Role)
			q := &Asking{Role: r.Role, Node: t.Node, Crew: t.Crew, Kind: r.WaitingFor, Since: r.Since}

			if d := r.Dialog; d != nil {
				q.Question, q.ID, q.Subject, q.Multi = strings.TrimSpace(d.Question), d.ID, d.Subject, d.Multi
				for _, o := range d.Options {
					q.Options = append(q.Options, o.Label)
				}
			}

			out[[2]string{cv.Key, r.Role}] = q
		}
	}

	return out
}

// talkOf is where a role of the crew is talked to, as the chat page names it: a peer's crew by its node and its own key
// there.
func talkOf(cv *CrewView, role string) CardTalk {
	t := CardTalk{Crew: cv.Key, Role: role}
	if cv.Remote {
		t.Node, t.Crew = cv.Node, strings.TrimPrefix(cv.Key, cv.Node+"/")
	}

	return t
}

// fromOf is who the line a role's turn began with came from, empty when none is known.
func fromOf(on *MapLine) string {
	if on == nil {
		return ""
	}

	return on.From
}
