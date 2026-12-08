package cmd

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/task"
)

// The day's map: the roles that worked today, the projects they worked in and what came out of each, read from the tasks
// closed as done today and the roles at work now. Three rows on the page, joined by lines: role → project → outputs.

// uiOut is one thing a task left: a merge request, a commit, a branch, a link or a file.
type uiOut struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// uiToday is the day's map.
type uiToday struct {
	Now      time.Time        `json:"now"`
	Roles    []uiTodayRole    `json:"roles"`
	Projects []uiTodayProject `json:"projects"`
	// More is how many projects of the day the map leaves out (the least busy).
	More int `json:"more,omitempty"`
}

// uiTodayRole is a role that worked today: how many tasks it closed, and whether it is at work now.
type uiTodayRole struct {
	Key  string `json:"key"`
	Role string `json:"role"`
	Crew string `json:"crew"`
	Org  string `json:"org,omitempty"`
	Done int    `json:"done"`
	Busy bool   `json:"busy,omitempty"`
}

// uiTodayProject is a project worked in today: the last thing done there and by whom, a mark for each task closed in the
// day (oldest first, by role), the roles that worked in it and what came out.
type uiTodayProject struct {
	Key   string      `json:"key"`
	Name  string      `json:"name"`
	Crew  string      `json:"crew"`
	Org   string      `json:"org,omitempty"`
	Last  uiTodayLast `json:"last"`
	Marks []string    `json:"marks"`
	Roles []string    `json:"roles"`
	Done  int         `json:"done"`
	Out   []uiOut     `json:"out"`
	// Outs is how many outputs the day left in all; Out the newest of them.
	Outs int `json:"outs"`
	// Items are the day's tasks done there, newest first (what the card opens to); At when the newest closed.
	Items []uiTodayLast `json:"items"`
	At    time.Time     `json:"at"`

	lastReview bool
}

// uiTodayLast is the newest thing done in a project.
type uiTodayLast struct {
	Role string    `json:"role"`
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}

const (
	todayProjects = 8  // the busiest projects the map shows
	todayRoles    = 12 // the busiest roles
	todayMarks    = 16 // marks on a project's strip
	todayOuts     = 3  // outputs a project's card names
	todayItems    = 12 // tasks a project's card opens to
)

