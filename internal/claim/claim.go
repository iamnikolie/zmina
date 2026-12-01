// Package claim tells what a worker's record says it did apart from what zmina saw itself. A role's words in a result cost it
// nothing; a commit, a file and a check's exit status do. Each fact of a record's text that zmina can check without reading
// it as a model would (a commit id, a path, a sentence that says tests pass, the task's criteria) gets a mark: checked and
// how, found otherwise, or only claimed. Nothing is refused for it: a claim stays a claim, shown as one.
//
// The package reads text and asks a World what is so; it runs no git and touches no file itself.
package claim

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The kinds of fact a record's text names.
const (
	KindCommit    = "commit"
	KindPath      = "path"
	KindTests     = "tests"
	KindCriterion = "criterion"
)

// The marks a fact gets.
const (
	// Checked: zmina saw it so itself; How says how.
	Checked = "checked"
	// Refuted: zmina looked and found it otherwise (no such commit, no such file, a commit that is not on the branch).
	Refuted = "refuted"
	// Claimed: the worker's word alone; How says why zmina could not back it.
	Claimed = "claimed"
	// NotAddressed: a criterion of the task the result does not speak of.
	NotAddressed = "not-addressed"
	// MetByCheck: a criterion that names the done check's command, which passed.
	MetByCheck = "met-by-check"
)

// Bounds on what one record is marked for: the first so many facts of each kind, in the order the record names them.
const (
	maxCommits = 16
	maxPaths   = 24
	maxTests   = 8
	factMax    = 120
)

// Mark is one fact of a record and what zmina made of it.
type Mark struct {
	Kind string `json:"kind"`
	// Fact is the fact as the record names it: a commit id, a path, the sentence, or a criterion's words.
	Fact string `json:"fact"`
	// N is a criterion's number, from 1.
	N     int    `json:"n,omitempty"`
	State string `json:"state"`
	How   string `json:"how"`
}

// Word is the mark as it is printed: "not addressed" for not-addressed.
func (m Mark) Word() string { return strings.ReplaceAll(m.State, "-", " ") }

// Line is the mark in one line: its word, its kind and fact, and how.
func (m Mark) Line() string {
	fact := m.Fact
	if m.Kind == KindTests {
		fact = strconv.Quote(fact)
	}

	what := m.Kind + " " + fact
	if m.Kind == KindCriterion {
		what = fmt.Sprintf("criterion %d (%s)", m.N, clip(m.Fact, 60))
	}

	return m.Word() + ": " + what + " · " + m.How
}

// Open says the mark is not zmina's own sight of the fact: a reviewer starts from these.
func (m Mark) Open() bool { return m.State != Checked && m.State != MetByCheck }

// rank orders marks worst first: refuted, not addressed, claimed, then what holds.
func (m Mark) rank() int {
	switch m.State {
	case Refuted:
		return 0
	case NotAddressed:
		return 1
	case Claimed:
		return 2
	default:
		return 3
	}
}

// World is what zmina asks to check a fact: git for commits, the file system for paths. An error says it could not tell, and
// the fact stays claimed.
type World interface {
	// Commit is the whole id of the commit name names, "" when it names none.
	Commit(name string) (string, error)
	// Where says where commit id is: the task's branch (onBranch), from before the task's fork (beforeFork), and the
	// branch's name, "" when the task has none.
	Where(id string) (branch string, onBranch, beforeFork bool, err error)
	// Exists says whether path is there: a relative one in the task's worktree.
	Exists(path string) (bool, error)
}

// Input is what a record is marked from.
type Input struct {
	// Values are the record's sections, Order their names in the shape's order.
	Values map[string]string
	Order  []string
	// Criteria are the task's; marked only for a result (Result).
	Criteria []string
	Result   bool
}

// Judge marks each fact of the record that zmina can check: what it names is read from the text, never judged.
func Judge(in Input, w World) []Mark {
	text := joined(in)

	var marks []Mark

	marks = append(marks, commits(text, w)...)
	marks = append(marks, paths(text, w)...)
	marks = append(marks, tests(text)...)

	if in.Result {
		marks = append(marks, criteria(text, in.Criteria)...)
	}

	return marks
}

// joined is the record's sections one after another, in the shape's order, then any the order does not name.
func joined(in Input) string {
	var b strings.Builder

	seen := make(map[string]bool, len(in.Order))

	for _, name := range in.Order {
		seen[name] = true
		b.WriteString(in.Values[name])
		b.WriteString("\n")
	}

	rest := make([]string, 0, len(in.Values))
	for name := range in.Values {
		if !seen[name] {
			rest = append(rest, name)
		}
	}

	slices.Sort(rest)

	for _, name := range rest {
		b.WriteString(in.Values[name])
		b.WriteString("\n")
	}

	return b.String()
}

