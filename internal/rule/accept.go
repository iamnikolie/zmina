package rule

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

// AcceptVersion is the version of the accept rule; a verdict keeps it, so a changed rule is told from the old one.
const AcceptVersion = 1

// AcceptFacts is what the accept rule (reviewed work into local main) is given. The caller gathers each from the ask,
// the task, its reviews, its check, the ledger, a temporary merge with main and its diff; a fact it could not gather
// stays at its zero value, which never holds.
type AcceptFacts struct {
	// Decide and Security are the role's own marks on the ask (--decide, --security): such an ask is always the owner's.
	Decide   bool
	Security bool

	// Status is the task's state ("done" is the only one that passes); Author the seat that did the work.
	Status string
	Author string
	// Worktree is whether the task has a worktree, Head the commit it stands at now.
	Worktree bool
	Head     string

	// Review is the task's last review; nil when it has none.
	Review *AcceptReview
	// MaxRounds is the crew file's auto_review rounds: the most reviews one task gets. 0 (auto_review off) bounds
	// nothing, and so does not pass.
	MaxRounds int

	// Criteria is whether the task has criteria, CriteriaBy who set them; Check whether it has a check of its own
	// (rather than the crew file's done_check), CheckBy who set it.
	Criteria   bool
	CriteriaBy string
	Check      bool
	CheckBy    string
	// CheckRun is the last run of the check that closed the task as done; nil when none ran.
	CheckRun *CheckRun

	// OpenDecided is how many items the author decided on the task that are still open in the owner's list.
	OpenDecided int

	// MergeClean is whether merging the head into main on a temporary branch had no conflict; Verify the run of the
	// loop's gate (make verify) on that merge, nil when it did not run.
	MergeClean bool
	Verify     *CheckRun

	// Diff is every file the merge would change against main.
	Diff []Change
}

// AcceptReview is the facts of the task's last review.
type AcceptReview struct {
	// Reviewer is the seat that reviewed.
	Reviewer string
	// Passes is whether the review lets the head through (accepted, or a reject whose verify held back every finding).
	Passes bool
	// Head is the commit the review was of; Round its number.
	Head  string
	Round int
}

// CheckRun is one run of a check: the commit it ran at and whether it passed.
type CheckRun struct {
	Head string
	Pass bool
}

// Change is one file a diff changes: its path (and its old path on a rename), the text of every line added or removed
// (without the leading + or -), and, for a Markdown file, the heading of every section a changed line falls under, each
// heading's text without its #s, outer ones included. A changed Markdown file with no headings given is one whose
// sections are not known.
type Change struct {
	Path     string
	OldPath  string
	Lines    []string
	Headings []string
}

// Accept decides whether reviewed work may go into local main without the owner. Yes only when every fact holds:
// the ask is not marked --decide or --security; the task is done with a worktree; its last review passed exactly the
// current head, by a seat other than the author's (nor a copy of it), within auto_review's rounds; neither its criteria
// nor its own check were set by the author; the check passed at that head; the author has no decided item open on it;
// the temporary merge with main is clean and verify passed on it; and the diff touches no stored format and nothing of
// the rules.
func Accept(f AcceptFacts) Verdict {
	author := seat(f.Author)

	facts := []Fact{
		{
			Name: "ask marks", Want: "neither --decide nor --security", Got: askMarks(f.Decide, f.Security),
			Held: !f.Decide && !f.Security,
		},
		{Name: "task state", Want: "done", Got: orNone(f.Status), Held: f.Status == "done"},
		{
			Name: "worktree", Want: "a worktree with a head", Got: worktreeGot(f.Worktree, f.Head),
			Held: f.Worktree && f.Head != "",
		},
	}

	facts = append(facts, reviewFacts(f, author)...)
	facts = append(facts,
		setBy("criteria", f.Criteria, f.CriteriaBy, author),
		setBy("check", f.Check, f.CheckBy, author),
		runAtHead("check", f.CheckRun, f.Head),
		Fact{
			Name: "open decided", Want: "none of the author's on the task", Got: fmt.Sprint(f.OpenDecided),
			Held: f.OpenDecided == 0,
		},
		Fact{Name: "merge with main", Want: "clean", Got: cleanGot(f.MergeClean), Held: f.MergeClean},
		runAt("verify", f.Verify),
	)
	facts = append(facts, diffFacts(f.Diff)...)

	return verdict(KindAccept, AcceptVersion, facts)
}