// todayOf lays the snapshot out as the day's map. A crew filter (an org's name) keeps its crews only.
func todayOf(s uiSnapshot, orgs []uiMapOrg, org string) uiToday {
	m := mapOf(s, orgs)
	day := uiToday{Now: s.Now, Roles: []uiTodayRole{}, Projects: []uiTodayProject{}}

	orgOf := map[string]string{}
	for _, c := range m.Crews {
		orgOf[c.Key] = c.Org
	}

	roles := map[string]*uiTodayRole{}
	role := func(crew, name string) *uiTodayRole {
		key := crew + "/" + baseRole(name)
		if r, ok := roles[key]; ok {
			return r
		}

		r := &uiTodayRole{Key: key, Role: baseRole(name), Crew: shownCrew(crewName(s, crew), orgOf[crew]), Org: orgOf[crew]}
		roles[key] = r

		return r
	}

	projects := map[string]*uiTodayProject{}

	for _, cv := range s.Crews {
		if org != "" && orgOf[cv.Key] != org {
			continue
		}

		done := append([]uiDone(nil), cv.Done...)
		sort.Slice(done, func(i, j int) bool { return done[i].At.Before(done[j].At) })

		for _, d := range done {
			name := projectOfDone(d)
			if name == "" || d.Role == "" {
				continue
			}

			r := role(cv.Key, d.Role)
			r.Done++

			key := cv.Key + "/" + name

			p, ok := projects[key]
			if !ok {
				p = &uiTodayProject{Key: key, Name: name, Crew: shownCrew(cv.Name, orgOf[cv.Key]), Org: orgOf[cv.Key], Marks: []string{}, Roles: []string{}, Out: []uiOut{},
					Items: []uiTodayLast{}}
				projects[key] = p
			}

			p.Done++
			p.Marks = append(p.Marks, r.Key)

			if !contains(p.Roles, r.Key) {
				p.Roles = append(p.Roles, r.Key)
			}

			text := d.Did
			if text == "" {
				text = d.Title
			}

			// The last thing done is the last step; a review counts as a mark, and is the last only while no step is.
			if !d.Review || p.Last.Text == "" || p.lastReview {
				p.Last = uiTodayLast{Role: r.Role, Text: clipRunes(text, 90), At: d.At}
				p.lastReview = d.Review
			}

			if d.At.After(p.At) {
				p.At = d.At
			}
			p.Items = append([]uiTodayLast{{Role: r.Role, Text: clipRunes(d.Title, 120), At: d.At}}, p.Items...)
			p.Outs += len(d.Out)
			p.Out = append(d.Out, p.Out...) // newest first
		}

		for _, r := range cv.Roles {
			if r.State == "up" && working(r.Status) {
				role(cv.Key, r.Role).Busy = true
			}
		}
	}

	list := make([]*uiTodayProject, 0, len(projects))
	for _, p := range projects {
		if len(p.Marks) > todayMarks {
			p.Marks = p.Marks[len(p.Marks)-todayMarks:]
		}

		if len(p.Items) > todayItems {
			p.Items = p.Items[:todayItems]
		}

		if len(p.Out) > todayOuts {
			p.Out = p.Out[:todayOuts]
		}

		list = append(list, p)
	}

	sort.Slice(list, func(i, j int) bool {
		if list[i].Done != list[j].Done {
			return list[i].Done > list[j].Done
		}

		return list[i].At.After(list[j].At)
	})

	if len(list) > todayProjects {
		day.More = len(list) - todayProjects
		list = list[:todayProjects]
	}

	// The roles row: the roles of the projects shown, busiest first, then a role at work now in none of them.
	shown := map[string]bool{}
	for _, p := range list {
		day.Projects = append(day.Projects, *p)
		for _, k := range p.Roles {
			shown[k] = true
		}
	}

	rs := make([]*uiTodayRole, 0, len(roles))
	for k, r := range roles {
		if shown[k] || r.Busy {
			rs = append(rs, r)
		}
	}

	sort.Slice(rs, func(i, j int) bool {
		if rs[i].Done != rs[j].Done {
			return rs[i].Done > rs[j].Done
		}

		return rs[i].Key < rs[j].Key
	})

	if len(rs) > todayRoles {
		rs = rs[:todayRoles]
	}

	for _, r := range rs {
		day.Roles = append(day.Roles, *r)
	}

	return day
}

// shownCrew is how the map names a crew: the unnamed one (default) by its organization.
func shownCrew(name, org string) string {
	if name == "default" && org != "" {
		return org
	}

	return name
}

// crewName is a crew key's short name.
func crewName(s uiSnapshot, key string) string {
	for _, c := range s.Crews {
		if c.Key == key {
			return c.Name
		}
	}

	return filepath.Base(key)
}

var (
	reviewHead = regexp.MustCompile(`(?i)^(review(\s+of\s+T-\d+)?|re-?check|verify)\s*[:·]\s*`)
	projHead   = regexp.MustCompile(`^([\p{L}\p{N}][\p{L}\p{N}._-]{1,23}):\s`)
)

// projectOfDone is where a task done today was: its project, else the name its title starts with ("shop: security
// fixes", a review's "review: shop: …"). Empty when neither says.
func projectOfDone(d uiDone) string {
	if d.Project != "" {
		return d.Project
	}

	title := reviewHead.ReplaceAllString(strings.TrimSpace(d.Title), "")
	if m := projHead.FindStringSubmatch(title); m != nil {
		return strings.ToLower(m[1])
	}

	return ""
}

// handoffs keeps what handoffDigest read, by the result's file: a done task's result does not change.
var handoffs = struct {
	sync.Mutex
	m map[string]handoffSeen
}{m: map[string]handoffSeen{}}

