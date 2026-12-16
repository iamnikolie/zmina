package cockpit

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/pass"
	"github.com/iamnikolie/zmina/internal/usage"
	"gopkg.in/yaml.v3"
)

// uiDispatch is one crew's dispatcher as the board's Dispatch view shows it: where work goes, its standing orders,
// the owner's notes, the limits, and what it did today. The page is read-only: a rule changes by the owner's word
// to the session, which edits the crew file.
type uiDispatch struct {
	Crew       string `json:"crew"`
	Say        string `json:"say"`
	Org        string `json:"org"`
	Dispatcher string `json:"dispatcher"`
	// Runtime is the dispatcher's runtime; Applies says whether it applies the dispatch block (only a pass does).
	Runtime string `json:"runtime"`
	Applies bool   `json:"applies"`
	// Routes are where work goes, a row each: what, and the seats it goes to; Busy what a busy seat gives way to.
	Routes []uiRoute    `json:"routes"`
	Busy   string       `json:"busy,omitempty"`
	Orders []uiOrder    `json:"orders"`
	Notes  []string     `json:"notes"`
	Limits uiDispLimits `json:"limits"`
	// Lang is the language the rules' texts are shown in when they are said in the owner's, else empty (English, as the crew
	// file has them). Each text said has the English one beside it: Said, WhySaid, WhatSaid, NotesSaid (a text for a text,
	// "" where that note was not said).
	Lang      string   `json:"lang,omitempty"`
	NotesSaid []string `json:"notes_said,omitempty"`
	// Day is today's steps, oldest first, the model's runs among them; ByOrder and ByModel how many each decided;
	// Cost and Runs the model's runs today; AsksToday the questions it put to the owner today, Nudged the most nudges
	// about one role in the window, against the limits.
	Day       []uiStep `json:"day"`
	ByOrder   int      `json:"by_order"`
	ByModel   int      `json:"by_model"`
	Cost      float64  `json:"cost"`
	Runs      int      `json:"runs"`
	AsksToday int      `json:"asks_today"`
	Nudged    int      `json:"nudged"`
	// Dispatches says which node dispatches the crew now, in its organization: "home alpha", "standing in on beta since
	// 14:05, home unreachable"; empty for a dispatcher of its own.
	Dispatches string `json:"dispatches,omitempty"`
	Err        string `json:"err,omitempty"`
}

// uiRoute is one row of where work goes: its group (by repo, by project, by kind, review, everything else), what,
// the seats (or another crew) it goes to, and how many tasks it sent today.
type uiRoute struct {
	Group string   `json:"group"`
	What  string   `json:"what"`
	Roles []string `json:"roles"`
	Today int      `json:"today,omitempty"`
	// WhatSaid is What as the crew file words it, when What is said in the owner's language.
	WhatSaid string `json:"what_said,omitempty"`

	kind string
}

// routeKinds are the routes' rule numbers (a route event's Rule) by kind.
var routeKinds = map[int]string{0: "other_crew", 2: "continuation", 3: "project", 4: "kind", 5: "review", 6: "pool"}

// routeGroups are the groups the page shows the rows under, by kind.
var routeGroups = map[string]string{"other_crew": "by repo", "project": "by project", "kind": "by kind", "review": "review",
	"continuation": "everything else", "pool": "everything else"}

type uiOrder struct {
	ID   string `json:"id"`
	Says string `json:"says"`
	Why  string `json:"why,omitempty"`
	// Said and WhySaid are Says and Why as the crew file words them, when they are said in the owner's language.
	Said    string `json:"said,omitempty"`
	WhySaid string `json:"why_said,omitempty"`
	// Week is how many steps it took in the last 7 days.
	Week int `json:"week"`
}

type uiDispLimits struct {
	Nudges int    `json:"nudges"`
	Owner  int    `json:"owner"`
	Window string `json:"window"`
}

// uiStep is one thing the dispatcher did: By is the order's id, or model.
type uiStep struct {
	At   time.Time `json:"at"`
	By   string    `json:"by"`
	Text string    `json:"text"`
	Cost float64   `json:"cost,omitempty"`
}

