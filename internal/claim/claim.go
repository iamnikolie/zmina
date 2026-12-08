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
	// KindCheck is the done check the task was closed on: zmina ran it itself (Overlay).
	KindCheck = "check"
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
	// MetByCheck: a criterion whose words say only that the done check's command passes, and it passed.
	MetByCheck = "met-by-check"
	// Stale: a criterion's mark whose words were changed or taken off the task after the record was marked.
	Stale = "stale"
)

// Bounds on what one record is marked for: the first so many facts of each kind, in the order the record names them, and the
// most zmina asks its World for each kind, a miss included (a hex word that names no commit costs git as much as one that does).
const (
	maxCommits      = 16
	maxCommitProbes = 32
	maxPaths        = 24
	maxPathProbes   = 64
	maxTests        = 8
	factMax         = 120
)

// Mark is one fact of a record and what zmina made of it.
type Mark struct {
	Kind string `json:"kind"`
	// Fact is the fact as the record names it: a commit id, a path, the sentence, or a criterion's words. A sentence and a
	// criterion are kept whole, since a check backs or meets them by all their words; Line clips them.
	Fact string `json:"fact"`
	// N is a criterion's number, from 1.
	N     int    `json:"n,omitempty"`
	State string `json:"state"`
	How   string `json:"how"`
	// Exact says a sentence's Fact is its exact text, trimmed at the ends only. A sentence marked before had its runs of
	// whitespace read as one, which can make it another command than the one it named: no check backs such a mark.
	Exact bool `json:"exact,omitempty"`
}

// Word is the mark as it is printed: "not addressed" for not-addressed.
func (m Mark) Word() string { return strings.ReplaceAll(m.State, "-", " ") }

