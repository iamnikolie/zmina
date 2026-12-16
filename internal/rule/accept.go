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

	// Status is the task's state ("done" is the only one that passes); Author the seat the task is given to, Closer the seat
	// that closed it as done when that is another one (its lead), "" for the owner or zmina. Both are the author's side: no
	// review of theirs counts.
	Status string
	Author string
	Closer string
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

	// MergeClean is whether merging the head into main on a temporary branch had no conflict; Verify the run of the crew's
	// own done_check on that merge (where the crew runs its checks: the server's, never a make verify of the crew's machine),
	// nil when it did not run; VerifyBy that check's command line, "" when the crew has none (the fact then fails).
	MergeClean bool
	Verify     *CheckRun
	VerifyBy   string
	// MergeEmpty is whether the merge brought nothing: the head is in the base already (a pass after the merge, on a base read
	// then). The merge fact then fails: an empty diff says nothing of the work.
	MergeEmpty bool

	// Diff is every file the merge would change against main.
	Diff []Change

	// Unreadable names each task or ask file of the ledger that did not load: a later review, the task's own or a decided item
	// of the author may be one of them.
	Unreadable []string
}

// AcceptReview is the facts of the task's last review.
type AcceptReview struct {
	// Reviewer is the seat that closed the review with its verdict, Assignee the seat the review was given to; Bound whether
	// that close was tied to the review's hand-out (a session that showed who it was), not taken on a role's name alone.
	// A verdict counts only when the review's own seat gave it, bound.
	Reviewer string
	Assignee string
	Bound    bool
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
// every task and ask file of the ledger read; the ask is not marked --decide or --security; the task is done with a worktree; its last review passed exactly the
// current head, by a seat other than the author's (nor a copy of it), within auto_review's rounds; neither its criteria
// nor its own check were set by the author; the check passed at that head; the author has no decided item open on it;
// the temporary merge with main is clean and verify passed on it; and the diff touches no stored format and nothing of
// the rules.
func Accept(f AcceptFacts) Verdict {
	author := seat(f.Author)
	if c := seat(f.Closer); c != "" && c != author {
		author += ", " + c
	}

	facts := []Fact{
		ledgerFact(f.Unreadable),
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
		Fact{Name: "merge with main", Want: "clean", Got: mergeGot(f.MergeClean, f.MergeEmpty),
			Held: f.MergeClean && !f.MergeEmpty},
		verifyFact(f.Verify, f.VerifyBy),
	)
	facts = append(facts, diffFacts(f.Diff)...)

	return verdict(KindAccept, AcceptVersion, facts)
}

// ledgerFact is the fact that the ledger read whole: a task or ask file that did not load may be the task, a review of it, a
// decided item of its author or, for a batch, a member.
func ledgerFact(unreadable []string) Fact {
	f := Fact{Name: "ledger", Want: "every task and ask file read", Got: "all read", Held: len(unreadable) == 0}
	if !f.Held {
		f.Got = "not read: " + hits(unreadable)
	}

	return f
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

	reviewer := reviewerFact(r, author)

	rounds := Fact{
		Name: "review rounds", Want: roundsWant(f.MaxRounds), Got: fmt.Sprint(r.Round),
		Held: f.MaxRounds > 0 && r.Round >= 1 && r.Round <= f.MaxRounds,
	}

	return []Fact{accepted, reviewer, rounds}
}

// reviewerFact is the fact that the review's verdict came from its own seat, bound to its hand-out, and from none of the author's
// seats (author: the seats, comma-separated).
func reviewerFact(r *AcceptReview, author string) Fact {
	f := Fact{Name: "reviewer", Want: "the review's own seat, not the author's (" + orNone(author) + ")", Got: orNone(r.Reviewer)}
	rv := seat(r.Reviewer)

	switch {
	case rv == "" || author == "":
	case isSeatOf(rv, author):
	case seat(r.Assignee) != rv:
		f.Got = r.Reviewer + ", the review is " + orNone(r.Assignee) + "'s"
	case !r.Bound:
		f.Got = r.Reviewer + ", closed on its name alone"
	default:
		f.Held = true
	}

	return f
}

// isSeatOf reports whether s is one of seats, comma-separated.
func isSeatOf(s, seats string) bool {
	for _, x := range strings.Split(seats, ",") {
		if strings.TrimSpace(x) == s {
			return true
		}
	}

	return false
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
		f.Held = author != "" && !isSeatOf(seat(by), author)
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

// verifyFact is the fact that the crew's own done_check (by: its command line) passed on the merge with main. A crew with no
// done_check has no check of its own a rule may trust, and the fact fails: no make verify stands in for it.
func verifyFact(r *CheckRun, by string) Fact {
	f := Fact{Name: "verify", Want: "the crew's done_check passed on the merge"}

	switch {
	case by == "":
		f.Got = "no done_check in the crew file"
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
	stored := Fact{Name: FactStoredFormat, Want: "untouched", Got: "untouched", Held: true}
	rules := Fact{Name: FactRules, Want: "untouched", Got: "untouched", Held: true}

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

// skillFile is the agent reference whose Rules section describes the rules, as one file (before it was split); isSkillFile is it
// any way: that file, or one of its sections, each starting with its section's heading, where they lie now
// (internal/reference/skill/skill_<order>_<topic>.md) or lay before (cmd/skill_<order>_<topic>.md).
const skillFile = "cmd/skill.md"

func isSkillFile(p string) bool {
	if p == skillFile {
		return true
	}

	for _, dir := range []string{"internal/reference/skill/skill_", "cmd/skill_"} {
		if name, ok := strings.CutPrefix(p, dir); ok {
			return !strings.Contains(name, "/") && strings.HasSuffix(name, ".md")
		}
	}

	return false
}

// protected is every path of the rules engine and of what it stands on, each with why: a change to one is always the owner's,
// whatever else the diff holds. A path ending in / is a directory and all under it; one ending in * every file whose path
// starts with what comes before it; any other is that file. The list is here, in the engine's own package, so a change to it is
// one too.
var protected = []struct{ path, why string }{
	{"internal/rule/", "rules engine"},
	{"internal/cli/ruling/rules_*", "rules engine: modes, facts, takes, journal"},
	{"internal/cli/ruling/criteria*", "criteria and checker"},
	{"internal/cli/ruling/area.go", "rules engine: registration and passes"},
	{"internal/cli/shifting/priority.go", "priority inputs from other crews"},
	{"internal/cli/running/action.go", "crew push in-flight window"},
	{"internal/cli/tasking/loop.go", "merge loop result shown on a task"},
	{"internal/cli/rules.go", "rules engine: the env its facts are gathered with, priority"},
	{"internal/crew/rules.go", "rules: key and who wrote it"},
	{"internal/crew/history.go", "crew history: who wrote each version"},
	{"internal/crew/rank.go", "rank: key, owner-only keys"},
	{"internal/asks/rule.go", "verdict on the ask"},
	{"internal/cli/actor.go", "the owner's hand: who acts"},
	{"internal/cli/crewing/crew_history.go", "crew history restore"},
	{"internal/cli/crew_history.go", "crew history: a version not kept, a file noticed"},
	{"internal/cli/asking/todo_action.go", "crew push checks"},
	{"internal/cli/ops/crewpush/", "crew file transfers and owner approval"},
	{"internal/cli/ops/verdict/", "rule environment and answers"},
	{"internal/cli/actions.go", "crew push checks"},
	// Where the engine hooks into answers and the ledger: a redo's demotion and a verdict compared with the answer, an ask closed
	// by the rule and the views that hide its verdict, who closed a task and whether that close was bound to its hand-out.
	{"internal/cli/asking/todo.go", "answers: a redo's demotion, a verdict compared"},
	{"internal/cli/ask_store.go", "asks: store used by rules and answers"},
	{"internal/cli/answers.go", "answers: what a plugin's voice says of them"},
	{"internal/cli/asking/todo_lead.go", "a lead's answers: a verdict compared"},
	{"internal/asks/", "asks: closed by the rule, a verdict hidden"},
	{"internal/ledger/", "ledger: who closed a task, bound or not"},
	// What writes the facts a batch is read by (its landings and the review bound to its branch), and where a crew file comes in
	// from another node or a role's command, with who wrote it.
	{"internal/cli/tasking/task_land.go", "batch facts: a landing"},
	{"internal/cli/tasking/review_branch.go", "batch facts: a review bound to a branch"},
	{"internal/taskproof/binding.go", "a review of a branch: what its close compares"},
	{"internal/worktree/land.go", "batch facts: a landing"},
	{"internal/cli/crewing/crew_pull.go", "crew file in from a node: rules carried"},
	{"internal/cli/crewing/crew_push.go", "crew file in from a node: a push put"},
	{"internal/cli/crew_sync.go", "crew file in from a node: push key, pull base, refusal"},
	{"internal/crew/put.go", "crew file put, with who wrote it"},
	{"internal/crew/edit.go", "crew file edited by a command, with who"},
	// The owner's criteria, the checker that holds drafts to them and the flow that accepts by them decide as the rules do.
	{"internal/criteria/", "criteria and checker"},
	// The gate: the merge it builds and takes, and the check it runs on it.
	{"internal/loop/", "merge loop and its gate"},
	{"internal/cli/working/loop.go", "merge loop and its gate's check"},
	{"internal/cli/loop.go", "after-merge check display"},
	{"internal/loophost/", "merge loop's git, make and gate check on this machine"},
	{"internal/donecheck/", "the check the gate runs"},
	// What a check of this repository runs.
	{"Makefile", "verify definition"},
	{"tools/", "verify tools"},
	{".golangci.yml", "lint config"},
}

// protectedWhy says why p is a protected path, "" when it is none.
func protectedWhy(p string) string {
	for _, x := range protected {
		var hit bool

		switch {
		case strings.HasSuffix(x.path, "/"):
			hit = strings.HasPrefix(p, x.path)
		case strings.HasSuffix(x.path, "*"):
			hit = strings.HasPrefix(p, strings.TrimSuffix(x.path, "*"))
		default:
			hit = p == x.path
		}

		if hit {
			return x.why
		}
	}

	return ""
}

// rulesPart says why a change touches the rules, or "" when it does not: a protected path (the rules engine and what it stands
// on), the rules: key in a YAML file or in Go code, or the Rules section of the agent reference (any change to it when its
// sections are not known).
func rulesPart(c Change) string {
	for _, p := range paths(c) {
		if why := protectedWhy(p); why != "" {
			return p + " (" + why + ")"
		}

		switch {
		case isSkillFile(p):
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

func mergeGot(clean, empty bool) string {
	switch {
	case clean && empty:
		return nothingToMerge
	case clean:
		return "clean"
	}

	return "conflict or not tried"
}

// FactStoredFormat and FactRules are the names of the diff's two facts, the ones accept never says yes on: a change to a stored
// format or to the rules themselves is always the owner's (by design, as the shadow report counts it).
const (
	FactStoredFormat = "stored format"
	FactRules        = "rules"
)

// nothingToMerge is the merge fact's got when the head is in the base already: the diff is empty and says nothing of the work.
const nothingToMerge = "nothing to merge: the head is in the base already"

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
