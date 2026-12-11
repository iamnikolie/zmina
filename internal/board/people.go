package board

import (
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/usage"
)

// uiPeopleEvery is how long the People view's figures are kept before they are read again: a week of transcripts
// takes a second or two to read.
const uiPeopleEvery = 2 * time.Minute

// PeopleDays is how many days the People view looks back: today and the six before it.
const PeopleDays = 7

// uiSpanGap is the quiet that ends one stretch of a seat's day: replies further apart are two spans.
const uiSpanGap = 10 * time.Minute

// People is what the People view knows of each seat beyond the board: its money, its day and what it finished.
// Seats are keyed <crew>/<seat> as the board names them (at/role, dev#3 for a copy).
type People struct {
	At    time.Time          `json:"at"`
	Ready bool               `json:"ready"`
	Seats map[string]*Person `json:"seats"`
	// Done is the tasks finished over the week, the newest first.
	Done []Finished `json:"done"`
}

// Person is one seat's week: what it cost each day, how long it was at work today and what on.
type Person struct {
	Today float64 `json:"today"`
	// Days is the cost of each of the last seven days on the crew's clock, the oldest first, today last.
	Days []float64 `json:"days"`
	// Active is the minutes at work today, counted in five-minute stretches with a reply.
	Active int `json:"active"`
	Turns  int `json:"turns"`
	// Model is the model of most of today's replies.
	Model string `json:"model,omitempty"`
	// Lane is today's work, one span per run of replies on one task.
	Lane []Span `json:"lane"`
	// Tasks is what each task cost this seat over the week.
	Tasks map[string]float64 `json:"tasks"`
}

// Span is a run of a seat's replies on one task (or none: untasked) with no quiet longer than uiSpanGap.
type Span struct {
	From  time.Time `json:"from"`
	To    time.Time `json:"to"`
	Task  string    `json:"task"`
	Cost  float64   `json:"cost"`
	Turns int       `json:"turns"`
}

// Finished is a task finished over the week: who did it, when, and what it cost all seats together.
type Finished struct {
	At     string    `json:"at"`
	ID     string    `json:"id"`
	Title  string    `json:"title"`
	Role   string    `json:"role"`
	Closed time.Time `json:"closed"`
	Cost   float64   `json:"cost"`
}

// PeopleCache reads the figures in the background and hands out the last ones, so a request never waits.
type PeopleCache struct {
	mu      sync.Mutex
	last    People
	reading bool
	Read    func() People
}

// Get hands out the last figures and starts reading them again in the background once they are old.
func (c *PeopleCache) Get() People {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.reading && time.Since(c.last.At) >= uiPeopleEvery {
		c.reading = true

		go func() {
			v := c.Read()

			c.mu.Lock()
			c.last, c.reading = v, false
			c.mu.Unlock()
		}()
	}

	return c.last
}

