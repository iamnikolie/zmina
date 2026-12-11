package cmd

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/pass"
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
	// Day is today's steps, oldest first; Steps how many, Cost and Runs the model's runs today; Asks the questions it
	// put to the owner in the last 7 days.
	Day   []uiStep `json:"day"`
	Steps int      `json:"steps"`
	Cost  float64  `json:"cost"`
	Runs  int      `json:"runs"`
	Asks  int      `json:"asks"`
	Err   string   `json:"err,omitempty"`
}

// uiRoute is one row of where work goes: what, and the seats (or another crew) it goes to.
type uiRoute struct {
	What  string   `json:"what"`
	Roles []string `json:"roles"`
}

type uiOrder struct {
	ID   string `json:"id"`
	Says string `json:"says"`
	Why  string `json:"why,omitempty"`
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

func (a *app) uiDispatch(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/dispatch", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, uiDispatchAll(uiCrews(a.extraCrew()), time.Now()))
	})
}

// uiDispatchAll is every crew's dispatcher, the crews in their order.
func uiDispatchAll(crews []uiCrew, now time.Time) []uiDispatch {
	out := []uiDispatch{}

	for _, uc := range crews {
		c, err := crew.Load(uc.Path)
		if err != nil {
			out = append(out, uiDispatch{Crew: uc.Key, Say: uc.Key, Err: strings.SplitN(err.Error(), "\n", 2)[0]})

			continue
		}

		out = append(out, dispatchOf(uc.Key, c, now))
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

	if d.Runtime == "" {
		d.Runtime = "claude"
	}

	for i := range c.Routes {
		d.Routes = append(d.Routes, routeRows(&c.Routes[i])...)
	}

	dsp := c.Dispatch
	d.Limits = uiDispLimits{Nudges: dsp.NudgesMax(), Owner: dsp.OwnerMax(), Window: shortSpan(dsp.WindowSpan())}

	var evs []events.Event
	if all, err := eventLog(c).Read(events.Filter{Role: c.Dispatcher, Since: now.Add(-7 * 24 * time.Hour)}); err == nil {
		evs = all
	}

	week := map[string]int{}
	loc := c.Location()
	y, m, day := now.In(loc).Date()
	midnight := time.Date(y, m, day, 0, 0, 0, 0, loc)

	for _, e := range evs {
		switch e.Event {
		case "pass-step":
			by, text, _ := strings.Cut(e.Detail, ": ")
			id := strings.TrimPrefix(by, "order ")
			if id != by {
				week[id]++
			}

			if strings.HasPrefix(text, "owner ") {
				d.Asks++
			}

			if !e.TS.Before(midnight) {
				d.Day = append(d.Day, uiStep{At: e.TS, By: id, Text: text})
				d.Steps++
			}
		case "pass-cost":
			if e.TS.Before(midnight) {
				continue
			}

			cost, said, _ := strings.Cut(e.Detail, " ")
			v, _ := strconv.ParseFloat(strings.TrimPrefix(cost, "$"), 64)
			d.Cost += v
			d.Runs++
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

// routeRows are a routing rule as rows of what goes where: a kind or project map a row a name, a review its first
// and its again, the pool its seats; a rule this does not know is its own line, as the file wrote it.
func routeRows(n *yaml.Node) []uiRoute {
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