var (
	hexRe    = regexp.MustCompile(`\b[0-9a-f]{7,40}\b`)
	digitRe  = regexp.MustCompile(`[0-9]`)
	letterRe = regexp.MustCompile(`[a-f]`)
	commitRe = regexp.MustCompile(`(?i)\bcommit`)
)

// commits marks each commit id the text names: a run of 7 to 40 lowercase hex digits with a digit and a letter in it. One
// that names no commit is marked only on a line that calls it a commit: other hex (a record's revision, a packet id) is no
// claim of work.
func commits(text string, w World) []Mark {
	var marks []Mark

	seen := map[string]bool{}

	for line := range strings.SplitSeq(text, "\n") {
		for _, tok := range hexRe.FindAllString(line, -1) {
			if seen[tok] || !digitRe.MatchString(tok) || !letterRe.MatchString(tok) || len(marks) >= maxCommits {
				continue
			}

			seen[tok] = true

			m, ok := commit(tok, commitRe.MatchString(line), w)
			if ok {
				marks = append(marks, m)
			}
		}
	}

	return marks
}

func commit(tok string, called bool, w World) (Mark, bool) {
	m := Mark{Kind: KindCommit, Fact: tok}

	id, err := w.Commit(tok)

	switch {
	case err != nil:
		if !called {
			return m, false
		}

		m.State, m.How = Claimed, "git could not tell: "+firstLine(err.Error())

		return m, true
	case id == "":
		if !called {
			return m, false
		}

		m.State, m.How = Refuted, "git knows no such commit in the task's repo"

		return m, true
	}

	branch, on, before, err := w.Where(id)

	switch {
	case err != nil:
		m.State, m.How = Claimed, "the commit is in the repo; git could not tell where: "+firstLine(err.Error())
	case branch == "":
		m.State, m.How = Checked, "the commit is in the task's repo (git); the task has no branch of its own"
	case on && before:
		m.State, m.How = Checked, "on "+branch+", from before the task's fork (git): not this task's work"
	case on:
		m.State, m.How = Checked, "on "+branch+" (git)"
	default:
		m.State, m.How = Refuted, "in the repo, not on "+branch+" (git)"
	}

	return m, true
}

var (
	lineRefRe = regexp.MustCompile(`(:[0-9]+(-[0-9]+)?)+$`)
	extRe     = regexp.MustCompile(`\.[A-Za-z0-9]{1,8}$`)
)

// paths marks each path the text names: a word with a slash in it that is no URL and no placeholder. One that is there is
// checked; one that is not is refuted only when it looks like a file (an extension, or a start of /, ./, ../ or ~/), since a
// slash also joins words (accept/reject, a branch name).
func paths(text string, w World) []Mark {
	var marks []Mark

	seen := map[string]bool{}

	for word := range strings.FieldsSeq(text) {
		p := pathOf(word)
		if p == "" || seen[p] || len(marks) >= maxPaths {
			continue
		}

		seen[p] = true

		m := Mark{Kind: KindPath, Fact: clip(p, factMax)}

		ok, err := w.Exists(p)

		switch {
		case err != nil:
			if !looksLikeFile(p) {
				continue
			}

			m.State, m.How = Claimed, "could not tell: "+firstLine(err.Error())
		case ok:
			m.State, m.How = Checked, "it is there"
		case looksLikeFile(p):
			m.State, m.How = Refuted, "not found"
		default:
			continue
		}

		marks = append(marks, m)
	}

	return marks
}

// pathOf is the path a word names, "" when it names none: a Markdown link's target, quotes, brackets and trailing
// punctuation off, a line reference
// (:12, :12-30) and an anchor (#Heading) off.
func pathOf(word string) string {
	if _, target, ok := strings.Cut(word, "]("); ok {
		word = target // a Markdown link: its target
	}

	p := strings.Trim(word, "`'\"()[]{},;")
	p = strings.TrimRight(p, ".:!?")

	if i := strings.IndexByte(p, '#'); i >= 0 {
		p = p[:i]
	}

	p = lineRefRe.ReplaceAllString(p, "")

	if !strings.Contains(p, "/") || strings.Contains(p, "://") || strings.HasPrefix(p, "-") || strings.ContainsAny(p, "<>*$|=@`'\"") ||
		strings.Contains(p, "...") || p == "/" || !utf8.ValidString(p) {
		return ""
	}

	return p
}

func looksLikeFile(p string) bool {
	for _, start := range []string{"/", "./", "../", "~/"} {
		if strings.HasPrefix(p, start) {
			return true
		}
	}

	return extRe.MatchString(p[strings.LastIndexByte(p, '/')+1:])
}

var (
	sentenceRe = regexp.MustCompile(`[^.!?;\n]+`)
	testsRe    = regexp.MustCompile(`(?i)\b(make test|go test|tests?|lint|linter|golangci-lint|go vet|ci|build)\b`)
	passRe     = regexp.MustCompile(`(?i)\b(pass|passes|passed|passing|green|clean|ok|succeeds?|succeeded)\b`)
	negRe      = regexp.MustCompile(`(?i)\b(not|never|fail|fails|failed|failing|don't|doesn't|didn't|isn't|aren't|unknown)\b`)
)

