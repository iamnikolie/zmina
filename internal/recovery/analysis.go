package recovery

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/pass"
)

// Intervention is one task exposed to one action. A group restart produces
// one row per task. Taskless or ambiguous actions stay visible as unbound.
type Intervention struct {
	At       time.Time `json:"at"`
	Kind     string    `json:"kind"`
	Source   string    `json:"source"`
	Role     string    `json:"role"`
	Task     string    `json:"task,omitempty"`
	Outcome  string    `json:"outcome"`
	Evidence string    `json:"evidence,omitempty"`
	Seconds  int64     `json:"seconds,omitempty"`
}

type Tally struct {
	Kind       string `json:"kind"`
	Progress   int    `json:"progress"`
	NoProgress int    `json:"no_progress"`
	Pending    int    `json:"pending"`
	Superseded int    `json:"superseded"`
	Unbound    int    `json:"unbound"`
}

// Cluster groups by the recorded failure mechanism. A repeated reminder
// remains one line case, a reopened task begins a new episode. Events without
// a stable case identifier are counted separately and never guessed together.
type Cluster struct {
	Cause   string `json:"cause"`
	Cases   int    `json:"cases"`
	Events  int    `json:"events"`
	Unbound int    `json:"unbound"`
	Linked  int    `json:"linked,omitempty"`
}

type Analysis struct {
	From          time.Time      `json:"from"`
	To            time.Time      `json:"to"`
	Within        int64          `json:"within_seconds"`
	Totals        []Tally        `json:"totals"`
	Causes        []Cluster      `json:"causes"`
	Interventions []Intervention `json:"interventions"`
}

