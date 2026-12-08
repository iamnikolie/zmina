package cmd

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"
)

// The board's columns, left to right: what waits on the owner, what a role is at now, what is handed and waits its
// turn or someone else, and what was done today.
const (
	boardYou   = "you"
	boardWork  = "work"
	boardQueue = "queue"
	boardDone  = "done"
)

// uiCard is one piece of work on the board: a task, a talk (a role at work on a line that is about no task) or an
// ask of the owner's that no task carries.
type uiCard struct {
	Key string `json:"key"`
	// At is the crew's key on this page (node/crew for another node's), which the card's details are asked by.
	At     string `json:"at"`
	Kind   string `json:"kind"` // task | talk | ask
	Column string `json:"column"`
	ID     string `json:"id,omitempty"`
	Title  string `json:"title"`
	Org    string `json:"org,omitempty"`
	Crew   string `json:"crew"`
	Node   string `json:"node,omitempty"`
	Role   string `json:"role,omitempty"`
	// From is where a talk's line came from (owner, zmina, a session's name); On who a queued task waits on.
	From    string `json:"from,omitempty"`
	On      string `json:"on,omitempty"`
	Project string `json:"project,omitempty"`
	// Decide marks an ask that wants a decision, not a look.
	Decide bool `json:"decide,omitempty"`
	// Since is when the card's state began, as near as is known: the role's status for work, the last change for a
	// task, the ask's creation, the close for done.
	Since time.Time `json:"since,omitzero"`
}

// uiBoard is the board's stream: the organizations in order and every card.
type uiBoard struct {
	Version string    `json:"version"`
	Now     time.Time `json:"now"`
	Self    string    `json:"self,omitempty"`
	Orgs    []string  `json:"orgs"`
	Cards   []uiCard  `json:"cards"`
}

// working reports a role status that is at work: busy, running a command, or saying so on its screen.
func working(status string) bool { return status == "busy" || status == "shell" || status == "working" }

// boardOf lays the snapshot out as the board. A task is at work when a role at work now is on it (the map's reading of
// the role, mapOf), else queued, unless it waits on the owner; a role at work on no task is a talk.
func boardOf(s uiSnapshot, orgs []uiMapOrg) uiBoard {
	b := uiBoard{Version: s.Version, Now: s.Now, Self: s.Self, Orgs: []string{}, Cards: []uiCard{}}
	for _, o := range orgs {
		b.Orgs = append(b.Orgs, o.Name)
	}

	m := mapOf(s, orgs)

	type crewAt struct{ name, org, node string }

	crews := map[string]crewAt{}
	at := map[[2]string]time.Time{} // crew key, task id → since its role is at it

	for _, c := range m.Crews {
		crews[c.Key] = crewAt{c.Name, c.Org, c.Node}

		for _, r := range c.Roles {
			if r.State != "up" || !working(r.Status) {
				continue
			}

			switch {
			case r.Task != nil:
				at[[2]string{c.Key, r.Task.ID}] = r.Since
			case r.On != nil:
				b.Cards = append(b.Cards, uiCard{Key: c.Key + "/@" + r.Role, At: c.Key, ID: "@" + r.Role, Kind: "talk", Column: boardWork, Title: r.On.Head,
					Org: c.Org, Crew: c.Name, Node: c.Node, Role: r.Role, From: r.On.From, Since: r.Since})
			}
		}
	}

	card := func(crew, kind, id, title string) uiCard {
		c := crews[crew]

		return uiCard{Key: crew + "/" + id, At: crew, Kind: kind, ID: id, Title: title, Org: c.org, Crew: c.name, Node: c.node}
	}

	for _, w := range s.Work {
		if _, ok := crews[w.Crew]; !ok {
			continue // a retired crew's
		}

		c := card(w.Crew, "task", w.ID, w.Title)
		c.Role, c.Project, c.Since = w.Role, w.Project, w.Updated

		switch since, ok := at[[2]string{w.Crew, w.ID}]; {
		case w.Lane == "you":
			c.Column = boardYou
		case ok:
			c.Column, c.Since = boardWork, since
		default:
			c.Column, c.On = boardQueue, w.On
		}

		b.Cards = append(b.Cards, c)
	}

	// An ask no task carries is a card of its own; one about a task is that task's card, already on the board.
	for _, t := range s.Todo {
		if t.Task != "" || (t.Kind != "decision" && t.Kind != "check") {
			continue
		}

		if _, ok := crews[t.Crew]; !ok {
			continue
		}

		title := t.Title
		if title == "" {
			title = t.Text
		}

		c := card(t.Crew, "ask", t.ID, title)
		c.Column, c.Role, c.Project, c.Decide, c.Since = boardYou, t.Role, t.Project, t.Decide, t.Created
		b.Cards = append(b.Cards, c)
	}

	for _, cv := range s.Crews {
		if _, ok := crews[cv.Key]; !ok {
			continue
		}

		for _, d := range cv.Done {
			c := card(cv.Key, "task", d.ID, d.Title)
			c.Column, c.Role, c.Since = boardDone, d.Role, d.At
			b.Cards = append(b.Cards, c)
		}
	}

	// The owner's column puts first what holds a role (a task waiting on him), then the decisions asked, then the
	// looks; every column is newest first inside that.
	weight := func(c uiCard) int {
		switch {
		case c.Column != boardYou || c.Kind == "task":
			return 0
		case c.Decide:
			return 1
		}

		return 2
	}

	sort.SliceStable(b.Cards, func(i, j int) bool {
		ci, cj := b.Cards[i], b.Cards[j]
		if wi, wj := weight(ci), weight(cj); wi != wj {
			return wi < wj
		}

		return ci.Since.After(cj.Since)
	})

	return b
}

