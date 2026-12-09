package cmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/work"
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
	Kind   string `json:"kind"` // work | task | talk | ask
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
	// A work's card says what is happening now (Now), how many of its steps and parts are done (Done of Of), and asks
	// the owner (Asked) when it or a part of it waits on him.
	Now   string `json:"now,omitempty"`
	Done  int    `json:"done,omitempty"`
	Of    int    `json:"of,omitempty"`
	Asked string `json:"asked,omitempty"`
	// Roles are the roles at work now on the card: a task's role, or every role on a step of a work or of its parts.
	Roles []string `json:"roles,omitempty"`
	// Waits is why a queued card waits, as one word the board filters by: later (parked), owner, outside, date, work
	// (another work), pace (plan limits), role (a role or person), turn (nothing holds it; no role has taken it yet).
	Waits string `json:"waits,omitempty"`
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
	// Busy is every role at work now, with what it is on and the card that holds it.
	Busy []uiBusy `json:"busy"`
	// Seats is every role of every crew shown, up or down, with its face: the board names its people by them.
	Seats []uiSeat `json:"seats"`
}

// uiSeat is one role of one crew, as a person: its state is work (at work now), you (its screen waits on the owner),
// idle (up, nothing to do) or off (down).
type uiSeat struct {
	At    string    `json:"at"`
	Org   string    `json:"org,omitempty"`
	Crew  string    `json:"crew"`
	Role  string    `json:"role"`
	State string    `json:"state"`
	Face  int       `json:"face,omitempty"`
	Since time.Time `json:"since,omitzero"`
}

// uiBusy is one role at work now: on a task (ID, Title), or on a line about no task (Title alone).
type uiBusy struct {
	At    string    `json:"at"`
	Face  int       `json:"face,omitempty"`
	Org   string    `json:"org,omitempty"`
	Crew  string    `json:"crew"`
	Node  string    `json:"node,omitempty"`
	Role  string    `json:"role"`
	ID    string    `json:"id,omitempty"`
	Title string    `json:"title"`
	Card  string    `json:"card,omitempty"`
	Since time.Time `json:"since,omitzero"`
}

// handoffRe finds the task a handoff line hands: zmina types "[zmina T-5] Read handoff packet \".../handoffs/T-5/…\"".
var handoffRe = regexp.MustCompile(`^(?:\[zmina (T-\d+)\] )?Read handoff packet "[^"]*/handoffs/(T-\d+)/`)

// handedTask is the open task of the crew a turn's first line hands over, or nil when the line is no handoff.
func handedTask(s uiSnapshot, crewKey, head string) *uiWork {
	m := handoffRe.FindStringSubmatch(head)
	if m == nil {
		return nil
	}

	for i, w := range s.Work {
		if w.Crew == crewKey && w.ID == m[2] {
			return &s.Work[i]
		}
	}

	return nil
}

// waitWord is the board's one word for what a queued card waits on: work.Status.WaitsOn's own words, a role's or a
// person's name as role, and nothing as turn.
func waitWord(on string) string {
	switch on {
	case "":
		return "turn"
	case work.OnOwner, work.OnOutside, "work", "date", "later", "pace":
		return on
	}

	return "role"
}

// working reports a role status that is at work: busy, running a command, or saying so on its screen.
func working(status string) bool { return status == "busy" || status == "shell" || status == "working" }