// Line is the mark in one line: its word, its kind and fact, and how.
func (m Mark) Line() string {
	fact := m.Fact
	if m.Kind == KindTests {
		fact = strconv.Quote(clip(fact, factMax))
	}

	what := m.Kind + " " + fact

	switch {
	case m.Kind == KindCriterion && m.N == 0:
		what = fmt.Sprintf("criterion (%s)", clip(m.Fact, 60))
	case m.Kind == KindCriterion:
		what = fmt.Sprintf("criterion %d (%s)", m.N, clip(m.Fact, 60))
	case m.Kind == KindCheck:
		what = "done check " + fact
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
	case Claimed, Stale:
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
	probes := 0

	for line := range strings.SplitSeq(text, "\n") {
		for _, tok := range hexRe.FindAllString(line, -1) {
			if seen[tok] || !digitRe.MatchString(tok) || !letterRe.MatchString(tok) {
				continue
			}

			if len(marks) >= maxCommits || probes >= maxCommitProbes {
				return marks
			}

			seen[tok], probes = true, probes+1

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
	probes := 0

	for word := range strings.FieldsSeq(text) {
		p := pathOf(word)
		if p == "" || seen[p] {
			continue
		}

		if len(marks) >= maxPaths || probes >= maxPathProbes {
			return marks
		}

		seen[p], probes = true, probes+1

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
	if strings.Contains(p, "...") {
		return "" // a package pattern (./...) or an ellipsis, no file
	}

	p = strings.TrimRight(p, ".:!?")

	if i := strings.IndexByte(p, '#'); i >= 0 {
		p = p[:i]
	}

	p = lineRefRe.ReplaceAllString(p, "")

	if !strings.Contains(p, "/") || strings.Contains(p, "://") || strings.HasPrefix(p, "-") || strings.ContainsAny(p, "<>*$|=@`'\"") ||
		strings.Trim(p, "./") == "" || !utf8.ValidString(p) {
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
	sentenceRe = regexp.MustCompile(`[^!?;\n]+`)
	// stopRe is a full stop: a period that ends a word and is followed by a space or the end, not one of a command's (go test
	// ./...), a file's (claim_test.go) or a version's (v1.2).
	stopRe  = regexp.MustCompile(`([^.])\.(\s|$)`)
	testsRe = regexp.MustCompile(`(?i)\b(make test|go test|tests?|lint|linter|golangci-lint|go vet|ci|build)\b`)
	passRe  = regexp.MustCompile(`(?i)\b(pass|passes|passed|passing|green|clean|ok|succeeds?|succeeded)\b`)
	negRe   = regexp.MustCompile(`(?i)\b(not|never|fail|fails|failed|failing|don't|doesn't|didn't|isn't|aren't|unknown)\b`)
)

// tests marks each sentence that says tests, a lint or a build pass: the worker's word until a check that ran backs it
// (Overlay). The sentence is its exact text, trimmed at the ends only: whitespace inside it may be part of a command it names
// (test "a  b" = "a b" is not test "a b" = "a b").
func tests(text string) []Mark {
	var marks []Mark

	seen := map[string]bool{}

	for _, s := range sentenceRe.FindAllString(stopRe.ReplaceAllString(text, "$1\n"), -1) {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] || !testsRe.MatchString(s) || !passRe.MatchString(s) || negRe.MatchString(s) || len(marks) >= maxTests {
			continue
		}

		seen[s] = true

		marks = append(marks, Mark{Kind: KindTests, Fact: s, State: Claimed, How: noCheck, Exact: true})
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
		m := Mark{Kind: KindCriterion, Fact: c, N: n}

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

// Overlay is marks with what is so now: the task's criteria as they stand, and what the done check's run backs.
//
// A criterion's mark is of the words it was saved against: it is laid on the criterion with those words now (wherever it
// moved to), and one whose words are no longer a criterion says so; a criterion of the task the record was not marked against
// (result: the marks are a result's) is not addressed by it. The done check that ran is a fact of its own, checked: zmina ran
// it. It backs a sentence that says tests pass, and meets a criterion, only when all its words say that the check's whole command
// passed (certifies): zmina does not read what the check runs, so a check that passed says nothing of another command, of a
// longer one that starts with its words, or of anything else a sentence or a criterion asks.
func Overlay(marks []Mark, criteria []string, c *Check, result bool) []Mark {
	all := make([]Mark, 0, len(marks)+len(criteria))
	taken := make([]bool, len(criteria))

	for _, m := range marks {
		if m.Kind == KindCriterion {
			m = rebind(m, criteria, taken)
		}

		all = append(all, m)
	}

	if result {
		for i, cr := range criteria {
			if !taken[i] {
				all = append(all, Mark{Kind: KindCriterion, Fact: cr, N: i + 1, State: NotAddressed,
					How: "set after the result was saved: the result was not marked against it"})
			}
		}
	}

	out := make([]Mark, 0, len(all)+1)

	for _, m := range all {
		switch {
		case c == nil:
		case m.Kind == KindTests && m.State == Claimed && c.Passed && !m.Exact:
			m.How = "the worker's word: marked before zmina kept a sentence's exact text, so no check backs it"
		case m.Kind == KindTests && m.State == Claimed && c.Passed && certifies(m.Fact, c.Run):
			m.State, m.How = Checked, fmt.Sprintf("it names the done check's command, which exited 0 at %s", short(c.Commit))
		case m.Kind == KindTests && m.State == Claimed && c.Passed:
			m.How = fmt.Sprintf("the worker's word: the done check (%s) passed, but this does not name its command alone, and "+
				"zmina does not read what it runs", clip(c.Run, 60))
		case m.Kind == KindTests && m.State == Claimed && c.Nothing:
			m.How = "the done check found nothing to check: the worker's word"
		case m.Kind == KindCriterion && m.State != Claimed && m.State != NotAddressed:
		case m.Kind == KindCriterion && c.Passed && m.N >= 1 && certifies(criteria[m.N-1], c.Run):
			m.State, m.How = MetByCheck, fmt.Sprintf("it names the done check's command, which exited 0 at %s", short(c.Commit))
		}

		out = append(out, m)
	}

	if c != nil && c.Passed {
		out = append(out, Mark{Kind: KindCheck, Fact: clip(c.Run, factMax), State: Checked,
			How: fmt.Sprintf("zmina ran it on the close: exit 0 at %s; it says that command exited 0, not what it covers", short(c.Commit))})
	}

	return out
}

// rebind lays a criterion's mark on the criterion with the words it was marked against, the first not taken yet: its number is
// where it is now. One whose words are no longer the task's is stale, and is no use as a criterion's mark.
func rebind(m Mark, criteria []string, taken []bool) Mark {
	for i, c := range criteria {
		if !taken[i] && c == m.Fact {
			taken[i], m.N = true, i+1

			return m
		}
	}

	m.N, m.State, m.How = 0, Stale, "no longer a criterion of the task: its criteria were changed after the record was saved"

	return m
}

// certifies says text says that the check's command passed and nothing more: the command whole (alone or in backticks), then a
// word of passing, then at most a full stop ("make test passes", "`go test ./...` passed", "true exits 0"). Not a longer
// command that starts with its words ("make test-fast passed" under make test), not a sentence or criterion that asks more
// ("make test and golangci-lint run are clean", "make test passes and the audit approved"). The command is its exact text
// (command): whitespace between its arguments or inside its quotes is part of it (test "a  b" = "a  b" is not test "a b" =
// "a  b"), and so is a Unicode space at an end, a byte of a word to the shell (test "a<NBSP>" = a<NBSP> is not
// test "a<NBSP>" = a). A text that spaces it otherwise is not certified, even where the shell would run the same.
func certifies(text, run string) bool {
	run = command(run)
	if len(run) < 4 {
		return false
	}

	text = strings.TrimSuffix(strings.TrimSpace(text), ".")

	for _, q := range []string{"", "`"} {
		if rest, ok := strings.CutPrefix(text, q+run+q+" "); ok && passWords[strings.ToLower(rest)] {
			return true
		}
	}

	return false
}

// command is the done check's command as /bin/sh -c reads it, cut only of blanks no word can hold. Those before it always go:
// nothing before them quotes or escapes them. Those after it go only when nothing could make them part of its last word: not
// after a backslash (test "a " = a\<SP> is not test "a " = a\), and not in a command with a here-document (<<), whose body may
// run to its end; there they stay, and a sentence, trimmed at its ends, does not name the command. Any other byte, a carriage
// return or a Unicode space among them, is part of a word and stays.
func command(run string) string {
	run = strings.TrimLeft(run, shellBlanks)

	cut := strings.TrimRight(run, shellBlanks)
	if strings.HasSuffix(cut, `\`) || strings.Contains(run, "<<") {
		return run
	}

	return cut
}

// shellBlanks are what /bin/sh -c can skip at a command's ends: a blank or a newline.
const shellBlanks = " \t\n"

// passWords are the words after a command that say it passed, and nothing else.
var passWords = map[string]bool{
	"pass": true, "passes": true, "passed": true, "succeeds": true, "succeeded": true, "is clean": true, "is green": true,
	"exits 0": true, "exited 0": true, "exits with 0": true, "exited with 0": true, "returns 0": true,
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

	for _, state := range []string{Refuted, NotAddressed, Claimed, Stale, MetByCheck, Checked} {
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