func reviewFacts(f AcceptFacts, author string) []Fact {
	r := f.Review
	if r == nil {
		return []Fact{
			{Name: "review", Want: "accepted the head", Got: "none", Held: false},
			{Name: "reviewer", Want: "not the author's seat", Got: "none", Held: false},
			{Name: "review rounds", Want: roundsWant(f.MaxRounds), Got: "none", Held: false},
		}
	}

	accepted := Fact{Name: "review", Want: "accepted the head " + orNone(short(f.Head))}

	switch {
	case !r.Passes:
		accepted.Got = "not accepted"
	case r.Head == "":
		accepted.Got = "accepted, head unknown"
	default:
		accepted.Got = "accepted " + short(r.Head)
		accepted.Held = f.Head != "" && r.Head == f.Head
	}

	rv := seat(r.Reviewer)
	reviewer := Fact{
		Name: "reviewer", Want: "not the author's seat (" + orNone(author) + ")", Got: orNone(r.Reviewer),
		Held: rv != "" && author != "" && rv != author,
	}

	rounds := Fact{
		Name: "review rounds", Want: roundsWant(f.MaxRounds), Got: fmt.Sprint(r.Round),
		Held: f.MaxRounds > 0 && r.Round >= 1 && r.Round <= f.MaxRounds,
	}

	return []Fact{accepted, reviewer, rounds}
}

func roundsWant(n int) string {
	if n <= 0 {
		return "within auto_review (off)"
	}

	return fmt.Sprintf("1 to %d (auto_review)", n)
}

// setBy is the fact that the author did not set the task's criteria or check. None set holds; set by nobody known does
// not, nor by the author or a copy of it.
func setBy(what string, set bool, by, author string) Fact {
	f := Fact{Name: what + " set by", Want: "not the author"}

	switch {
	case !set:
		f.Got = "none set"
		f.Held = true
	case strings.TrimSpace(by) == "":
		f.Got = "unknown"
	default:
		f.Got = by
		f.Held = author != "" && seat(by) != author
	}

	return f
}

func runAtHead(what string, r *CheckRun, head string) Fact {
	f := Fact{Name: what, Want: "passed at the head " + orNone(short(head))}

	switch {
	case r == nil:
		f.Got = "did not run"
	case !r.Pass:
		f.Got = "failed at " + orNone(short(r.Head))
	default:
		f.Got = "passed at " + orNone(short(r.Head))
		f.Held = head != "" && r.Head == head
	}

	return f
}

func runAt(what string, r *CheckRun) Fact {
	f := Fact{Name: what, Want: "passed on the merge"}

	switch {
	case r == nil:
		f.Got = "did not run"
	case !r.Pass:
		f.Got = "failed"
	default:
		f.Got = "passed"
		f.Held = true
	}

	return f
}

// diffFacts is the two facts on what the diff touches: no stored format and nothing of the rules.
func diffFacts(diff []Change) []Fact {
	stored := Fact{Name: "stored format", Want: "untouched", Got: "untouched", Held: true}
	rules := Fact{Name: "rules", Want: "untouched", Got: "untouched", Held: true}

	if len(diff) == 0 {
		stored.Got, stored.Held = "no diff", false
		rules.Got, rules.Held = "no diff", false

		return []Fact{stored, rules}
	}

	var sHits, rHits []string

	for _, c := range diff {
		if why := storedFormat(c); why != "" {
			sHits = append(sHits, why)
		}

		if why := rulesPart(c); why != "" {
			rHits = append(rHits, why)
		}
	}

	if len(sHits) > 0 {
		stored.Got, stored.Held = hits(sHits), false
	}

	if len(rHits) > 0 {
		rules.Got, rules.Held = hits(rHits), false
	}

	return []Fact{stored, rules}
}

// storePackages are the packages whose types are written to files the live crews keep: tasks, asks, the crew file and
// state.json.
var storePackages = []string{"internal/task/", "internal/asks/", "internal/crew/", "internal/shift/"}

// tagged is a struct tag that names a stored key; field a line that declares an exported struct field (which encoding/json
// stores under its own name when it has no tag).
var (
	tagged = regexp.MustCompile("(json|yaml):\"")
	field  = regexp.MustCompile(`^\s*[A-Z][A-Za-z0-9_]*(\s*,\s*[A-Z][A-Za-z0-9_]*)*\s+[\[\]*A-Za-z0-9_.]+(\s*//.*)?$`)
)