// StartOfDay is midnight of t's day on t's clock.
func StartOfDay(t time.Time) time.Time {
	y, m, d := t.Date()

	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

// PeopleOf sums the sessions by seat. A day is read on the crew's clock (clocks), else on now's.
func PeopleOf(sessions []cost.Session, ledgers map[string]cost.Ledger, prices cost.Table,
	clocks map[string]*time.Location, now time.Time) map[string]*Person {
	seats := map[string]*Person{}
	models := map[string]map[string]int{}
	stretches := map[string]map[int64]bool{}

	type reply struct {
		at   time.Time
		task string
		cost float64
	}

	today := map[string][]reply{}

	for _, s := range sessions {
		if s.Role == usage.OutsideRole {
			continue
		}

		clock := clocks[s.Crew]
		if s.Loc != nil {
			clock = s.Loc
		}

		if clock == nil {
			clock = now.Location()
		}

		day0 := StartOfDay(now.In(clock))
		key := s.Crew + "/" + s.Role

		p := seats[key]
		if p == nil {
			p = &Person{Days: make([]float64, PeopleDays), Lane: []Span{}, Tasks: map[string]float64{}}
			seats[key] = p
			models[key] = map[string]int{}
			stretches[key] = map[int64]bool{}
		}

		l := ledgers[s.Crew]

		for _, m := range s.Messages {
			at := m.At.In(clock)

			// back is how many days before today the reply was; rounding keeps a 23- or 25-hour day one day.
			back := 0
			if at.Before(day0) {
				back = int(math.Round(day0.Sub(StartOfDay(at)).Hours() / 24))
			}

			if back >= PeopleDays {
				continue
			}

			parts, _ := prices.Parts(m)
			usd := parts.Total()
			a := l.Of(s.Role, m.Cwd, m.At, s.Former...)

			p.Days[PeopleDays-1-back] += usd
			if a.How == cost.ByCwd || a.How == cost.ByWindow {
				p.Tasks[a.Key()] += usd
			}

			if back != 0 {
				continue
			}

			p.Today += usd
			p.Turns++
			models[key][cost.ShortModel(m.Model)]++

			if st := cost.StretchOf(m.At); !stretches[key][st] {
				stretches[key][st] = true
				p.Active += int(cost.Stretch / time.Minute)
			}

			task := cost.Untasked
			if a.How == cost.ByCwd || a.How == cost.ByWindow {
				task = a.Key()
			}

			today[key] = append(today[key], reply{m.At, task, usd})
		}
	}

	for key, rs := range today {
		sort.Slice(rs, func(i, j int) bool { return rs[i].at.Before(rs[j].at) })

		p := seats[key]
		for _, r := range rs {
			n := len(p.Lane)
			if n > 0 && p.Lane[n-1].Task == r.task && r.at.Sub(p.Lane[n-1].To) <= uiSpanGap {
				p.Lane[n-1].To = r.at
				p.Lane[n-1].Cost += r.cost
				p.Lane[n-1].Turns++

				continue
			}

			p.Lane = append(p.Lane, Span{From: r.at, To: r.at, Task: r.task, Cost: r.cost, Turns: 1})
		}
	}

	for key, ms := range models {
		best, most := "", 0
		for m, n := range ms {
			if n > most || n == most && m < best {
				best, most = m, n
			}
		}

		seats[key].Model = best
	}

	return seats
}

// DoneOf is a crew's tasks finished as done since a time, each named by the role that did it.
func DoneOf(crewKey string, tasks []task.Task, since time.Time) []Finished {
	var out []Finished

	for _, t := range tasks {
		if t.State != task.Done || t.Closed == nil || t.Closed.At.Before(since) {
			continue
		}

		out = append(out, Finished{At: crewKey, ID: t.ID, Title: t.Headline(), Role: t.Role, Closed: t.Closed.At})
	}

	return out
}

// PriceDone gives each finished task what every seat of its crew spent on it over the week.
func PriceDone(done []Finished, seats map[string]*Person) {
	spent := map[string]float64{}

	for key, p := range seats {
		crewKey := key[:strings.LastIndex(key, "/")]
		for t, usd := range p.Tasks {
			spent[crewKey+"/"+t] += usd
		}
	}

	for i := range done {
		done[i].Cost = spent[done[i].At+"/"+done[i].ID]
	}
}

// ReadPeople reads this node's crews: a week of replies, priced and given to tasks the way usage does.
func ReadPeople(crewsOf func() []usage.Crew) People {
	now := time.Now()
	out := People{At: now, Ready: true, Seats: map[string]*Person{}, Done: []Finished{}}

	prices, err := cost.Load(crew.ExpandHome("~/.zmina/prices.json"))
	if err != nil {
		return out
	}

	crews := crewsOf()
	since := StartOfDay(now).AddDate(0, 0, -(PeopleDays - 1)).Add(-24 * time.Hour)
	sessions, ledgers, _, _, _ := usage.Sessions(crews, "", since, nil, nil, false)

	clocks := map[string]*time.Location{}
	for _, uc := range crews {
		if c, err := crew.Load(uc.Path); err == nil {
			clocks[uc.Key] = c.Location()
		}
	}

	out.Seats = PeopleOf(sessions, ledgers, prices, clocks, now)

	for _, uc := range crews {
		c, err := crew.Load(uc.Path)
		if err != nil {
			continue
		}

		tasks, err := (&task.Store{Dir: c.Layout().Tasks(), Rename: c.Canonical}).All()
		if err != nil {
			continue
		}

		out.Done = append(out.Done, DoneOf(uc.Key, tasks, now.Add(-PeopleDays*24*time.Hour))...)
	}

	PriceDone(out.Done, out.Seats)
	sort.SliceStable(out.Done, func(i, j int) bool { return out.Done[i].Closed.After(out.Done[j].Closed) })

	return out
}