var (
	taskKey   = regexp.MustCompile(`^[A-Z]+-[0-9]+$`)
	signalKey = regexp.MustCompile(`^S-[0-9]+$`)
	revision  = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

type history struct {
	Analysis
	span      time.Duration
	open      map[string]string
	accepted  map[string]bool
	episode   map[string]int
	latest    map[string]int
	revisions map[string]bool
	cases     map[string]bool
	groups    map[string]*Cluster
	looping   map[string]time.Time
}

// Analyze reads the local log in time order. Lookback events establish
// assignments and previous revisions but do not enter the reported cohort.
func Analyze(evs []events.Event, from, to time.Time, within time.Duration) Analysis {
	h := history{
		Analysis: Analysis{From: from, To: to, Within: int64(within.Seconds()), Totals: []Tally{}, Causes: []Cluster{}, Interventions: []Intervention{}},
		span:     within, open: map[string]string{}, accepted: map[string]bool{}, episode: map[string]int{},
		latest: map[string]int{}, revisions: map[string]bool{}, cases: map[string]bool{}, groups: map[string]*Cluster{}, looping: map[string]time.Time{},
	}
	ordered := slices.Clone(evs)
	slices.SortStableFunc(ordered, func(a, b events.Event) int { return a.TS.Compare(b.TS) })
	for _, e := range ordered {
		if e.TS.IsZero() || !e.TS.Before(to) {
			continue
		}
		h.read(e)
	}
	return h.finish()
}

func (h *history) read(e events.Event) {
	id := e.Task
	if !e.TS.Before(h.From) {
		h.incident(e)
	}
	switch e.Event {
	case "task":
		h.taskChange(e)
	case "accepted":
		if old := h.open[id]; old != "" && old != e.Role {
			h.interrupt(id, e.TS)
		}
		h.open[id], h.accepted[id] = e.Role, true
	case "checkpoint", "result":
		rev, _, _ := strings.Cut(e.Detail, " ")
		key := id + "/" + e.Event + "/" + rev
		if !revision.MatchString(rev) || h.revisions[key] {
			return
		}
		h.revisions[key] = true
		h.progress(e, e.Event)
		h.episode[id]++
	case "go-on", "recovery-nudge", "recovery-resume", "restarted":
		kind := "nudge"
		if e.Event == "restarted" {
			// Context cleanup after completion has no unfinished task.
			if strings.HasPrefix(e.Detail, "task done: ") {
				return
			}
			kind = "restart"
		}
		if e.Event == "recovery-resume" {
			kind = "resume"
		}
		for _, id := range strings.Split(e.Task, ",") {
			h.start(e, kind, e.Role, strings.TrimSpace(id))
		}
	case "pass-step":
		a, ok := pass.RecordedAction(e.Detail)
		if !ok {
			return
		}
		switch a.Op {
		case pass.OpTell, pass.OpRestart:
			kind := "nudge"
			if a.Op == pass.OpRestart {
				kind = "restart"
			}
			h.start(e, kind, a.Role, h.onlyAccepted(a.Role))
		case pass.OpReassign:
			// task set logs the actual assignment before pass-step records
			// the decision. Do not count the same handover twice.
			if i, ok := h.latest[a.Task]; ok {
				prev := &h.Interventions[i]
				if prev.Kind == "reassign" && prev.Source == "task" && prev.Role == a.Role && e.TS.Sub(prev.At) <= 2*time.Minute {
					prev.Source = "pass-step"
					return
				}
			}
			h.start(e, "reassign", a.Role, a.Task)
		}
	}
}

func (h *history) taskChange(e events.Event) {
	id := e.Task
	word, _, _ := strings.Cut(e.Detail, ", ")
	switch {
	case word == "done" || strings.HasPrefix(e.Detail, "done,"):
		h.progress(e, "done")
		h.interrupt(id, e.TS)
		delete(h.open, id)
		delete(h.accepted, id)
		return
	case word == "parked" || word == "dropped":
		h.interrupt(id, e.TS)
		delete(h.open, id)
		delete(h.accepted, id)
		return
	case word == "new" || strings.HasPrefix(word, "new: ") || word == "open" && h.open[id] == "":
		h.episode[id]++
		h.open[id] = e.Role
		delete(h.accepted, id)
	}
	// Only the structured change before an optional note can name a transfer.
	changes, _, _ := strings.Cut(e.Detail, ", note:")
	if !strings.HasPrefix(e.Detail, "new") && !strings.HasPrefix(e.Detail, "note:") &&
		slices.Contains(strings.Split(changes, ", "), "role "+e.Role) && e.Role != "" {
		if old := h.open[id]; old != "" && old != e.Role {
			h.episode[id]++
			h.start(e, "reassign", e.Role, id)
		}
		h.open[id] = e.Role
		delete(h.accepted, id)
	}
}

func (h *history) onlyAccepted(role string) string {
	one := ""
	for id, holder := range h.open {
		if role != holder {
			continue
		}
		if one != "" || !h.accepted[id] {
			return ""
		}
		one = id
	}
	return one
}

func (h *history) start(e events.Event, kind, role, id string) {
	if e.TS.Before(h.From) {
		return
	}
	row := Intervention{At: e.TS, Kind: kind, Source: e.Event, Role: role, Task: id}
	if role == "" || !taskKey.MatchString(id) {
		row.Task, row.Outcome = "", "unbound"
	} else {
		h.interrupt(id, e.TS)
		h.latest[id] = len(h.Interventions)
	}
	h.Interventions = append(h.Interventions, row)
}

func (h *history) interrupt(id string, at time.Time) {
	if i, ok := h.latest[id]; ok {
		prev := &h.Interventions[i]
		if prev.Outcome == "" && at.Sub(prev.At) <= h.span {
			prev.Outcome = "superseded"
		}
		delete(h.latest, id)
	}
}

func (h *history) progress(e events.Event, what string) {
	if i, ok := h.latest[e.Task]; ok {
		r := &h.Interventions[i]
		delay := e.TS.Sub(r.At)
		if delay > 0 && delay <= h.span && r.Role == e.Role && r.Outcome == "" {
			r.Outcome, r.Evidence, r.Seconds = "progress", what, int64(delay.Seconds())
		}
	}
}

func (h *history) incident(e events.Event) {
	var cause, key string
	switch e.Event {
	case "tool-loop":
		cause = "identical-tool-errors"
	case "stuck":
		cause = "busy-timeout"
	case "idle-holding", "stalled":
		cause = "idle-with-open-task"
	case "recovery-held":
		cause = "recovery-held"
		switch e.Detail {
		case "no current readable checkpoint", "could not prepare a current packet":
			cause = "checkpoint-unavailable"
		case "recovery post failed or unconfirmed":
			cause = "recovery-post-uncertain"
		}
	case "review-stalled":
		cause = "review-stalled"
		if strings.Contains(e.Detail, "no seat took it") {
			cause = "review-seat-unavailable"
		}
	case "crash-loop":
		cause = "repeated-exit"
	case "trim-stuck":
		cause = "compaction-insufficient"
	case "renoted":
		cause = "unacknowledged-line"
		id, _, _ := strings.Cut(e.Detail, " ")
		if signalKey.MatchString(id) {
			key = id
		}
	case "post-failed":
		cause = "post-failed"
	case "state-unsaved":
		cause = "state-save-failed"
	default:
		return
	}
	if key == "" && taskKey.MatchString(e.Task) {
		key = e.Task + "/" + strconv.Itoa(h.episode[e.Task])
	}
	// A concrete repeated failure can explain later symptoms of the same
	// task episode on that seat. New work evidence ends the episode. Never
	// link across role copies or use message text to manufacture a case.
	linked := false
	if key != "" {
		subject := e.Role + "/" + key
		if cause == "identical-tool-errors" {
			h.looping[subject] = e.TS
		} else if at, ok := h.looping[subject]; ok && e.TS.Sub(at) <= h.span &&
			(cause == "idle-with-open-task" || cause == "busy-timeout" || cause == "recovery-held") {
			cause, linked = "identical-tool-errors", true
		}
	}
	group := h.groups[cause]
	if group == nil {
		group = &Cluster{Cause: cause}
		h.groups[cause] = group
	}
	group.Events++
	if linked {
		group.Linked++
	}
	if key == "" {
		group.Unbound++
		return
	}
	caseID := cause + "/" + e.Role + "/" + key
	if !h.cases[caseID] {
		h.cases[caseID] = true
		group.Cases++
	}
}

func (h *history) finish() Analysis {
	byKind := map[string]*Tally{}
	for i := range h.Interventions {
		r := &h.Interventions[i]
		if r.Outcome == "" {
			r.Outcome = "no-progress"
			if r.At.Add(h.span).After(h.To) {
				r.Outcome = "pending"
			}
		}
		a := byKind[r.Kind]
		if a == nil {
			a = &Tally{Kind: r.Kind}
			byKind[r.Kind] = a
		}
		switch r.Outcome {
		case "progress":
			a.Progress++
		case "no-progress":
			a.NoProgress++
		case "pending":
			a.Pending++
		case "superseded":
			a.Superseded++
		case "unbound":
			a.Unbound++
		}
	}
	for _, kind := range []string{"nudge", "resume", "restart", "reassign"} {
		if a := byKind[kind]; a != nil {
			h.Totals = append(h.Totals, *a)
		}
	}
	for _, g := range h.groups {
		h.Causes = append(h.Causes, *g)
	}
	slices.SortFunc(h.Causes, func(a, b Cluster) int { return strings.Compare(a.Cause, b.Cause) })
	return h.Analysis
}