// boardOf lays the snapshot out as the board. A task is at work when a role at work now is on it (the map's reading of
// the role, mapOf), else queued, unless it waits on the owner; a role at work on no task is a talk.
func boardOf(s uiSnapshot, orgs []uiMapOrg) uiBoard {
	b := uiBoard{Version: s.Version, Now: s.Now, Self: s.Self, Orgs: []string{}, Cards: []uiCard{}, Busy: []uiBusy{}, Seats: []uiSeat{}}
	for _, o := range orgs {
		b.Orgs = append(b.Orgs, o.Name)
	}

	m := mapOf(s, orgs)

	type crewAt struct{ name, org, node string }

	crews := map[string]crewAt{}
	at := map[[2]string]time.Time{}  // crew key, task id → since its role is at it
	atRole := map[[2]string]string{} // crew key, task id → the role at it

	for _, c := range m.Crews {
		crews[c.Key] = crewAt{c.Name, c.Org, c.Node}

		for _, r := range c.Roles {
			seat := uiSeat{At: c.Key, Org: c.Org, Crew: c.Name, Role: r.Role, State: "off", Since: r.Since}

			switch {
			case r.State != "up":
			case working(r.Status):
				seat.State = "work"
			case r.Status == "waiting":
				seat.State = "you"
			default:
				seat.State = "idle"
			}

			b.Seats = append(b.Seats, seat)

			if seat.State != "work" {
				continue
			}

			switch {
			case r.Task != nil:
				at[[2]string{c.Key, r.Task.ID}] = r.Since
				atRole[[2]string{c.Key, r.Task.ID}] = r.Role
				b.Busy = append(b.Busy, uiBusy{At: c.Key, Org: c.Org, Crew: c.Name, Node: c.Node, Role: r.Role, ID: r.Task.ID, Title: r.Task.Title,
					Card: c.Key + "/" + r.Task.ID, Since: r.Since})
			case r.On != nil && handedTask(s, c.Key, r.On.Head) != nil:
				// The turn began with the task's handoff line: the role is taking the task up, not on a talk.
				t := handedTask(s, c.Key, r.On.Head)
				at[[2]string{c.Key, t.ID}] = r.Since
				atRole[[2]string{c.Key, t.ID}] = r.Role
				b.Busy = append(b.Busy, uiBusy{At: c.Key, Org: c.Org, Crew: c.Name, Node: c.Node, Role: r.Role, ID: t.ID, Title: t.Title,
					Card: c.Key + "/" + t.ID, Since: r.Since})
			case r.On != nil:
				b.Busy = append(b.Busy, uiBusy{At: c.Key, Org: c.Org, Crew: c.Name, Node: c.Node, Role: r.Role, Title: r.On.Head,
					Card: c.Key + "/@" + r.Role, Since: r.Since})
				b.Cards = append(b.Cards, uiCard{Key: c.Key + "/@" + r.Role, At: c.Key, ID: "@" + r.Role, Kind: "talk", Column: boardWork, Title: r.On.Head,
					Org: c.Org, Crew: c.Name, Node: c.Node, Role: r.Role, From: r.On.From, Since: r.Since})
			}
		}
	}

	card := func(crew, kind, id, title string) uiCard {
		c := crews[crew]

		return uiCard{Key: crew + "/" + id, At: crew, Kind: kind, ID: id, Title: title, Org: c.org, Crew: c.name, Node: c.node}
	}

	// A work is one card, its steps and its parts' in it: the board shows the works no other work holds.
	folded := map[string]bool{} // crew key/id of every step of a work, and of every work
	for _, w := range s.Works {
		folded[w.Crew+"/"+w.ID] = true
		for _, id := range w.Steps {
			folded[w.Crew+"/"+id] = true
		}
	}

	holder := map[string]string{} // crew key/task id → the key of the work card that holds it

	for _, w := range s.Works {
		if _, ok := crews[w.Crew]; !ok || !topWork(s.Works, w) {
			continue
		}

		// The card says the work in the owner's plain text when it is made (zmina plain), else in the roles' words.
		c := card(w.Crew, "work", w.ID, w.Title)
		c.Project, c.Now, c.Since = w.Project, w.Status.Now, w.Updated
		c.Done, c.Of = w.Status.StepsDone+w.Status.PartsDone, w.Status.Steps+w.Status.Parts

		if w.Plain != nil && w.Plain.Gets != "" {
			c.Title = w.Plain.Gets
		}

		if w.PlainNow != "" && w.Status.State.Open() {
			c.Now = w.PlainNow
		}

		asked := treeAsked(s.Works, w, map[string]bool{})
		if q := treeQuestion(s, w, map[string]bool{}); q != "" && asked != "" {
			asked = q
		}

		switch {
		case !w.Status.State.Open():
			c.Column = boardDone
			if w.Closed != nil {
				c.Since = w.Closed.At
			}
		case asked != "":
			c.Column, c.Asked = boardYou, asked
		case workAt(s.Works, w, at, map[string]bool{}):
			c.Column = boardWork
		default:
			c.Column, c.Waits = boardQueue, waitWord("")
			if w.Status.State == "waiting" {
				c.On = strings.TrimSpace(w.Status.WaitsOn + " " + w.Status.WaitsWhat)
				c.Waits = waitWord(w.Status.WaitsOn)
			}
		}

		if c.Column != boardDone {
			c.Roles = workRoles(s.Works, w, atRole, map[string]bool{})
		}

		for _, k := range workTasks(s.Works, w, map[string]bool{}) {
			holder[k[0]+"/"+k[1]] = c.Key
		}

		b.Cards = append(b.Cards, c)
	}

	for _, w := range s.Work {
		if _, ok := crews[w.Crew]; !ok || folded[w.Crew+"/"+w.ID] {
			continue // a retired crew's, or a step of a work on the board
		}

		c := card(w.Crew, "task", w.ID, w.Title)
		c.Role, c.Project, c.Since = w.Role, w.Project, w.Updated

		switch since, ok := at[[2]string{w.Crew, w.ID}]; {
		case w.Lane == "you":
			c.Column = boardYou
		case ok:
			c.Column, c.Since = boardWork, since
			c.Roles = []string{atRole[[2]string{w.Crew, w.ID}]}
		default:
			c.Column, c.On, c.Waits = boardQueue, w.On, waitWord(w.On)
		}

		b.Cards = append(b.Cards, c)
	}

	// An ask no task carries is a card of its own; one about a task is that task's card, already on the board.
	for _, t := range s.Todo {
		if t.Task != "" || (t.Kind != "decision" && t.Kind != "check") || t.Work != "" && folded[t.Crew+"/"+t.Work] {
			continue
		}

		if _, ok := crews[t.Crew]; !ok {
			continue
		}

		title := t.Title
		if title == "" {
			title = t.Text
		}

		if t.Plain != nil && t.Plain.Question != "" {
			title = t.Plain.Question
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
			if folded[cv.Key+"/"+d.ID] {
				continue
			}

			c := card(cv.Key, "task", d.ID, d.Title)
			c.Column, c.Role, c.Since = boardDone, d.Role, d.At
			b.Cards = append(b.Cards, c)
		}
	}

	// A role on a step of a work opens the work's card.
	for i, r := range b.Busy {
		if k, ok := holder[r.Card]; ok {
			b.Busy[i].Card = k
		}
	}

	// The owner's column puts first what holds a role (a task waiting on him), then the decisions asked, then the
	// looks; every column is newest first inside that.
	weight := func(c uiCard) int {
		switch {
		case c.Column != boardYou || c.Kind == "task" || c.Kind == "work":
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

	b := boardOf(s, uiOrgs())
	withFaces(&b)

	out, _ := json.Marshal(b)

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

	for _, w := range s.Works {
		if w.Crew == at && w.ID == id {
			return workDetail(s, w, talk), true
		}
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

// parentOf is the work of the snapshot that ref names, from a work of crew key; false when none does (kept where this page
// does not read, or gone).
func parentOf(works []uiWorkItem, key, ref string) (uiWorkItem, bool) {
	r, err := work.ParseRef(ref)
	if err != nil {
		return uiWorkItem{}, false
	}

	for _, w := range works {
		if w.ID != r.ID {
			continue
		}

		switch {
		case r.Crew == "" && w.Crew == key,
			r.Node != "" && (w.Crew == r.Node+"/"+r.Crew || w.Crew == r.Crew),
			r.Node == "" && r.Crew != "" && (w.Crew == r.Crew || strings.HasSuffix(w.Crew, "/"+r.Crew)):
			return w, true
		}
	}

	return uiWorkItem{}, false
}

// topWork reports whether no work of the snapshot holds w as a part.
func topWork(works []uiWorkItem, w uiWorkItem) bool {
	for _, ref := range w.Parents {
		if _, ok := parentOf(works, w.Crew, ref); ok {
			return false
		}
	}

	return true
}

// partsOf are the works of the snapshot that name w as their parent.
func partsOf(works []uiWorkItem, w uiWorkItem) []uiWorkItem {
	var out []uiWorkItem

	for _, o := range works {
		for _, ref := range o.Parents {
			if p, ok := parentOf(works, o.Crew, ref); ok && p.Crew == w.Crew && p.ID == w.ID {
				out = append(out, o)

				break
			}
		}
	}

	return out
}

// treeAsked is what w or an open part of it asks the owner, "" when nothing of it waits on him.
func treeAsked(works []uiWorkItem, w uiWorkItem, seen map[string]bool) string {
	if seen[w.Crew+"/"+w.ID] || !w.Status.State.Open() {
		return ""
	}

	seen[w.Crew+"/"+w.ID] = true

	if w.Status.WaitsOn == work.OnOwner {
		if w.Status.Asked != "" {
			return w.Status.Asked
		}

		return w.Status.Now
	}

	for _, p := range partsOf(works, w) {
		if q := treeAsked(works, p, seen); q != "" {
			return q
		}
	}

	return ""
}

// treeQuestion is an open ask to the owner about w, one of its steps or an open part of it, in its plain text; "" when
// none has one.
func treeQuestion(s uiSnapshot, w uiWorkItem, seen map[string]bool) string {
	if seen[w.Crew+"/"+w.ID] || !w.Status.State.Open() {
		return ""
	}

	seen[w.Crew+"/"+w.ID] = true

	for _, t := range s.Todo {
		if t.Crew != w.Crew || t.decided() || t.Plain == nil || t.Plain.Question == "" {
			continue
		}

		if t.Work == w.ID || t.Task != "" && slices.Contains(w.Steps, t.Task) {
			return t.Plain.Question
		}
	}

	for _, p := range partsOf(s.Works, w) {
		if q := treeQuestion(s, p, seen); q != "" {
			return q
		}
	}

	return ""
}

// workAt reports whether a role is at a step of w or of an open part of it now.
func workAt(works []uiWorkItem, w uiWorkItem, at map[[2]string]time.Time, seen map[string]bool) bool {
	if seen[w.Crew+"/"+w.ID] {
		return false
	}

	seen[w.Crew+"/"+w.ID] = true

	for _, id := range w.Steps {
		if _, ok := at[[2]string{w.Crew, id}]; ok {
			return true
		}
	}

	for _, p := range partsOf(works, w) {
		if p.Status.State.Open() && workAt(works, p, at, seen) {
			return true
		}
	}

	return false
}

// workRoles are the roles at work now on a work's steps and on its open parts' steps, each once, in order met.
func workRoles(works []uiWorkItem, w uiWorkItem, atRole map[[2]string]string, seen map[string]bool) []string {
	var out []string

	for _, k := range workTasks(works, w, seen) {
		if r, ok := atRole[k]; ok && !slices.Contains(out, r) {
			out = append(out, r)
		}
	}

	return out
}

// workTasks are a work's steps and its open parts' steps, each as its crew key and task id.
func workTasks(works []uiWorkItem, w uiWorkItem, seen map[string]bool) [][2]string {
	if seen[w.Crew+"/"+w.ID] {
		return nil
	}

	seen[w.Crew+"/"+w.ID] = true

	out := make([][2]string, 0, len(w.Steps))
	for _, id := range w.Steps {
		out = append(out, [2]string{w.Crew, id})
	}

	for _, p := range partsOf(works, w) {
		if p.Status.State.Open() {
			out = append(out, workTasks(works, p, seen)...)
		}
	}

	return out
}

// workDetail is a work's card said from its record: what changes, why, the done check, its steps and parts, what it waits
// on and what it asks the owner. The talk goes to the role of its open step, if one is open.
func workDetail(s uiSnapshot, w uiWorkItem, talk func(string) uiCardTalk) uiCardDetail {
	st := w.Status
	rec := fmt.Sprintf("What changes for the owner: %s\nWhy: %s\nDone when: %s\nSteps done: %d of %d\nParts done: %d of %d",
		w.Title, w.Why, w.DoneWhen, st.StepsDone, st.Steps, st.PartsDone, st.Parts)

	for _, p := range partsOf(s.Works, w) {
		rec += fmt.Sprintf("\nPart: %s (%s: %s)", p.Title, p.Status.State, p.Status.Now)
	}

	d := uiCardDetail{Kind: "work", ID: w.ID, Title: w.Title, Asked: rec, Note: st.Now, State: string(st.State), Project: w.Project,
		Created: w.Created, Updated: w.Updated}

	if st.State == work.Waiting {
		d.On = strings.TrimSpace(st.WaitsOn + " " + st.WaitsWhat)
	}

	steps := map[string]bool{}
	for _, id := range w.Steps {
		steps[id] = true
	}

	for _, t := range s.Todo {
		if t.Crew == w.Crew && !t.decided() && (t.Work == w.ID || t.Task != "" && steps[t.Task]) {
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