// tests marks each sentence that says tests, a lint or a build pass: the worker's word until a check that ran backs it
// (Overlay).
func tests(text string) []Mark {
	var marks []Mark

	seen := map[string]bool{}

	for _, s := range sentenceRe.FindAllString(text, -1) {
		s = strings.Join(strings.Fields(s), " ")
		if s == "" || seen[s] || !testsRe.MatchString(s) || !passRe.MatchString(s) || negRe.MatchString(s) || len(marks) >= maxTests {
			continue
		}

		seen[s] = true

		marks = append(marks, Mark{Kind: KindTests, Fact: clip(s, factMax), State: Claimed, How: noCheck})
	}

	return marks
}

const noCheck = "the worker's word: no check run backs it"

// criteria marks each criterion of the task: claimed when the result names it (by its number at a line's start, as
// "criterion N", or by the start of its words), not addressed when it does not. Whether it holds is the worker's word: that
// is no fact zmina can read off the text.
func criteria(text string, list []string) []Mark {
	norm := strings.ToLower(strings.Join(strings.Fields(text), " "))

	marks := make([]Mark, 0, len(list))

	for i, c := range list {
		n := i + 1
		m := Mark{Kind: KindCriterion, Fact: clip(c, factMax), N: n}

		if namesCriterion(text, norm, c, n) {
			m.State, m.How = Claimed, "the result speaks of it; whether it holds is the worker's word"
		} else {
			m.State, m.How = NotAddressed, "the result does not name it, by number or by its words"
		}

		marks = append(marks, m)
	}

	return marks
}

func namesCriterion(text, norm, c string, n int) bool {
	num := strconv.Itoa(n)
	byNumber := regexp.MustCompile(`(?im)^\s*[-*]?\s*(criterion\s*)?#?` + num + `[.):]|\bcriteri(on|a)\s*#?` + num + `\b`)

	if byNumber.MatchString(text) {
		return true
	}

	words := strings.ToLower(strings.Join(strings.Fields(c), " "))
	if r := []rune(words); len(r) > 40 {
		words = string(r[:40])
	}

	return len([]rune(words)) >= 12 && strings.Contains(norm, words)
}

// Check is the done check's run as the task keeps it, for Overlay.
type Check struct {
	Run    string
	Commit string
	// Passed: it exited 0; Nothing: it found nothing to check.
	Passed  bool
	Nothing bool
}

// Overlay is marks with what the done check's run backs: a sentence that says tests pass is checked when the check passed
// (zmina does not read what the check runs, and says so), and a criterion is met by the check when it names the check's own
// command and that passed. Marks without a check run come back as they are.
func Overlay(marks []Mark, criteria []string, c *Check) []Mark {
	out := make([]Mark, 0, len(marks))

	for _, m := range marks {
		switch {
		case c == nil:
		case m.Kind == KindTests && m.State == Claimed && c.Passed:
			m.State, m.How = Checked, fmt.Sprintf("backed by the done check: %s exited 0 at %s; what it runs is the crew's, zmina does not read it",
				clip(c.Run, 80), short(c.Commit))
		case m.Kind == KindTests && m.State == Claimed && c.Nothing:
			m.How = "the done check found nothing to check: the worker's word"
		case m.Kind == KindCriterion && c.Passed && m.N >= 1 && m.N <= len(criteria) && namesRun(criteria[m.N-1], c.Run):
			m.State, m.How = MetByCheck, fmt.Sprintf("it names the done check's command, which exited 0 at %s", short(c.Commit))
		}

		out = append(out, m)
	}

	return out
}

func namesRun(criterion, run string) bool {
	run = strings.TrimSpace(run)

	return len(run) >= 4 && strings.Contains(criterion, run)
}

// Sorted is marks worst first (refuted, not addressed, claimed, then what holds), each kind in the record's order.
func Sorted(marks []Mark) []Mark {
	out := slices.Clone(marks)
	slices.SortStableFunc(out, func(a, b Mark) int { return cmp.Compare(a.rank(), b.rank()) })

	return out
}

// Tally is the count of marks by word, worst first: "1 refuted · 2 claimed · 3 checked".
func Tally(marks []Mark) string {
	counts := map[string]int{}
	for _, m := range marks {
		counts[m.State]++
	}

	parts := make([]string, 0, len(counts))

	for _, state := range []string{Refuted, NotAddressed, Claimed, MetByCheck, Checked} {
		if counts[state] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[state], strings.ReplaceAll(state, "-", " ")))
		}
	}

	return strings.Join(parts, " · ")
}

func short(id string) string { return id[:min(len(id), 8)] }

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")

	return clip(s, 160)
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}

	return string(r[:n-1]) + "…"
}
