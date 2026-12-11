package coord

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/shift"
)

const tickLimit = 5 * time.Minute

type Seat struct {
	Ref      string `json:"ref"`
	State    string `json:"state"`
	Queued   int    `json:"queued"`
	InFlight int    `json:"in_flight"`
	Unacked  int    `json:"unacked"`
	Failed   int    `json:"failed"`
}

type Duty struct {
	Place  string   `json:"place"`
	Name   string   `json:"name"`
	Owners []string `json:"owners"`
}

type Coverage struct {
	Duty
	Status   string   `json:"status"`
	Evidence []string `json:"evidence"`
}

func recent(at, now time.Time) bool {
	return !at.Before(now.Add(-tickLimit)) && !at.After(now.Add(ClockSkew))
}

func (s *Snapshot) SeatsOf(c *crew.Crew, st *shift.State) {
	s.Tick = st.LastTick
	s.Dispatcher = c.Dispatcher
	sh := shift.Shift{Crew: c, State: st}
	for _, base := range c.Names() {
		r := c.Roles[base]
		if !c.PlacedHere(r) {
			continue
		}
		for n := 1; n <= sh.InstancesOf(base); n++ {
			name := shift.CopyName(base, n)
			rs := st.Roles[name]
			if rs == nil {
				rs = &shift.RoleState{}
			}
			seat := Seat{Ref: s.Place + "/" + name, Queued: len(rs.Inbox), InFlight: len(rs.Posted), Failed: len(rs.Failed)}
			if rs.Sent != nil {
				seat.InFlight++
			}
			if base == c.Dispatcher {
				seat.Queued += len(st.Signals) + len(st.Notes)
			}
			for _, a := range st.Acks {
				if a != nil && a.Role == name && !a.First.IsZero() {
					seat.Unacked++
				}
			}
			switch {
			case c.IsRetired():
				seat.State = "retired"
			case !st.Stopped.IsZero():
				seat.State = "stopped"
			case !recent(s.Tick, s.At):
				seat.State = "unknown"
			case rs.Broken:
				seat.State = "broken"
			case rs.Held:
				seat.State = "held"
			case rs.Pending != nil || !rs.Downing.IsZero():
				seat.State = "stopping"
			case rs.Expired != "":
				seat.State = "expired"
			case rs.StuckAt != 0:
				seat.State = "stuck"
			case rs.Up:
				seat.State = "up"
			default:
				seat.State = "down"
			}
			s.Seats[name] = seat
		}
	}
	node, key, _ := strings.Cut(s.Place, "/")
	add := func(label string, names ...string) {
		d := Duty{Place: s.Place, Name: label}
		for _, name := range names {
			base := route.Base(name)
			r := c.Roles[base]
			nodes := []string{node}
			if r != nil && c.Spread() {
				nodes = c.PlacesOf(r)
				if c.Roams(r) {
					nodes = []string{c.HolderOf(r).Node}
				}
				if base == c.Dispatcher {
					nodes = c.DispatcherNodes()
				}
			}
			for _, n := range nodes {
				if n == "" {
					d.Owners = append(d.Owners, "?/"+key+"/"+name)
					continue
				}
				count := 1
				if name == base {
					count = sh.InstancesOf(name)
				}
				for i := 1; i <= count; i++ {
					d.Owners = append(d.Owners, n+"/"+key+"/"+shift.CopyName(name, i))
				}
			}
		}
		s.Duties = append(s.Duties, d)
	}
	if c.Dispatcher != "" {
		add("dispatcher", c.Dispatcher)
	}
	for _, rule := range c.RouteTable().Rules {
		switch rule.Kind {
		case route.OtherCrew:
			s.Duties = append(s.Duties, Duty{s.Place, "handoff to " + rule.Tell, []string{rule.Tell + "/@dispatcher"}})
		case route.Project, route.WorkKind:
			for _, name := range slices.Sorted(maps.Keys(rule.Owners)) {
				add(string(rule.Kind)+" "+name, rule.Owners[name])
			}
		case route.Review:
			first := slices.Clone(rule.Again)
			if rule.First != "" && !slices.Contains(first, rule.First) {
				first = append([]string{rule.First}, first...)
			}
			add("first review", first...)
			if len(rule.Again) > 0 {
				add("repeat review", rule.Again...)
			}
		case route.Pool:
			add("routing pool", rule.Seats...)
		}
	}
	for _, base := range c.Names() {
		if c.Roles[base].Scheduled() != nil {
			add("schedule "+base, base)
		}
		if lead := c.LeadOf(base); lead != "" {
			add("lead of "+base, lead)
		}
	}
	for _, name := range c.WatchNames() {
		watch := c.Watches[name]
		if watch.On() && watch.Task != nil && watch.Task.Role != "" {
			add("watch "+name, watch.Task.Role)
		}
	}
	for id, i := range s.Items {
		if i.WaitRole != "" {
			if _, ok := s.Seats[i.WaitRole]; !ok {
				i.WaitRole = ""
				s.Items[id] = i
			}
		}
		if strings.HasPrefix(i.ID, "T-") && i.active() {
			s.Duties = append(s.Duties, Duty{s.Place, "holds " + id, []string{s.Place + "/" + i.Role}})
		}
	}
}

func (s Scope) cover(d Duty, now time.Time, removed map[string]bool) Coverage {
	row := Coverage{Duty: d, Status: "uncovered"}
	for _, owner := range d.Owners {
		p, name := split(owner)
		snap, ok := s.Snapshots[p]
		if name == "@dispatcher" && snap.Dispatcher != "" {
			name = snap.Dispatcher
			owner = p + "/" + name
		}
		state := "unknown"
		if removed[owner] {
			state = "would stop"
		} else if ok && len(snap.Problems) == 0 {
			seat, exists := snap.Seats[name]
			if !exists {
				state = "missing"
			} else if recent(snap.Tick, now) || seat.State == "stopped" || seat.State == "retired" {
				state = seat.State
			}
		}
		switch {
		case state == "up":
			row.Status = "covered"
		case state == "unknown" && row.Status != "covered":
			row.Status = "unknown"
		}
		row.Evidence = append(row.Evidence, owner+" "+state)
	}
	return row
}

func (s Scope) Coverage(now time.Time) []Coverage {
	var rows []Coverage
	for _, p := range slices.Sorted(maps.Keys(s.Snapshots)) {
		for _, d := range s.Snapshots[p].Duties {
			rows = append(rows, s.cover(d, now, nil))
		}
	}
	slices.SortFunc(rows, func(a, b Coverage) int { return cmp.Or(cmp.Compare(a.Place, b.Place), cmp.Compare(a.Name, b.Name)) })
	return rows
}
