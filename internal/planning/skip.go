package planning

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
)

type Candidate struct {
	ID       string    `json:"id"`
	Reason   string    `json:"reason"`
	Evidence string    `json:"evidence"`
	Updated  time.Time `json:"updated"`
}
type Screening struct {
	Records    int         `json:"records"`
	Candidates []Candidate `json:"candidates"`
	Problems   []string    `json:"problems,omitempty"`
}

type record struct {
	id, text, project, url, from string
	at                           time.Time
	active, delivered, parked    bool
}

func normal(text string) string { return strings.ToLower(strings.Join(strings.Fields(text), " ")) }

// Screen proposes questions, never dispositions. An exact match does not
// prove that the intent is unchanged. Scheduled and review tasks are
// excluded, as are parked source tasks already represented on the later list.
func Screen(tasks []task.Task, works []work.Work, items []later.Item, brief, project, url string, before time.Time) Screening {
	var entries []record
	for _, t := range tasks {
		if t.State == task.Parked || t.By == "schedule" || t.Review != nil || t.Verify != nil {
			continue
		}
		delivered := t.State == task.Done && (t.Reached != nil || t.Result != nil || (t.Closed != nil && t.Closed.Check != nil && t.Closed.Check.Passed() && !t.Closed.Check.Nothing() && !t.Closed.Check.Environment() && t.Closed.Unchecked == nil))
		if !t.State.Active() && !delivered {
			continue
		}
		entries = append(entries, record{id: t.ID, text: normal(t.Asked), project: t.Project, url: t.URL, at: t.Updated, active: t.State.Active(), delivered: delivered})
	}
	for _, w := range works {
		if !w.State.Open() && w.State != work.Done {
			continue
		}
		entries = append(entries, record{id: w.ID, text: normal(w.Title), project: w.Project, at: w.Updated, active: w.State.Open(), delivered: w.State == work.Done})
	}
	for _, it := range items {
		if it.Open() {
			entries = append(entries, record{id: it.ID, text: normal(it.Text), from: it.From, at: cmp.Or(it.Reviewed, it.Updated, it.Created), active: true, parked: true})
		}
	}
	slices.SortFunc(entries, func(a, b record) int {
		if c := a.at.Compare(b.at); c != 0 {
			return c
		}
		return strings.Compare(a.id, b.id)
	})
	r := Screening{Records: len(entries)}
	index := map[string][]record{}
	for _, x := range entries {
		if len([]rune(x.text)) >= 12 {
			index["text/"+x.text] = append(index["text/"+x.text], x)
		}
		if x.url != "" {
			index["url/"+x.url] = append(index["url/"+x.url], x)
		}
	}
	query := normal(brief) != "" || url != ""
	if query {
		entries = []record{{id: "request", text: normal(brief), project: project, url: url, active: true}}
	}
	for _, x := range entries {
		if !x.active || project != "" && x.project != project {
			continue
		}
		var found *Candidate
		best := 0
		for _, key := range []string{"text/" + x.text, "url/" + x.url} {
			for _, other := range index[key] {
				if other.id == x.id || other.id == x.from || other.from == x.id || other.project != x.project {
					continue
				}
				if x.url != "" && other.url != "" && x.url != other.url {
					continue
				}
				score := 0
				why := ""
				switch {
				case other.delivered && (query || !other.at.Before(x.at)):
					score, why = 3, "check whether existing delivery covers this request"
				case other.active && (query || other.at.Before(x.at) || other.at.Equal(x.at) && other.id < x.id):
					score, why = 2, "check for duplicate work already open"
				}
				if score <= best {
					continue
				}
				best = score
				via := "same normalized text"
				if strings.HasPrefix(key, "url/") {
					via = "same reference URL"
				}
				found = &Candidate{ID: x.id, Reason: why, Evidence: other.id + " · " + via, Updated: other.at}
			}
		}
		if found != nil {
			r.Candidates = append(r.Candidates, *found)
			continue
		}
		if x.parked && !x.at.IsZero() && x.at.Before(before) {
			r.Candidates = append(r.Candidates, Candidate{ID: x.id, Reason: "recheck whether this parked item still matters", Evidence: "no recorded review or update since cutoff", Updated: x.at})
		}
	}
	return r
}
