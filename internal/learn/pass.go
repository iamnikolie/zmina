package learn

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The weekly pass: one model run over what rose, at most three candidate changes to zmina, each with its evidence.
// The run is read-only and answers to CandidateSchema; it makes no task, pushes nothing and edits no file.
const (
	// MaxCandidates is the most a pass may propose; none is an answer too.
	MaxCandidates = 3
	// MaxExamples is how many events of one signal the run is shown.
	MaxExamples = 20
	// DetailCut is how much of an event's detail the run is shown.
	DetailCut = 300
	// PassWeeks is how many weeks of a risen signal the run is shown.
	PassWeeks = 8
	// Doc is the document the pass writes a revision of: the design's own, so the owner reads the loop in one place.
	Doc = "zmina-learn"
)

// Example is one event of a risen signal as the run sees it: no crew path, no transcript, the detail cut and scanned.
type Example struct {
	Day    string `json:"day"`
	Crew   string `json:"crew"`
	Role   string `json:"role,omitempty"`
	Task   string `json:"task,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// Past is a candidate of an earlier pass and how it ended, so the run does not propose what was tried.
type Past struct {
	ID       string `json:"id"`
	Signal   string `json:"signal"`
	Change   string `json:"change"`
	Verdict  string `json:"verdict,omitempty"`
	Answered string `json:"answered,omitempty"`
}

// Input is everything the run is given.
type Input struct {
	Day    string    `json:"day"`
	Rises  []Rise    `json:"rises"`
	Others []Rise    `json:"others"`
	Past   []Past    `json:"past,omitempty"`
	Missed []string  `json:"missed,omitempty"`
	Cost   []SigCost `json:"cost,omitempty"`
	// Examples are by signal.
	Examples map[string][]Example `json:"examples"`
}

// SigCost is what the tasks a signal fell on cost, API-equivalent dollars, and how many there were.
type SigCost struct {
	Signal  string  `json:"signal"`
	Tasks   int     `json:"tasks"`
	Dollars float64 `json:"dollars"`
}

// Candidate is one change the run proposes.
type Candidate struct {
	ID       string `json:"id,omitempty"`
	Signal   string `json:"signal"`
	Title    string `json:"title"`
	Evidence string `json:"evidence"`
	Cause    string `json:"cause"`
	Change   string `json:"change"`
	Forecast string `json:"forecast"`
	Risk     string `json:"risk"`
}

// Answer is the run's structured answer.
type Answer struct {
	Candidates []Candidate `json:"candidates"`
	// Note is anything the run wants the owner to know about the week as a whole, one paragraph at most.
	Note string `json:"note,omitempty"`
}

// CandidateSchema holds the run's answer.
const CandidateSchema = `{"type":"object","properties":{"candidates":{"type":"array","maxItems":3,"items":{"type":"object",` +
	`"properties":{"signal":{"type":"string"},"title":{"type":"string"},"evidence":{"type":"string"},` +
	`"cause":{"type":"string"},"change":{"type":"string"},"forecast":{"type":"string"},"risk":{"type":"string"}},` +
	`"required":["signal","title","evidence","cause","change","forecast","risk"]}},"note":{"type":"string"}},` +
	`"required":["candidates"]}`

// Cut is a detail on one line and at most DetailCut characters.
func Cut(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= DetailCut {
		return s
	}

	r := []rune(s)

	return string(r[:DetailCut-1]) + "…"
}

// Prompt is what the run is asked, with its input as JSON.
func Prompt(in Input) (string, error) {
	raw, err := json.Marshal(in)
	if err != nil {
		return "", err
	}

	return `You look at zmina's own shifts for one week. zmina is the program whose source is in the working directory: it
runs crews of AI coding agents in tmux (roles, tasks, reviews, delivery of lines, questions to the owner). A counter of
its event logs found the signals below risen against their own past. Propose at most three changes to zmina's source
that would move those numbers down. Zero is a fine answer when the evidence does not point at zmina itself.

Rules:
- Read the source (Read, Grep, Glob) before you name a change: name the file and the function, and what in it changes.
- Describe the behaviour the events show; do not guess at causes the events and the source do not support.
- The smallest change that would move the number. No rewrites, no new features beyond the fix.
- Evidence: how many, in which crews and roles, what the tasks cost (from the input; never invent a number).
- Forecast: a number the counter can check, e.g. "stuck at most 2 a week for 4 weeks after it ships" (the base m is
  in the input).
- Risk: what the change could make worse, naming the signal that would show it.
- Do not propose what the past candidates already tried, unless its verdict says it did not help and you say why
  this one differs.
- signal is one of the risen signals' names. Plain English, short sentences, no ids of live crews or paths outside the
  source.

Input (rises: the risen signals with 8 weeks of counts, oldest first, -1 a week not counted; others: the rest, for
context; examples: events of each risen signal, detail cut and scrubbed; cost: the tasks they fell on; past: earlier
candidates; missed: nodes or crews that could not be counted):

` + string(raw) + "\n", nil
}

// Vet keeps the candidates that name a risen signal and say every part, at most MaxCandidates, and numbers them
// C-1, C-2, C-3.
func Vet(ans Answer, risen []Rise) ([]Candidate, error) {
	names := map[string]bool{}
	for _, r := range risen {
		names[r.Signal] = true
	}

	var out []Candidate

	for _, c := range ans.Candidates {
		parts := []string{c.Signal, c.Title, c.Evidence, c.Cause, c.Change, c.Forecast, c.Risk}
		if !names[c.Signal] || slices.Contains(parts, "") {
			continue
		}

		if len(out) == MaxCandidates {
			break
		}

		c.ID = "C-" + strconv.Itoa(len(out)+1)
		out = append(out, c)
	}

	if len(ans.Candidates) > 0 && len(out) == 0 {
		return nil, errors.New("no candidate named a risen signal and said every part")
	}

	return out, nil
}

// Option is a candidate as an answer to the owner's question: its id and title, a few words.
func Option(c Candidate) string {
	title := Cut(c.Title)
	if r := []rune(title); len(r) > 40 {
		title = string(r[:39]) + "…"
	}

	return c.ID + ": " + title
}

// Nothing is the answer that makes no task; the question recommends it, so a question left to lapse starts nothing.
const Nothing = "nothing"

// Picked reads an owner's answer: the candidate it names (C-2, c2, "C-2: …"), or "" for nothing or anything else.
func Picked(answer string, cands []Candidate) string {
	a := strings.ToUpper(strings.TrimSpace(answer))
	a = strings.Replace(a, "C ", "C-", 1)

	for _, c := range cands {
		bare := strings.Replace(c.ID, "-", "", 1)
		if a == c.ID || a == bare || strings.HasPrefix(a, c.ID+":") || strings.HasPrefix(a, c.ID+" ") ||
			strings.HasPrefix(a, bare+":") || strings.HasPrefix(a, bare+" ") {
			return c.ID
		}
	}

	return ""
}

// Report is the revision's Markdown: the week's rises, the candidates, the note, and what earlier picks did.
func Report(day string, crews []string, rises []Rise, cands []Candidate, note string, checked []string, missed []string,
	spent float64) string {
	var b strings.Builder

	fmt.Fprintf(&b, "---\nkicker: zmina · learn · week to %s\ntitle: zmina learns from its shifts: the week to %s\n", day, day)
	fmt.Fprintf(&b, "short: zmina learn · %s\n---\n\n", day)

	if len(cands) == 0 {
		b.WriteString("> [!NOTE] No candidate this week\n> The counter saw a rise; the pass found no change to zmina that the evidence supports.\n\n")
	} else {
		fmt.Fprintf(&b, "> [!ASK] Pick one, or nothing\n> Answer the question on your list with %s or nothing. "+
			"Only a pick becomes a task; a question left to lapse starts nothing.\n\n", idsLine(cands))
	}

	b.WriteString("## What rose\n\n| Signal | Weeks, oldest first | Last 7 days | Base | Where |\n|---|---|---|---|---|\n")

	for _, r := range rises {
		weeks := make([]string, 0, len(r.Weeks))
		for _, n := range r.Weeks {
			weeks = append(weeks, cell(n))
		}

		base := strconv.FormatFloat(r.M, 'f', 1, 64)
		if r.Hard {
			base = "none: one is too many"
		}

		fmt.Fprintf(&b, "| %s | %s | %d | %s | %s |\n", r.Signal, strings.Join(weeks, " · "), r.X, base, topLine(r.Crews, 3))
	}

	fmt.Fprintf(&b, "\nCounted: %s.", strings.Join(crews, ", "))

	if len(missed) > 0 {
		fmt.Fprintf(&b, " Not counted: %s.", strings.Join(missed, "; "))
	}

	fmt.Fprintf(&b, " The pass cost $%.2f.\n\n", spent)

	for _, c := range cands {
		fmt.Fprintf(&b, "## %s · %s\n\n", c.ID, c.Title)
		fmt.Fprintf(&b, "- **Signal:** %s\n- **Evidence:** %s\n- **Cause:** %s\n- **Change:** %s\n- **Forecast:** %s\n- **Risk:** %s\n\n",
			c.Signal, c.Evidence, c.Cause, c.Change, c.Forecast, c.Risk)
	}

	if note = strings.TrimSpace(note); note != "" {
		fmt.Fprintf(&b, "## Note\n\n%s\n\n", note)
	}

	if len(checked) > 0 {
		b.WriteString("## Checked\n\n")

		for _, line := range checked {
			fmt.Fprintf(&b, "- %s\n", line)
		}

		b.WriteString("\n")
	}

	return b.String()
}

func idsLine(cands []Candidate) string {
	ids := make([]string, 0, len(cands))
	for _, c := range cands {
		ids = append(ids, c.ID)
	}

	return strings.Join(ids, ", ")
}

func cell(n int) string {
	if n < 0 {
		return "-"
	}

	return strconv.Itoa(n)
}

// topLine is the n biggest of a count, "a 3, b 1".
func topLine(m map[string]int, n int) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}

	slices.SortFunc(keys, func(a, b string) int {
		if m[a] != m[b] {
			return m[b] - m[a]
		}

		return strings.Compare(a, b)
	})

	parts := make([]string, 0, n)
	for i, k := range keys {
		if i == n {
			break
		}

		parts = append(parts, k+" "+strconv.Itoa(m[k]))
	}

	return strings.Join(parts, ", ")
}