func (a *area) uiDispatch(mux *http.ServeMux) {
	say := &dispatchSayer{}

	mux.HandleFunc("GET /api/dispatch", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, uiDispatchAll(localnode.LocalCrews(a.ExtraCrew()), time.Now(), say))
	})
}

// uiDispatchAll is every crew's dispatcher, the crews in their order. With say, the rules' texts are in the owner's
// language where they are said already (ui_dispatch_say.go); a nil say leaves them as the crew file has them.
func uiDispatchAll(crews []usage.Crew, now time.Time, say *dispatchSayer) []uiDispatch {
	out := []uiDispatch{}

	for _, uc := range crews {
		c, err := crew.Load(uc.Path)
		if err != nil {
			out = append(out, uiDispatch{Crew: uc.Key, Say: uc.Key, Err: strings.SplitN(err.Error(), "\n", 2)[0]})

			continue
		}

		d := dispatchOf(uc.Key, c, now)
		if say != nil {
			say.say(c, &d)
		}

		out = append(out, d)
	}

	return out
}

func dispatchOf(key string, c *crew.Crew, now time.Time) uiDispatch {
	d := uiDispatch{Crew: key, Say: crewSay(c.Org, key), Org: c.Org, Dispatcher: c.Dispatcher, Busy: c.Busy,
		Routes: []uiRoute{}, Orders: []uiOrder{}, Notes: []string{}, Day: []uiStep{}}

	if r := c.Roles[c.Dispatcher]; r != nil {
		d.Runtime = r.Runtime
		d.Applies = r.IsPass()
	}

	d.Dispatches = localnode.DispatchStandOf(c, key, now).Line(c.Location())

	if d.Runtime == "" {
		d.Runtime = "claude"
	}

	for i := range c.Routes {
		d.Routes = append(d.Routes, routeRows(&c.Routes[i])...)
	}

	dsp := c.Dispatch
	d.Limits = uiDispLimits{Nudges: dsp.NudgesMax(), Owner: dsp.OwnerMax(), Window: shortSpan(dsp.WindowSpan())}

	var evs []events.Event
	if all, err := cli.EventLog(c).Read(events.Filter{Since: now.Add(-7 * 24 * time.Hour)}); err == nil {
		evs = all
	}

	week := map[string]int{}
	nudges := map[string]int{}
	loc := c.Location()
	y, m, day := now.In(loc).Date()
	midnight := time.Date(y, m, day, 0, 0, 0, 0, loc)
	window := dsp.WindowSpan()

	for _, e := range evs {
		today := !e.TS.Before(midnight)

		if e.Event == "route" && today && e.Rule != nil {
			d.countRoute(routeKinds[*e.Rule], e.RouteSaid)

			continue
		}

		if e.Role != c.Dispatcher {
			continue
		}

		switch e.Event {
		case "pass-step":
			by, text, _ := strings.Cut(e.Detail, ": ")
			id := strings.TrimPrefix(by, "order ")
			if id != by {
				week[id]++
			}

			if who, ok := strings.CutPrefix(text, "tell "); ok && now.Sub(e.TS) <= window {
				role, _, _ := strings.Cut(who, ":")
				nudges[role]++
				d.Nudged = max(d.Nudged, nudges[role])
			}

			if !today {
				continue
			}

			if strings.HasPrefix(text, "owner ") {
				d.AsksToday++
			}

			if id != by {
				d.ByOrder++
			} else {
				d.ByModel++
			}

			d.Day = append(d.Day, uiStep{At: e.TS, By: id, Text: text})
		case "pass-cost":
			if !today {
				continue
			}

			cost, said, _ := strings.Cut(e.Detail, " ")
			v, _ := strconv.ParseFloat(strings.TrimPrefix(cost, "$"), 64)
			d.Cost += v
			d.Runs++
			d.ByModel++
			d.Day = append(d.Day, uiStep{At: e.TS, By: "model", Text: said, Cost: v})
		}
	}

	if dsp != nil {
		for _, o := range dsp.Orders {
			d.Orders = append(d.Orders, uiOrder{ID: o.ID, Says: pass.OrderLine(o), Why: o.Why, Week: week[o.ID]})
		}

		d.Notes = append(d.Notes, dsp.Notes...)
	}

	return d
}