// storedFormat says why a change touches a stored format, or "" when it does not: a golden file, a line naming
// stateVersion, or in a store package's code a struct tag or an exported field declared.
func storedFormat(c Change) string {
	for _, p := range paths(c) {
		if strings.HasSuffix(p, ".golden") {
			return p + " (golden file)"
		}
	}

	for _, p := range paths(c) {
		if !goCode(p) {
			continue
		}

		for _, l := range c.Lines {
			if strings.Contains(l, "stateVersion") {
				return p + " (stateVersion)"
			}
		}

		if !inStorePackage(p) {
			continue
		}

		for _, l := range c.Lines {
			if tagged.MatchString(l) || field.MatchString(l) {
				return p + " (stored field)"
			}
		}
	}

	return ""
}

// rulesKey is a crew file's rules: key in YAML, rulesTag the key named in Go.
var (
	rulesKey = regexp.MustCompile(`^\s*rules\s*:`)
	rulesTag = regexp.MustCompile(`(yaml|json):"rules[",]|"rules"`)
)

// skillFile is the agent reference whose Rules section describes the rules.
const skillFile = "cmd/skill.md"

// rulesPart says why a change touches the rules, or "" when it does not: the rules engine itself, the criteria store and
// its checker, the rules: key in a YAML file or in Go code, or the Rules section of the agent reference (any change to it
// when its sections are not known).
func rulesPart(c Change) string {
	for _, p := range paths(c) {
		switch {
		case strings.HasPrefix(p, "internal/rule/"):
			return p + " (rules engine)"
		case strings.HasPrefix(p, "internal/criteria/") || (strings.HasPrefix(p, "cmd/criteria") && strings.HasSuffix(p, ".go")):
			// The owner's criteria, the checker that holds drafts to them and the flow that accepts by them (cmd/criteria*.go)
			// decide as the rules do.
			return p + " (criteria and checker)"
		case p == skillFile:
			if len(c.Headings) == 0 {
				return p + " (sections unknown)"
			}

			for _, h := range c.Headings {
				if rulesHeading(h) {
					return p + " (Rules section)"
				}
			}
		case strings.HasSuffix(p, ".yaml") || strings.HasSuffix(p, ".yml"):
			for _, l := range c.Lines {
				if rulesKey.MatchString(l) {
					return p + " (rules: key)"
				}
			}
		case goCode(p):
			for _, l := range c.Lines {
				if rulesTag.MatchString(l) {
					return p + " (rules: key)"
				}
			}
		}
	}

	return ""
}

// rulesHeading is a heading of the Rules section: its text, without #s, starts with the word Rules.
func rulesHeading(h string) bool {
	h = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(h), "#"))
	rest, ok := strings.CutPrefix(h, "Rules")

	return ok && (rest == "" || !isLetter(rest[0]))
}

func isLetter(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// paths is the change's path and its old one on a rename, cleaned.
func paths(c Change) []string {
	var out []string

	for _, p := range []string{c.Path, c.OldPath} {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, path.Clean(strings.TrimPrefix(p, "./")))
		}
	}

	return out
}

// goCode is a Go file that is not a test.
func goCode(p string) bool {
	return strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go")
}

func inStorePackage(p string) bool {
	for _, s := range storePackages {
		if strings.HasPrefix(p, s) {
			return true
		}
	}

	return false
}

// hits is the first few reasons, and how many more.
func hits(h []string) string {
	const shown = 3
	if len(h) <= shown {
		return strings.Join(h, "; ")
	}

	return strings.Join(h[:shown], "; ") + fmt.Sprintf("; %d more", len(h)-shown)
}

func askMarks(decide, security bool) string {
	switch {
	case decide && security:
		return "--decide, --security"
	case decide:
		return "--decide"
	case security:
		return "--security"
	}

	return "none"
}

func worktreeGot(has bool, head string) string {
	switch {
	case !has:
		return "none"
	case head == "":
		return "head unknown"
	}

	return "at " + short(head)
}

func cleanGot(clean bool) string {
	if clean {
		return "clean"
	}

	return "conflict or not tried"
}

func orNone(s string) string {
	if strings.TrimSpace(s) == "" {
		return "none"
	}

	return s
}

// short is a commit as twelve characters.
func short(sha string) string {
	const n = 12
	if len(sha) > n {
		return sha[:n]
	}

	return sha
}
