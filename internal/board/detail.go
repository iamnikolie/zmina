package board

import (
	"fmt"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/todolist"
	"github.com/iamnikolie/zmina/internal/work"
)

// CardDetail is what a card opens to: what was asked, what it needs of the owner, and where its role is to talk to.
type CardDetail struct {
	Kind    string         `json:"kind"`
	ID      string         `json:"id,omitempty"`
	Title   string         `json:"title"`
	Asked   string         `json:"asked,omitempty"`
	Note    string         `json:"note,omitempty"`
	State   string         `json:"state,omitempty"`
	On      string         `json:"on,omitempty"`
	Project string         `json:"project,omitempty"`
	URL     string         `json:"url,omitempty"`
	Created time.Time      `json:"created,omitzero"`
	Updated time.Time      `json:"updated,omitzero"`
	Needs   *todolist.Item `json:"needs,omitempty"`
	Talk    CardTalk       `json:"talk"`
	// Lang is the crew's owner_lang, empty when its file names none.
	Lang string `json:"lang,omitempty"`
}

// CardDetailOf is the card id names in the crew at, read from the snapshot; false when there is none.
func CardDetailOf(s Snapshot, at, id string) (CardDetail, bool) {
	var cv *CrewView

	for i := range s.Crews {
		if s.Crews[i].Key == at {
			cv = &s.Crews[i]
		}
	}

	if cv == nil || id == "" {
		return CardDetail{}, false
	}

	talk := func(role string) CardTalk {
		t := CardTalk{Crew: at, Role: role}
		if cv.Remote {
			t.Node, t.Crew = cv.Node, strings.TrimPrefix(at, cv.Node+"/")
		}

		return t
	}

	d, ok := cardOf(s, cv, at, id, talk)
	d.Lang = cv.OwnerLang

	return d, ok
}

// cardOf is CardDetailOf once the crew is found.
func cardOf(s Snapshot, cv *CrewView, at, id string, talk func(string) CardTalk) (CardDetail, bool) {
	if role, ok := strings.CutPrefix(id, "@"); ok {
		for _, r := range cv.Roles {
			if r.Role == role && r.Opened != nil {
				return CardDetail{Kind: "talk", Title: r.Opened.Head, Talk: talk(role)}, true
			}
		}

		return CardDetail{Kind: "talk", Title: role, Talk: talk(role)}, true
	}

	for _, w := range s.Works {
		if w.Crew == at && w.ID == id {
			return workDetail(s, w, talk), true
		}
	}

	for _, w := range s.Work {
		if w.Crew == at && w.ID == id {
			return CardDetail{Kind: "task", ID: w.ID, Title: w.Title, Asked: w.Why, Note: w.Note, State: string(w.State), On: w.On,
				Project: w.Project, URL: w.URL, Created: w.Created, Updated: w.Updated, Needs: w.Needs, Talk: talk(w.Role)}, true
		}
	}

	for _, t := range s.Todo {
		if t.Crew == at && t.ID == id {
			it := t

			return CardDetail{Kind: "ask", ID: t.ID, Title: t.Title, Asked: t.Text, Project: t.Project, URL: t.URL,
				Created: t.Created, Needs: &it, Talk: talk(t.Role)}, true
		}
	}

	for _, d := range cv.Done {
		if d.ID == id {
			return CardDetail{Kind: "task", ID: d.ID, Title: d.Title, State: "done", Updated: d.At, Talk: talk(d.Role)}, true
		}
	}

	return CardDetail{}, false
}

// workDetail is a work's card said from its record: what changes, why, the done check, its steps and parts, what it waits
// on and what it asks the owner. The talk goes to the role of its open step, if one is open.
func workDetail(s Snapshot, w WorkItem, talk func(string) CardTalk) CardDetail {
	st := w.Status
	rec := fmt.Sprintf("What changes for the owner: %s\nWhy: %s\nDone when: %s\nSteps done: %d of %d\nParts done: %d of %d",
		w.Title, w.Why, w.DoneWhen, st.StepsDone, st.Steps, st.PartsDone, st.Parts)

	for _, p := range PartsOf(s.Works, w) {
		rec += fmt.Sprintf("\nPart: %s (%s: %s)", p.Title, p.Status.State, p.Status.Now)
	}

	d := CardDetail{Kind: "work", ID: w.ID, Title: w.Title, Asked: rec, Note: st.Now, State: string(st.State), Project: w.Project,
		Created: w.Created, Updated: w.Updated}

	if st.State == work.Waiting {
		d.On = strings.TrimSpace(st.WaitsOn + " " + st.WaitsWhat)
	}

	steps := map[string]bool{}
	for _, id := range w.Steps {
		steps[id] = true
	}

	for _, t := range s.Todo {
		if t.Crew == w.Crew && !t.Decided() && (t.AboutWork(w.ID) || t.Task != "" && steps[t.Task]) {
			it := t
			d.Needs = &it

			break
		}
	}

	role := ""

	for _, t := range s.Work {
		if t.Crew == w.Crew && steps[t.ID] {
			role = t.Role

			break
		}
	}

	if role != "" {
		d.Talk = talk(role)
	}

	return d
}