// countRoute counts a task the routes sent today on the first row of its kind that names the seat it went to.
func (d *uiDispatch) countRoute(kind, seat string) {
	for i := range d.Routes {
		r := &d.Routes[i]
		if r.kind == kind && (kind == "continuation" || slices.Contains(r.Roles, seat)) {
			r.Today++

			return
		}
	}
}

// routeRows are a routing rule as rows of what goes where: a kind or project map a row a name, a review its first
// and its again, the pool its seats; a rule this does not know is its own line, as the file wrote it.
func routeRows(n *yaml.Node) []uiRoute {
	rows := routeRowsOf(n)
	kind := ""

	if n.Kind == yaml.MappingNode && len(n.Content) == 2 {
		kind = n.Content[0].Value
	}

	for i := range rows {
		rows[i].kind = kind
		rows[i].Group = cmpOr(routeGroups[kind], "everything else")
	}

	return rows
}

func cmpOr(s, def string) string {
	if s == "" {
		return def
	}

	return s
}

func routeRowsOf(n *yaml.Node) []uiRoute {
	if n.Kind != yaml.MappingNode || len(n.Content) != 2 {
		return []uiRoute{{What: routeFlow(n), Roles: []string{}}}
	}

	kind, v := n.Content[0].Value, n.Content[1]
	m := map[string]*yaml.Node{}
	var keys []string

	if v.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(v.Content); i += 2 {
			m[v.Content[i].Value] = v.Content[i+1]
			keys = append(keys, v.Content[i].Value)
		}
	}

	words := func(k string) []string {
		x := m[k]
		if x == nil {
			return []string{}
		}

		if x.Kind == yaml.SequenceNode {
			out := []string{}
			for _, e := range x.Content {
				out = append(out, e.Value)
			}

			return out
		}

		return []string{x.Value}
	}

	switch kind {
	case "kind", "project":
		var out []uiRoute
		for _, k := range keys {
			what := k + " work"
			if kind == "project" {
				what = "project " + k
			}

			out = append(out, uiRoute{What: what, Roles: words(k)})
		}

		return out
	case "review":
		out := []uiRoute{{What: "first review", Roles: words("first")}}
		if m["again"] != nil {
			out = append(out, uiRoute{What: "review again", Roles: words("again")})
		}

		return out
	case "pool":
		return []uiRoute{{What: "everything else", Roles: words("seats")}}
	case "continuation":
		what := "a task's follow-up"
		if f := m["fresh_over"]; f != nil {
			what += " (fresh past " + f.Value + "%)"
		}

		return []uiRoute{{What: what, Roles: []string{"its seat"}}}
	case "other_crew":
		if u := m["repo_under"]; u != nil {
			return []uiRoute{{What: "repo under " + u.Value, Roles: words("tell")}}
		}
	}

	return []uiRoute{{What: routeFlow(n), Roles: []string{}}}
}

// routeFlow is a routing rule on one line, as YAML's flow style writes it: kind: {key: value, …}.
func routeFlow(n *yaml.Node) string {
	c := *n
	flowStyle(&c)

	raw, err := yaml.Marshal(&c)
	if err != nil {
		return "?"
	}

	s := strings.TrimSpace(string(raw))
	s = strings.TrimSuffix(strings.TrimPrefix(s, "{"), "}")

	return strings.TrimSpace(s)
}

func flowStyle(n *yaml.Node) {
	n.Style = yaml.FlowStyle
	n.HeadComment, n.LineComment, n.FootComment = "", "", ""

	for _, ch := range n.Content {
		flowStyle(ch)
	}
}

// shortSpan is a span as the crew file writes it: 4h, 90m, 2d.
func shortSpan(d time.Duration) string {
	switch {
	case d%(24*time.Hour) == 0:
		return strconv.Itoa(int(d/(24*time.Hour))) + "d"
	case d%time.Hour == 0:
		return strconv.Itoa(int(d/time.Hour)) + "h"
	}

	return strconv.Itoa(int(d/time.Minute)) + "m"
}