type handoffSeen struct {
	did string
	out []uiOut
}

// handoffDigest is what a task's handoff says was done (its first line) and what came of it (outputsOf its artifacts).
func handoffDigest(dir string, t task.Task) (string, []uiOut) {
	if t.Result == nil {
		return "", nil
	}

	key := dir + "\x00" + t.ID + "\x00" + t.Result.Revision

	handoffs.Lock()
	seen, ok := handoffs.m[key]
	handoffs.Unlock()

	if ok {
		return seen.did, seen.out
	}

	d, err := record.Load(dir, "result", t.ID, t.Result.Revision)
	if err != nil {
		return "", nil
	}

	did := firstLineOf(d.Values["summary"])
	if did == "" {
		did = firstLineOf(d.Values["done"])
	}

	seen = handoffSeen{did: clipRunes(did, 160), out: outputsOf(d.Values["artifacts"] + "\n" + d.Values["result_is_in"])}

	handoffs.Lock()
	if len(handoffs.m) > 4096 {
		handoffs.m = map[string]handoffSeen{}
	}
	handoffs.m[key] = seen
	handoffs.Unlock()

	return seen.did, seen.out
}

var (
	outMR     = regexp.MustCompile(`\b(?:MR\s*)?!(\d{1,6})\b`)
	outPR     = regexp.MustCompile(`\bPR\s*#(\d{1,6})\b`)
	outURL    = regexp.MustCompile(`https?://[^\s)>\]"'` + "`" + `]+`)
	outBranch = regexp.MustCompile(`\bbranch(?:es)?\s+` + "`?" + `([\w.-]+/[\w./-]+)`)
	outCommit = regexp.MustCompile(`\b([0-9a-f]{7,12})\b`)
	outFile   = regexp.MustCompile(`(?:^|\s|` + "`" + `)((?:~|\.{0,2})/?[\w.-]+(?:/[\w.-]+)+\.(?:md|pdf|html|png|jpg|mp4|csv|json|yaml|docx|xlsx))\b`)
)

// outputsOf reads what a handoff's artifacts name: merge requests and pull requests, links, branches, commits and files,
// each once, in that order.
func outputsOf(text string) []uiOut {
	var out []uiOut

	seen := map[string]bool{}
	add := func(kind, v string) {
		if v == "" || seen[kind+v] {
			return
		}

		seen[kind+v] = true
		out = append(out, uiOut{Kind: kind, Text: v})
	}

	for _, m := range outMR.FindAllStringSubmatch(text, -1) {
		add("mr", "!"+m[1])
	}

	for _, m := range outPR.FindAllStringSubmatch(text, -1) {
		add("mr", "#"+m[1])
	}

	for _, u := range outURL.FindAllString(text, -1) {
		add("link", strings.TrimRight(u, ".,;:"))
	}

	for _, m := range outBranch.FindAllStringSubmatch(text, -1) {
		add("branch", strings.TrimRight(m[1], ".,;:"))
	}

	for _, m := range outFile.FindAllStringSubmatch(text, -1) {
		add("file", filepath.Base(m[1]))
	}

	for _, m := range outCommit.FindAllStringSubmatch(text, -1) {
		if strings.ContainsAny(m[1], "abcdef") && strings.ContainsAny(m[1], "0123456789") {
			add("commit", m[1])
		}
	}

	return out
}

// uiTodayRoute serves the day's map: GET api/board/today[?org=<name>].
func (a *app) uiTodayRoute(mux *http.ServeMux, shared func() []byte) {
	mux.HandleFunc("GET /api/board/today", func(w http.ResponseWriter, r *http.Request) {
		var s uiSnapshot
		if err := json.Unmarshal(shared(), &s); err != nil {
			http.Error(w, "no snapshot yet", http.StatusServiceUnavailable)

			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(todayOf(s, uiOrgs(), r.URL.Query().Get("org")))
	})
}