// uiBoardJSON turns the cockpit snapshot's JSON into the board's; a snapshot that does not read gives an empty board.
func uiBoardJSON(raw []byte) []byte {
	var s uiSnapshot
	_ = json.Unmarshal(raw, &s)

	out, _ := json.Marshal(boardOf(s, uiOrgs()))

	return out
}

// uiCardDetail is what a card opens to: what was asked, what it needs of the owner, and where its role is to talk to.
type uiCardDetail struct {
	Kind    string     `json:"kind"`
	ID      string     `json:"id,omitempty"`
	Title   string     `json:"title"`
	Asked   string     `json:"asked,omitempty"`
	Note    string     `json:"note,omitempty"`
	State   string     `json:"state,omitempty"`
	On      string     `json:"on,omitempty"`
	Project string     `json:"project,omitempty"`
	URL     string     `json:"url,omitempty"`
	Created time.Time  `json:"created,omitzero"`
	Updated time.Time  `json:"updated,omitzero"`
	Needs   *todoItem  `json:"needs,omitempty"`
	Talk    uiCardTalk `json:"talk"`
	// Lang is the crew's owner_lang, empty when its file names none.
	Lang string `json:"lang,omitempty"`
}

// uiCardTalk is the role a card's talk goes to, as the chat page names it: the node ("" for this one), the crew's key
// there and the role.
type uiCardTalk struct {
	Node string `json:"node"`
	Crew string `json:"crew"`
	Role string `json:"role"`
}

// cardDetail is the card id names in the crew at, read from the snapshot; false when there is none.
func cardDetail(s uiSnapshot, at, id string) (uiCardDetail, bool) {
	var cv *uiCrewView

	for i := range s.Crews {
		if s.Crews[i].Key == at {
			cv = &s.Crews[i]
		}
	}

	if cv == nil || id == "" {
		return uiCardDetail{}, false
	}

	talk := func(role string) uiCardTalk {
		t := uiCardTalk{Crew: at, Role: role}
		if cv.Remote {
			t.Node, t.Crew = cv.Node, strings.TrimPrefix(at, cv.Node+"/")
		}

		return t
	}

	d, ok := cardOf(s, cv, at, id, talk)
	d.Lang = cv.OwnerLang

	return d, ok
}

// cardOf is cardDetail once the crew is found.
func cardOf(s uiSnapshot, cv *uiCrewView, at, id string, talk func(string) uiCardTalk) (uiCardDetail, bool) {
	if role, ok := strings.CutPrefix(id, "@"); ok {
		for _, r := range cv.Roles {
			if r.Role == role && r.Opened != nil {
				return uiCardDetail{Kind: "talk", Title: r.Opened.Head, Talk: talk(role)}, true
			}
		}

		return uiCardDetail{Kind: "talk", Title: role, Talk: talk(role)}, true
	}

	for _, w := range s.Work {
		if w.Crew == at && w.ID == id {
			return uiCardDetail{Kind: "task", ID: w.ID, Title: w.Title, Asked: w.Why, Note: w.Note, State: string(w.State), On: w.On,
				Project: w.Project, URL: w.URL, Created: w.Created, Updated: w.Updated, Needs: w.Needs, Talk: talk(w.Role)}, true
		}
	}

	for _, t := range s.Todo {
		if t.Crew == at && t.ID == id {
			it := t

			return uiCardDetail{Kind: "ask", ID: t.ID, Title: t.Title, Asked: t.Text, Project: t.Project, URL: t.URL,
				Created: t.Created, Needs: &it, Talk: talk(t.Role)}, true
		}
	}

	for _, d := range cv.Done {
		if d.ID == id {
			return uiCardDetail{Kind: "task", ID: d.ID, Title: d.Title, State: "done", Updated: d.At, Talk: talk(d.Role)}, true
		}
	}

	return uiCardDetail{}, false
}

// uiBoardRoutes adds the board's stream, cut from the shared snapshot, and a card's details.
func (a *app) uiBoardRoutes(mux *http.ServeMux, shared func() []byte) {
	mux.HandleFunc("GET /api/board/stream", func(w http.ResponseWriter, r *http.Request) {
		a.uiStream(w, r, func() []byte { return uiBoardJSON(shared()) })
	})
	mux.HandleFunc("GET /api/board/card", func(w http.ResponseWriter, r *http.Request) {
		var s uiSnapshot
		_ = json.Unmarshal(shared(), &s)

		d, ok := cardDetail(s, r.URL.Query().Get("at"), r.URL.Query().Get("id"))
		if !ok {
			http.Error(w, "no such card on the board", http.StatusNotFound)

			return
		}

		writeJSON(w, d)
	})
}
