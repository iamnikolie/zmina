package board

import (
	"cmp"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

// handoffRe finds the task a handoff line hands: zmina types "[zmina T-5] Read handoff packet \".../handoffs/T-5/…\"".
var handoffRe = regexp.MustCompile(`^(?:\[zmina (T-\d+)\] )?Read handoff packet "[^"]*/handoffs/(T-\d+)/`)

// handedTask is the open task of the crew a turn's first line hands over, or nil when the line is no handoff.
func handedTask(s Snapshot, crewKey, head string) *Work {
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

// BoardOf lays the snapshot out as the  A task is at work when a role at work now is on it (the map's reading of
// the role, MapOf), else queued, unless it waits on the owner; a role at work on no task is a talk.
func BoardOf(s Snapshot, orgs []MapOrg) Board {
	b := Board{Version: s.Version, Now: s.Now, Self: s.Self, Orgs: []string{}, Cards: []Card{}, Busy: []Busy{}, Seats: []Seat{}}
	for _, o := range orgs {
		b.Orgs = append(b.Orgs, o.Name)
	}

	m := MapOf(s, orgs)

	type crewAt struct{ name, org, node string }

	crews := map[string]crewAt{}
	at := map[[2]string]time.Time{}  // crew key, task id → since its role is at it
	atRole := map[[2]string]string{} // crew key, task id → the role at it

	for _, c := range m.Crews {
		crews[c.Key] = crewAt{c.Name, c.Org, c.Node}

		for _, r := range c.Roles {
			seat := Seat{At: c.Key, Org: c.Org, Crew: c.Name, Role: r.Role, State: "off", Since: r.Since,
				Instances: r.Instances, NextCopy: r.NextCopy, CanUp: r.CanUp}

			switch {
			case r.State != "up":
			case Working(r.Status):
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
				b.Busy = append(b.Busy, Busy{At: c.Key, Org: c.Org, Crew: c.Name, Node: c.Node, Role: r.Role, ID: r.Task.ID, Title: r.Task.Title,
					Card: c.Key + "/" + r.Task.ID, Since: r.Since})
			case r.On != nil && handedTask(s, c.Key, r.On.Head) != nil:
				// The turn began with the task's handoff line: the role is taking the task up, not on a talk.
				t := handedTask(s, c.Key, r.On.Head)
				at[[2]string{c.Key, t.ID}] = r.Since
				atRole[[2]string{c.Key, t.ID}] = r.Role
				b.Busy = append(b.Busy, Busy{At: c.Key, Org: c.Org, Crew: c.Name, Node: c.Node, Role: r.Role, ID: t.ID, Title: t.Title,
					Card: c.Key + "/" + t.ID, Since: r.Since})
			case r.On != nil:
				b.Busy = append(b.Busy, Busy{At: c.Key, Org: c.Org, Crew: c.Name, Node: c.Node, Role: r.Role, Title: r.On.Head,
					Card: c.Key + "/@" + r.Role, Since: r.Since})
				b.Cards = append(b.Cards, Card{Key: c.Key + "/@" + r.Role, At: c.Key, ID: "@" + r.Role, Kind: "talk", Column: BoardWork, Title: r.On.Head,
					Org: c.Org, Crew: c.Name, Node: c.Node, Role: r.Role, From: r.On.From, Since: r.Since})
			}
		}
	}

	card := func(crew, kind, id, title string) Card {
		c := crews[crew]

		return Card{Key: crew + "/" + id, At: crew, Kind: kind, ID: id, Title: title, Org: c.org, Crew: c.name, Node: c.node}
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
		if _, ok := crews[w.Crew]; !ok || !TopWork(s.Works, w) {
			continue
		}

		// The card says the work in the owner's plain text when it is made (zmina plain), else in the roles' words.
		c := card(w.Crew, "work", w.ID, w.Title)
		c.Project, c.Now, c.Since = w.Project, w.Status.Now, w.Updated
		c.Done, c.Of = w.Status.StepsDone+w.Status.PartsDone, w.Status.Steps+w.Status.Parts

		if w.Plain != nil && w.Plain.Gets != "" {
			c.Title = w.Plain.Gets
		}

		if w.PlainNow != "" && w.Status.State.Open() && w.Status.WaitsOn != "delivery" {
			c.Now = w.PlainNow
		}

		asked := TreeAsked(s.Works, w, map[string]bool{})
		if q := treeQuestion(s, w, map[string]bool{}); q != "" && asked != "" {
			asked = q
		}

		switch {
		case !w.Status.State.Open():
			c.Column = BoardDone
			if w.Closed != nil {
				c.Since = w.Closed.At
			}
		case asked != "":
			c.Column, c.Asked = BoardYou, asked
		case WorkAt(s.Works, w, at, map[string]bool{}):
			c.Column = BoardWork
		default:
			c.Column, c.Waits = BoardQueue, WaitWord("")
			if w.Status.State == "waiting" {
				c.On = strings.TrimSpace(w.Status.WaitsOn + " " + w.Status.WaitsWhat)
				c.Waits = WaitWord(w.Status.WaitsOn)
			}
		}

		if c.Column != BoardDone {
			c.Roles = WorkRoles(s.Works, w, atRole, map[string]bool{})
		}

		for _, k := range WorkTasks(s.Works, w, map[string]bool{}) {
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
			c.Column = BoardYou
		case ok:
			c.Column, c.Since = BoardWork, since
			c.Roles = []string{atRole[[2]string{w.Crew, w.ID}]}
		default:
			c.Column, c.On, c.Waits = BoardQueue, w.On, WaitWord(w.On)
		}

		b.Cards = append(b.Cards, c)
	}

	// An ask no task carries is a card of its own; one about a task is that task's card, already on the
	for _, t := range s.Todo {
		if t.Result() {
			if _, ok := crews[t.Crew]; ok {
				c := card(t.Crew, "ask", t.ID, cmp.Or(t.Title, t.Text))
				c.Column, c.Project, c.Since, c.ResultOf = BoardResult, t.Project, t.Created, t.Work
				b.Cards = append(b.Cards, c)
			}
			continue
		}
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
		c.Column, c.Role, c.Project, c.Decide, c.Since = BoardYou, t.Role, t.Project, t.Decide, t.Created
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
			c.Column, c.Role, c.Since = BoardDone, d.Role, d.At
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
	weight := func(c Card) int {
		switch {
		case c.Column != BoardYou || c.Kind == "task" || c.Kind == "work":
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

// treeQuestion is an open ask to the owner about w, one of its steps or an open part of it, in its plain text; "" when
// none has one.
func treeQuestion(s Snapshot, w WorkItem, seen map[string]bool) string {
	if seen[w.Crew+"/"+w.ID] || !w.Status.State.Open() {
		return ""
	}

	seen[w.Crew+"/"+w.ID] = true

	for _, t := range s.Todo {
		if t.Crew != w.Crew || !t.Waits() || t.Plain == nil || t.Plain.Question == "" {
			continue
		}

		if t.AboutWork(w.ID) || t.Task != "" && slices.Contains(w.Steps, t.Task) {
			return t.Plain.Question
		}
	}

	for _, p := range PartsOf(s.Works, w) {
		if q := treeQuestion(s, p, seen); q != "" {
			return q
		}
	}

	return ""
}
