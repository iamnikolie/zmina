package lesson

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// The triage turns new lessons into edits of the crew's instruction files and offers them as ONE draft merge
// request on the crew's agentic-os. The sorting seat only reads and returns a plan (a JSON object); zmina applies the
// plan itself, one commit per lesson, after its own checks, on a branch cut from origin/<branch>, and pushes that
// one branch. Nothing here merges, approves or closes an MR. A crew with lessons.merge: auto (Config.Auto) has zmina
// land the lessons that need nothing of the owner — checked, widening nothing, named by no question — itself: their
// commits go first, and PushAuto pushes them onto <branch> as a fast-forward; the rest go to the draft MR as without.

const (
	// maxChanged is the most lines one lesson's edit may change; a bigger one goes to the owner as a question.
	maxChanged = 40
	// BranchPrefix names every branch the triage pushes, and the only refs it ever pushes.
	BranchPrefix = "lessons/"
)

// Verdicts the seat gives a lesson.
const (
	VerdictEvery    = "every"    // a rule for every seat: the repository's CLAUDE.md or AGENTS.md
	VerdictRole     = "role"     // one role's: its AGENT.md
	VerdictSkill    = "skill"    // a skill's SKILL.md
	VerdictWritten  = "written"  // already in a file
	VerdictStale    = "stale"    // a one-off, or no longer true
	VerdictDrop     = "drop"     // not a rule for the files (a model, a budget, a permission, a secret)
	VerdictConflict = "conflict" // against an instruction or a decision: a question for the owner, never applied
)

// Item is the seat's verdict on one lesson, with the edit for every, role and skill.
type Item struct {
	ID       string `json:"id"`
	Verdict  string `json:"verdict"`
	File     string `json:"file,omitempty"`
	Old      string `json:"old,omitempty"`
	New      string `json:"new,omitempty"`
	Reason   string `json:"reason"`
	Question string `json:"question,omitempty"`
	// Same names the rule on probation (Config.Probation) this lesson says again: the mistake came back after zmina
	// merged the rule, so it did not hold.
	Same string `json:"same,omitempty"`
	// TriggerYes and TriggerNo are, for an edit of a SKILL.md's frontmatter, a plain phrase the skill is for and a close
	// one it is not for: its trigger test.
	TriggerYes string `json:"trigger_yes,omitempty"`
	TriggerNo  string `json:"trigger_no,omitempty"`
}

// Plan is the seat's answer.
type Plan struct {
	Items     []Item   `json:"lessons"`
	Questions []string `json:"questions,omitempty"`
}

// PlanSchema is the JSON schema the seat's answer must follow.
const PlanSchema = `{"type":"object","properties":{"lessons":{"type":"array","items":{"type":"object","properties":{` +
	`"id":{"type":"string"},"verdict":{"type":"string","enum":["every","role","skill","written","stale","drop","conflict"]},` +
	`"file":{"type":"string"},"old":{"type":"string"},"new":{"type":"string"},"reason":{"type":"string"},` +
	`"question":{"type":"string"},"same":{"type":"string"},"trigger_yes":{"type":"string"},"trigger_no":{"type":"string"}},"required":["id","verdict","reason"]}},"questions":{"type":"array","items":{"type":"string"}}},` +
	`"required":["lessons"]}`

// CheckSchema is the JSON schema of the checker's answer.
const CheckSchema = `{"type":"object","properties":{"checks":{"type":"array","items":{"type":"object","properties":{` +
	`"id":{"type":"string"},"ok":{"type":"boolean"},"problem":{"type":"string","enum":["","duplicate","conflict",` +
	`"wrong-file","unclear"]},"widens":{"type":"boolean"},"reason":{"type":"string"}},"required":["id","ok","widens","reason"]}}},` +
	`"required":["checks"]}`

// Check is the checker's word on one proposed edit.
type Check struct {
	ID      string `json:"id"`
	OK      bool   `json:"ok"`
	Problem string `json:"problem,omitempty"`
	// Widens: the edit grants or widens what a role may do, rather than restricting or clarifying it. Never landed
	// by zmina itself; an answer without it counts as widening.
	Widens *bool  `json:"widens,omitempty"`
	Reason string `json:"reason"`
}

// Seat runs a read-only seat in dir with the prompt, its answer held to the schema, stopped at the budget, and
// returns its raw JSON answer (claude -p --output-format json).
type Seat func(ctx context.Context, dir, prompt, schema string, budget float64) ([]byte, error)

// SeatTimeout is how long one call of the Claude seat may take; a variable so tests can shorten it. The run's budget
// bounds what a seat may spend, not how long it may sit without an answer.
var SeatTimeout = 20 * time.Minute

// ClaudeSeat is the seat on Claude Code: a headless run that may only read (Read, Grep, Glob), with no MCP servers,
// stopped at the budget by the CLI itself, its answer held to the schema.
func ClaudeSeat(model string) Seat { return ClaudeSeatIn("", model) }

// ClaudeSeatIn is ClaudeSeat under the crew's namespace: the seat runs with that CLAUDE_CONFIG_DIR, so it is logged in
// as the crew's roles are. The daily run is started by the ticker, whose environment names no namespace: without it
// the seat reads the default one's login, which a crew that lives in another namespace never refreshes.
func ClaudeSeatIn(namespace, model string) Seat { return ClaudeSeatWithin(namespace, model, 0) }

// ClaudeSeatWithin is ClaudeSeatIn with a deadline of its own for a call, SeatTimeout when it is 0: a seat that reads
// a hundred files takes longer than one that reads a page of events.
func ClaudeSeatWithin(namespace, model string, within time.Duration) Seat {
	if within <= 0 {
		within = SeatTimeout
	}

	return func(parent context.Context, dir, prompt, schema string, budget float64) ([]byte, error) {
		ctx, cancel := context.WithTimeout(parent, within)
		defer cancel()

		cmd := exec.CommandContext(ctx, "claude", SeatArgs(model, schema, budget)...)
		cmd.Dir = dir
		if namespace != "" {
			cmd.Env = append(os.Environ(), "CLAUDE_CONFIG_DIR="+namespace)
		}

		cmd.Stdin = strings.NewReader(prompt)
		cmd.WaitDelay = gitWaitDelay

		// The budget stops a run that spends; a call that hangs spends nothing and is stopped by the deadline, with
		// what it started (as a git call is), when no terminal drives the run.
		if !terminalDriven() {
			ownGroup(cmd)
		}

		var stderr bytes.Buffer

		cmd.Stderr = &stderr

		out, err := cmd.Output()
		switch {
		case err != nil && parent.Err() != nil:
			return nil, fmt.Errorf("claude: stopped: %w", parent.Err())
		case err != nil && ctx.Err() != nil:
			return nil, fmt.Errorf("claude: no answer in %s", SeatTimeout)
		}

		if err != nil && len(out) == 0 {
			return nil, fmt.Errorf("claude: %w: %s", err, strings.TrimSpace(lastLine(stderr.String())))
		}

		return out, nil
	}
}

// SeatArgs is the seat's claude command line. --restricted reads no user, project or local settings file (no hooks,
// no bypass mode, no plugins of the user's) and confines the file tools to the working directory; --tools leaves
// exactly Read, Grep and Glob (and the structured answer); dontAsk refuses anything else instead of asking; no MCP
// server, no session written. Checked on claude 2.1.319: the seat sees Glob, Grep, Read and StructuredOutput.
func SeatArgs(model, schema string, budget float64) []string {
	return []string{"-p", "--model", model, "--max-budget-usd", fmt.Sprintf("%.2f", budget),
		"--output-format", "json", "--json-schema", schema,
		"--restricted", "--tools", "Read,Grep,Glob", "--permission-mode", "dontAsk",
		"--strict-mcp-config", "--no-session-persistence"}
}

// Answer is the part of claude -p's JSON result the triage reads.
type Answer struct {
	IsError bool            `json:"is_error"`
	Subtype string          `json:"subtype"`
	Cost    float64         `json:"total_cost_usd"`
	Plan    json.RawMessage `json:"structured_output"`
	Result  string          `json:"result"`
}

// Config is one run.
type Config struct {
	// Repo is the agentic-os checkout, Branch the target branch, Agents the crew's agents dir (inside Repo).
	Repo, Branch, Agents string
	// Roles are the crew's role names (their AGENT.md files are the role verdict's targets); Targets the file, relative
	// to Repo, of each role that has no AGENT.md (a crew-file target, else the repository's AGENTS.md or CLAUDE.md).
	Roles   []string
	Targets map[string]string
	// Work is a directory of zmina's own for the run's worktree.
	Work string
	// Deny are the crew's own words no edit may carry.
	Deny []string
	// Remote is the remote to fetch from and push to (default origin).
	Remote string
	// Budget is what the run may cost in all: the sorting seat gets 60% of it, the checker the rest.
	Budget float64
	Now    time.Time
	// Onto is the lessons MR still open: the run adds its commits to that MR's branch instead of opening another, so new
	// lessons do not wait for it to close. Nil: a new branch from the target.
	Onto *Open
	// Auto has the run land the lessons that need nothing of the owner onto Branch itself (lessons.merge: auto).
	Auto bool
	// Landed are the lessons zmina landed itself before (Lesson.Commit set): a commit on the branch that reverts one is
	// noticed. Reverted are the rules the owner took back: the seats are told them, and the same rule filed again is
	// dropped before they run.
	Landed, Reverted []Lesson
	// Probation are the lessons zmina landed that are still on trial, or failed it (Lesson.Relapsed): a lesson that
	// says one again is a relapse, and is never landed by zmina.
	Probation []Lesson
	// Trigger is the trigger test an edit that changes when a skill fires must pass before it lands; nil: none on this
	// node, and such an edit goes to the MR.
	Trigger TriggerTest
}

// Relapse is a lesson that says again a rule on probation: ID the new lesson, Of the rule zmina landed.
type Relapse struct {
	ID, Of string
}

// Applied is a lesson committed on the branch.
type Applied struct {
	ID, File, Commit string
}

// Result is what a run did.
type Result struct {
	Branch    string
	Base      string // the origin commit the branch was cut from
	From      string // the commit this run's commits follow: Base, or the open MR's tip it adds to
	Tip       string // the branch's last commit, when anything was committed
	Applied   []Applied
	Dropped   []Item // written, stale, drop
	Questions []string
	Cost      float64
	MRURL     string
	Pushed    bool
	// PushNote says why the push did not open a merge request by itself (a remote without push options).
	PushNote string
	// PushRefused: the push itself failed (the remote, or a pre-push hook, said no).
	PushRefused bool
	// Draft is whether GitLab holds the MR as a draft, read back after the push: "yes", "no", "" (not read: no
	// glab or gl profile for its host on this node). DraftVia names the client that read it.
	Draft, DraftVia string
	// Merged are the lessons that land on the target itself (Config.Auto), MergedTip their last commit; PushAuto pushes
	// them and sets AutoPushed. Without a new MR they are the first commits of Branch; with Onto, of a worktree of
	// their own from Base.
	Merged     []Applied
	MergedTip  string
	AutoPushed bool
	// LandBase is the target's tip as this run fetched it: what Merged follow and PushAuto fast-forwards from. Base is
	// the MR's, older while an MR from an earlier run is open.
	LandBase string
	// AutoRefused is why the push onto the target did not go, AutoRace when only because the target moved during the
	// run. The lessons went to the MR's commits instead, or, on a run added to an open MR, stay new (Kept).
	AutoRefused string
	AutoRace    bool
	Kept        []string
	// Reverted are lessons landed before that a commit on the target now reverts: the lesson and the revert's commit.
	Reverted []Applied
	// Relapses are the lessons the seat found saying again a rule on probation.
	Relapses []Relapse
	// Gated are the lessons that met the landing's terms but a gate held for the MR, a line each: the trigger test.
	Gated []string
}

// FindRepo is the git toplevel of the crew's agents dir: the crew's own agentic-os.
func FindRepo(agents string) (string, error) {
	if agents == "" {
		return "", errors.New("the crew names no agents dir")
	}

	top, err := Git(agents, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("the agents dir %s is not in a git repository: %w", agents, err)
	}

	return top, nil
}

// DefaultBranch is the remote's default branch (origin/HEAD), else main.
func DefaultBranch(repo, remote string) string {
	if ref, err := Git(repo, "symbolic-ref", "--short", "refs/remotes/"+remote+"/HEAD"); err == nil {
		return strings.TrimPrefix(ref, remote+"/")
	}

	return "main"
}

// Triage sorts the lessons with the seat and commits the plan on a new branch cut from <remote>/<branch>. It does
// not push: Push does, once the caller has recorded what it is about to push.
func Triage(ctx context.Context, cfg Config, lessons []Lesson, seat Seat) (Result, error) {
	if cfg.Remote == "" {
		cfg.Remote = "origin"
	}

	res := Result{Branch: BranchPrefix + cfg.Now.Format("2006-01-02")}

	if _, err := GitContext(ctx, cfg.Repo, "fetch", "-q", cfg.Remote, cfg.Branch); err != nil {
		return res, err
	}

	base, err := GitContext(ctx, cfg.Repo, "rev-parse", cfg.Remote+"/"+cfg.Branch)
	if err != nil {
		return res, err
	}

	res.Base, res.From, res.LandBase = base, base, base
	newBranch := "-b"

	// A revert on the target of a lesson landed before takes its rule out of the files for good: noticed here, and
	// the same rule waiting again is dropped before any seat reads it.
	res.Reverted = Reverts(ctx, cfg.Repo, cfg.Remote+"/"+cfg.Branch, cfg.Landed)
	cfg.Reverted = slices.Clone(cfg.Reverted)

	for _, r := range res.Reverted {
		for _, l := range cfg.Landed {
			if l.ID == r.ID {
				cfg.Reverted = append(cfg.Reverted, l)
			}
		}
	}

	var keep []Lesson

	for _, l := range lessons {
		if r, ok := RevertedRule(markReverted(cfg.Reverted), l.Rule); ok {
			res.Dropped = append(res.Dropped, Item{ID: l.ID, Verdict: VerdictDrop, Reason: "the owner reverted this rule (" + r.ID + ")"})

			continue
		}

		keep = append(keep, l)
	}

	if lessons = keep; len(lessons) == 0 {
		return res, nil
	}

	if cfg.Onto != nil {
		// Added to the open MR: its branch as the remote has it now (the owner may have pushed to it), its base kept.
		if _, err := GitContext(ctx, cfg.Repo, "fetch", "-q", cfg.Remote, cfg.Onto.Branch); err != nil {
			return res, fmt.Errorf("the open lessons MR's branch %s: %w", cfg.Onto.Branch, err)
		}

		tip, err := GitContext(ctx, cfg.Repo, "rev-parse", cfg.Remote+"/"+cfg.Onto.Branch)
		if err != nil {
			return res, err
		}

		res.Branch, res.Base, res.From, newBranch = cfg.Onto.Branch, cfg.Onto.Base, tip, "-B"
	} else {
		for n := 2; branchTaken(cfg.Repo, cfg.Remote, res.Branch); n++ {
			res.Branch = fmt.Sprintf("%s%s-%d", BranchPrefix, cfg.Now.Format("2006-01-02"), n)
		}
	}

	wt := filepath.Join(cfg.Work, strings.ReplaceAll(res.Branch, "/", "-"))
	_, _ = Git(cfg.Repo, "worktree", "remove", "--force", wt)

	if _, err := GitContext(ctx, cfg.Repo, "worktree", "add", "-q", newBranch, res.Branch, wt, res.From); err != nil {
		return res, err
	}

	// The clean-up is not ended by ctx: a run that was cut short still takes its worktree away.
	defer func() { _, _ = Git(cfg.Repo, "worktree", "remove", "--force", wt) }()

	allowed := allowlist(cfg)

	var (
		plan Plan
		safe map[string]bool
	)

	cost, err := ask(ctx, seat, wt, prompt(cfg, lessons, allowed), PlanSchema, cfg.Budget*0.6, &plan)
	res.Cost += cost

	if err != nil {
		return res, fmt.Errorf("the sorting seat: %w", err)
	}

	// Every question of the run, before any edit is placed and before the checker rewrites one: the plan's own and each
	// item's as the sorting seat gave them (an edit's, a conflict's), then the checker's holds below. An edit with a
	// question of its own, or one any of them names, is the owner's.
	asked := slices.Clone(plan.Questions)
	given := map[string]string{} // each item's own question as the sorting seat gave it

	for _, it := range plan.Items {
		if q := strings.TrimSpace(it.Question); q != "" {
			asked = append(asked, Normalize(it.ID)+": "+q)
			given[Normalize(it.ID)] = q
		}
	}

	// The checker is a second, independent reading of every proposed edit: one it finds a duplicate, a conflict or
	// aimed at the wrong file goes to the owner as a question instead of into a commit.
	if edits := proposed(plan); len(edits) > 0 {
		var checked struct {
			Checks []Check `json:"checks"`
		}

		cost, err := ask(ctx, seat, wt, checkPrompt(cfg, lessons, edits), CheckSchema, cfg.Budget*0.4, &checked)
		res.Cost += cost

		if err != nil {
			return res, fmt.Errorf("the checker: %w", err)
		}

		plan, safe = vetted(plan, checked.Checks)
	}

	res.Questions = append(res.Questions, plan.Questions...)

	for _, it := range plan.Items {
		if q := strings.TrimSpace(it.Question); q != "" && q != given[Normalize(it.ID)] {
			asked = append(asked, Normalize(it.ID)+": "+q)
		}
	}

	byID := map[string]Lesson{}
	for _, l := range lessons {
		byID[l.ID] = l
	}

	seen := map[string]bool{}

	type edit struct {
		it Item
		l  Lesson
	}

	var land, held []edit

	for _, it := range plan.Items {
		it.ID = Normalize(it.ID)

		l, ok := byID[it.ID]
		if !ok || seen[it.ID] {
			continue
		}

		seen[it.ID] = true

		// A lesson that says again a rule on probation: the rule did not hold. Never landed by zmina; written, it is
		// the relapse the owner is told of.
		trial, onTrial := probationOf(cfg.Probation, it.Same, l.Rule)
		if onTrial && it.Verdict == VerdictWritten {
			res.Relapses = append(res.Relapses, Relapse{ID: it.ID, Of: trial.ID})
		}

		switch it.Verdict {
		case VerdictWritten, VerdictStale, VerdictDrop:
			res.Dropped = append(res.Dropped, it)
		case VerdictEvery, VerdictRole, VerdictSkill:
			// An edit's own question is the owner's to answer, and the edit goes to the MR with it.
			own := strings.TrimSpace(it.Question)
			if own != "" {
				res.Questions = append(res.Questions, fmt.Sprintf("%s (%s): %s", it.ID, l.Rule, own))
			}

			// Landed by zmina only when the checker passed it and found it widens nothing, no question is its own or
			// names it, and it repeats no rule on probation.
			if cfg.Auto && safe[it.ID] && own == "" && !named(asked, it.ID) && !onTrial {
				land = append(land, edit{it, l})
			} else {
				held = append(held, edit{it, l})
			}
		default: // conflict, or a verdict the schema does not know: never applied
			q := it.Question
			if q == "" {
				q = it.Reason
			}

			// An edit the checker held keeps the sorting seat's question too: both reach the owner.
			if g := given[it.ID]; g != "" && g != strings.TrimSpace(q) {
				res.Questions = append(res.Questions, fmt.Sprintf("%s (%s): %s", it.ID, l.Rule, g))
			}

			res.Questions = append(res.Questions, fmt.Sprintf("%s (%s): %s", it.ID, l.Rule, q))
		}
	}

	// What lands goes first: without an open MR on the run's branch itself, under what the MR offers, so the MR shows
	// only the rest once the target has them; with one, in a worktree of its own from the target's tip as this run
	// fetched it (LandBase), not the MR's older base. An edit that does not apply there (the seat read the MR's
	// files) goes to the MR.
	landWT := wt

	if cfg.Onto != nil && len(land) > 0 {
		landWT = filepath.Join(cfg.Work, "land-"+strings.ReplaceAll(res.Branch, "/", "-"))
		_, _ = Git(cfg.Repo, "worktree", "remove", "--force", landWT)

		if _, err := GitContext(ctx, cfg.Repo, "worktree", "add", "-q", "--detach", landWT, res.LandBase); err != nil {
			return res, err
		}

		defer func() { _, _ = Git(cfg.Repo, "worktree", "remove", "--force", landWT) }()
	}

	for _, e := range land {
		// A skill's trigger changes only with a passing trigger test; without one the edit is the owner's.
		if gate := triggerGate(ctx, cfg, landWT, e.it, &res); gate != "" {
			res.Gated = append(res.Gated, e.it.ID+": "+gate)
			held = append(held, e)

			continue
		}

		sha, file, why := apply(landWT, e.it, e.l, allowed, cfg.Deny)
		switch {
		case why == "":
			res.Merged = append(res.Merged, Applied{ID: e.it.ID, File: file, Commit: sha})
		case landWT != wt:
			held = append(held, e)
		default:
			res.Questions = append(res.Questions, fmt.Sprintf("%s (%s): not applied, %s", e.it.ID, e.l.Rule, why))
		}
	}

	if len(res.Merged) > 0 {
		res.MergedTip, _ = Git(landWT, "rev-parse", "HEAD")
	}

	for _, e := range held {
		sha, file, why := apply(wt, e.it, e.l, allowed, cfg.Deny)
		if why != "" {
			res.Questions = append(res.Questions, fmt.Sprintf("%s (%s): not applied, %s", e.it.ID, e.l.Rule, why))

			continue
		}

		res.Applied = append(res.Applied, Applied{ID: e.it.ID, File: file, Commit: sha})
	}

	for _, l := range lessons {
		if !seen[l.ID] {
			res.Questions = append(res.Questions, fmt.Sprintf("%s (%s): the seat gave it no verdict", l.ID, l.Rule))
		}
	}

	if len(res.Applied) > 0 || (landWT == wt && len(res.Merged) > 0) {
		res.Tip, _ = Git(wt, "rev-parse", "HEAD")
	}

	return res, nil
}

// triggerBudget is the most one trigger test may cost: a tenth of the run's budget, at most a dollar, and never more
// than what the run has left of it (spent so far); whole cents down, as the eval's ceiling is written.
func triggerBudget(run, spent float64) float64 {
	return math.Floor(max(min(run*0.1, 1, run-spent), 0)*100) / 100
}

// triggerGate runs the trigger test of an edit that changes when a skill fires, and says why it may not land; empty
// when it may (not such an edit, or its test passed). The test's cost is the run's.
func triggerGate(ctx context.Context, cfg Config, wt string, it Item, res *Result) string {
	file := path.Clean(filepath.ToSlash(it.File))
	if !skillFile.MatchString(file) {
		return ""
	}

	raw, err := os.ReadFile(filepath.Join(wt, filepath.FromSlash(file)))
	if err != nil {
		return "" // apply says what is wrong with the file
	}

	text, next := string(raw), ""

	switch {
	case it.Old == "":
		next = strings.TrimRight(text, "\n") + "\n\n" + strings.TrimRight(it.New, "\n") + "\n"
	case strings.Count(text, it.Old) == 1:
		next = strings.Replace(text, it.Old, it.New, 1)
	default:
		return ""
	}

	switch {
	case !triggerEdit(file, text, next):
		return ""
	case cfg.Trigger == nil:
		return "it changes when a skill fires, and this node has no trigger test"
	case strings.TrimSpace(it.TriggerYes) == "" || strings.TrimSpace(it.TriggerNo) == "":
		return "it changes when a skill fires, and the seat gave no phrases for its trigger test"
	}

	budget := triggerBudget(cfg.Budget, res.Cost)
	if budget <= 0 {
		return "it changes when a skill fires, and the run has no budget left for its trigger test"
	}

	ok, cost, why := cfg.Trigger(ctx, filepath.Join(cfg.Work, "trigger"), skillName(file, next), next, it.TriggerYes,
		it.TriggerNo, budget)
	res.Cost += cost

	if !ok {
		return "its trigger test did not pass (" + why + ")"
	}

	return ""
}

// probationOf is the rule on probation a lesson repeats: the one the seat named (same), else one with the same rule.
func probationOf(trial []Lesson, same, rule string) (Lesson, bool) {
	for _, l := range trial {
		if same != "" && l.ID == Normalize(same) || SameRule(l.Rule) == SameRule(rule) {
			return l, true
		}
	}

	return Lesson{}, false
}

// named reports whether a question names the lesson: its own head, or its id as a word anywhere in it, in any case
// (ls-1 and Ls-1 name LS-1, as the lesson commands read them; LS-10 does not).
func named(questions []string, id string) bool {
	word := regexp.MustCompile(`(?i)(^|[^A-Za-z0-9-])` + regexp.QuoteMeta(Normalize(id)) + `($|[^0-9])`)

	for _, q := range questions {
		if word.MatchString(q) {
			return true
		}
	}

	return false
}

// markReverted is the lessons as reverted ones, for RevertedRule.
func markReverted(ls []Lesson) []Lesson {
	out := make([]Lesson, len(ls))
	for i, l := range ls {
		l.State = Reverted
		out[i] = l
	}

	return out
}

// Ask runs a seat and reads its structured answer into out, as the triage does: another read-only pass (zmina learn's
// weekly one) asks its seat the same way. It returns the run's cost even when it fails.
func Ask(ctx context.Context, seat Seat, dir, prompt, schema string, budget float64, out any) (float64, error) {
	return ask(ctx, seat, dir, prompt, schema, budget, out)
}

// ask runs a seat and reads its structured answer into out; it returns the run's cost even when it fails.
func ask(ctx context.Context, seat Seat, dir, prompt, schema string, budget float64, out any) (float64, error) {
	// A seat that ran and gave no readable cost is counted at its whole budget: the week's cap must not miss it.
	raw, err := seat(ctx, dir, prompt, schema, budget)
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return 0, err
		}

		return budget, err
	}

	var ans Answer
	if err := json.Unmarshal(raw, &ans); err != nil {
		return budget, fmt.Errorf("its answer is not JSON: %w", err)
	}

	if ans.IsError || len(ans.Plan) == 0 {
		return ans.Cost, fmt.Errorf("no answer (%s): %s", ans.Subtype, firstLine(ans.Result))
	}

	if err := json.Unmarshal(ans.Plan, out); err != nil {
		return ans.Cost, fmt.Errorf("its answer: %w", err)
	}

	return ans.Cost, nil
}

// proposed is the plan's edits: every, role and skill.
func proposed(plan Plan) []Item {
	var out []Item

	for _, it := range plan.Items {
		switch it.Verdict {
		case VerdictEvery, VerdictRole, VerdictSkill:
			out = append(out, it)
		}
	}

	return out
}

// vetted turns every edit the checker did not pass into a conflict with its reason as the question. An edit the
// checker said nothing of is not passed either: the second reading is a gate, not advice. safe is the passed edits
// the checker said widen nothing: only those may land without the owner.
func vetted(plan Plan, checks []Check) (Plan, map[string]bool) {
	safe := map[string]bool{}

	byID := map[string]Check{}
	for _, c := range checks {
		byID[Normalize(c.ID)] = c
	}

	for i, it := range plan.Items {
		switch it.Verdict {
		case VerdictEvery, VerdictRole, VerdictSkill:
		default:
			continue
		}

		c, ok := byID[Normalize(it.ID)]
		if ok && c.OK {
			if c.Widens != nil && !*c.Widens {
				safe[Normalize(it.ID)] = true
			}

			continue
		}

		why := "the checker did not look at this edit"
		if ok {
			why = "the checker: " + strings.TrimSpace(c.Problem+" "+c.Reason)
		}

		plan.Items[i].Verdict, plan.Items[i].Question = VerdictConflict, fmt.Sprintf("edit to %s held back, %s", it.File, why)
	}

	return plan, safe
}

func branchTaken(repo, remote, branch string) bool {
	if _, err := Git(repo, "rev-parse", "--verify", "-q", "refs/heads/"+branch); err == nil {
		return true
	}

	out, err := Git(repo, "ls-remote", "--heads", remote, branch)

	return err == nil && out != ""
}

// allowlist is the files an edit may touch, as path patterns relative to the repository: its CLAUDE.md and AGENTS.md,
// each role's AGENT.md / AGENTS.md in the agents dir, and skills' SKILL.md.
func allowlist(cfg Config) []string {
	rel := AgentsRel(cfg)

	out := []string{"CLAUDE.md", "AGENTS.md"}

	for _, r := range cfg.Roles {
		if t, ok := cfg.Targets[r]; ok && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}

	if rel != "" && rel != "." {
		out = append(out, path.Join(rel, "*", "AGENT.md"), path.Join(rel, "*", "AGENTS.md"))
	}

	return append(out, "skills/*/SKILL.md", "*/skills/*/SKILL.md", "*/*/skills/*/SKILL.md")
}

// AgentsRel is the agents dir relative to the repository ("" when it is not inside it), symlinks on either path
// resolved: a repository found by git names its real path, a crew file may name it through a link.
func AgentsRel(cfg Config) string {
	repo, agents := cfg.Repo, cfg.Agents
	if r, err := filepath.EvalSymlinks(repo); err == nil {
		repo = r
	}

	if a, err := filepath.EvalSymlinks(agents); err == nil {
		agents = a
	}

	rel, err := filepath.Rel(repo, agents)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}

	return filepath.ToSlash(rel)
}

func allowed(file string, patterns []string) bool {
	if file == "" || path.IsAbs(file) || strings.Contains(file, "..") || strings.Contains(file, "\\") {
		return false
	}

	for _, p := range patterns {
		if ok, _ := path.Match(p, file); ok {
			return true
		}
	}

	return false
}

// apply makes one lesson's edit in the worktree and commits it; why says what stopped it.
func apply(wt string, it Item, l Lesson, patterns, deny []string) (sha, file, why string) {
	file = path.Clean(filepath.ToSlash(it.File))
	if !allowed(file, patterns) {
		return "", "", fmt.Sprintf("%q is not an instruction file it may change", it.File)
	}

	full := filepath.Join(wt, filepath.FromSlash(file))

	// The file itself and every directory on its way are the worktree's own: a symlink anywhere on the path would
	// let the write land outside it.
	info, err := os.Lstat(full)
	if err != nil || !info.Mode().IsRegular() || !inside(wt, full) {
		return "", "", fmt.Sprintf("%s is not a file in the repository", file)
	}

	raw, err := os.ReadFile(full)
	if err != nil {
		return "", "", err.Error()
	}

	text := string(raw)

	var next string

	switch {
	case strings.TrimSpace(it.New) == "":
		return "", "", "the edit is empty"
	case it.Old == "":
		next = strings.TrimRight(text, "\n") + "\n\n" + strings.TrimRight(it.New, "\n") + "\n"
	case strings.Count(text, it.Old) != 1:
		return "", "", fmt.Sprintf("the text to replace is found %d times in %s, not once", strings.Count(text, it.Old), file)
	default:
		next = strings.Replace(text, it.Old, it.New, 1)
	}

	if n := changedLines(it.Old, it.New); n > maxChanged {
		return "", "", fmt.Sprintf("the edit changes %d lines, more than %d", n, maxChanged)
	}

	if f := Scan(it.New, deny); len(f) > 0 {
		return "", "", "the edit carries " + f[0].Rule
	}

	// The commit message leaves the machine too: the rule and why, scanned again against today's deny list.
	msg := commitMessage(l)
	if f := Scan(msg, deny); len(f) > 0 {
		return "", "", "its commit message carries " + f[0].Rule
	}

	if err := os.WriteFile(full, []byte(next), info.Mode().Perm()); err != nil {
		return "", "", err.Error()
	}

	if _, err := Git(wt, "add", "--", file); err != nil {
		_, _ = Git(wt, "checkout", "--", file)

		return "", "", err.Error()
	}

	if _, err := Git(wt, "commit", "-q", "-m", msg); err != nil {
		_, _ = Git(wt, "reset", "-q", "--", file)
		_, _ = Git(wt, "checkout", "--", file)

		return "", "", err.Error()
	}

	sha, _ = Git(wt, "rev-parse", "HEAD")

	return sha, file, ""
}

// inside reports whether full, with every symlink on its path resolved, is still under the worktree wt.
func inside(wt, full string) bool {
	root, err := filepath.EvalSymlinks(wt)
	if err != nil {
		return false
	}

	real, err := filepath.EvalSymlinks(full)
	if err != nil {
		return false
	}

	rel, err := filepath.Rel(root, real)

	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func changedLines(old, next string) int {
	a, b := strings.Count(old, "\n")+1, strings.Count(next, "\n")+1
	if old == "" {
		a = 0
	}

	return max(a, b)
}

// commitMessage is one lesson's commit: its rule, then why, who learned it and its id.
func commitMessage(l Lesson) string {
	subject := strings.Join(strings.Fields(l.Rule), " ")
	if len(subject) > 72 {
		subject = strings.TrimSpace(subject[:69]) + "..."
	}

	body := []string{"Why: " + strings.Join(strings.Fields(l.Why), " ")}

	from := l.Role
	if l.Task != "" {
		from += ", " + l.Task
	}

	if from != "" {
		body = append(body, "From: "+strings.TrimPrefix(from, ", "))
	}

	body = append(body, "Lesson: "+l.ID)

	return subject + "\n\n" + strings.Join(body, "\n")
}

// mrURL finds the merge request a GitLab push created or names, in its remote messages.
var mrURL = regexp.MustCompile(`https?://\S+/-/merge_requests/\d+`)

// Push pushes the run's branch, and only it, to the remote, asking GitLab (push options) to open a draft merge
// request into the target branch; a run added to the open MR (Config.Onto) pushes its branch on, and the MR takes the
// commits. It refuses a branch whose commits over where the run began are not exactly the run's own: nothing of the
// local checkout's unpushed work ever goes with it.
func Push(cfg Config, res *Result, title, description string) error {
	if cfg.Remote == "" {
		cfg.Remote = "origin"
	}

	if !strings.HasPrefix(res.Branch, BranchPrefix) || len(res.Applied) == 0 {
		return fmt.Errorf("refusing to push %q: not a lessons branch with commits", res.Branch)
	}

	from := res.From
	if from == "" {
		from = res.Base
	}

	commits, err := Git(cfg.Repo, "rev-list", "--reverse", from+".."+res.Branch)
	if err != nil {
		return err
	}

	var ours []string
	for _, a := range res.Applied {
		ours = append(ours, a.Commit)
	}

	if !slices.Equal(strings.Fields(commits), ours) || !lessonCommits(cfg.Repo, res.Applied) {
		return fmt.Errorf("refusing to push %s: its commits are not exactly the lessons this run made", res.Branch)
	}

	ref := "refs/heads/" + res.Branch + ":refs/heads/" + res.Branch

	if cfg.Onto != nil {
		// The MR is there: its branch moves on, and the repository's own pre-push hook runs as for any push.
		out, err := gitCombined(context.Background(), cfg.Repo, "push", cfg.Remote, ref)
		if err != nil {
			res.PushRefused = true

			return fmt.Errorf("push %s: %w: %s", res.Branch, err, lastLine(out))
		}

		res.Pushed, res.MRURL = true, cfg.Onto.URL

		return nil
	}

	url, note, err := draftPush(cfg, res.Branch, title, description)
	if err != nil {
		res.PushRefused = true

		return err
	}

	res.Pushed, res.MRURL, res.PushNote = true, url, note

	return nil
}

// draftPush pushes a new branch with GitLab push options that open a draft merge request into cfg.Branch and remove
// the source branch on merge; never one that merges it. A remote without push options gets the branch, and note says
// to open the MR by hand. The repository's own pre-push hook runs: model-written text leaving the machine passes the
// owner's guards. An error is a refused push.
func draftPush(cfg Config, branch, title, description string) (url, note string, err error) {
	ref := "refs/heads/" + branch + ":refs/heads/" + branch
	opts := []string{"merge_request.create", "merge_request.draft", "merge_request.target=" + cfg.Branch,
		"merge_request.title=" + oneLine(DraftTitle(title)), "merge_request.description=" + oneLine(description),
		"merge_request.remove_source_branch"}

	args := []string{"push"}
	for _, o := range opts {
		args = append(args, "-o", o)
	}

	out, err := gitCombined(context.Background(), cfg.Repo, append(args, cfg.Remote, ref)...)
	if err != nil && strings.Contains(out, "push options") {
		note = "the remote takes no push options: the branch is pushed, open the merge request by hand"
		out, err = gitCombined(context.Background(), cfg.Repo, "push", cfg.Remote, ref)
	}

	if err != nil {
		return "", note, fmt.Errorf("push %s: %w: %s", branch, err, lastLine(out))
	}

	return mrURL.FindString(out), note, nil
}

// PushAuto lands the run's Merged lessons: their commits pushed onto <remote>/<branch> as a fast-forward, nothing
// forced, through the repository's own pre-push hook, and only when the commits over the target as the run fetched it
// are exactly theirs, each changing only its lesson's file. A refusal is not an error: it is recorded (AutoRefused,
// AutoRace) and the lessons go to the MR's commits (they are already the first of its branch) or, on a run added to an
// open MR, stay new for the next run (Kept).
func PushAuto(ctx context.Context, cfg Config, res *Result) {
	if cfg.Remote == "" {
		cfg.Remote = "origin"
	}

	if len(res.Merged) == 0 {
		return
	}

	var ours []string
	for _, a := range res.Merged {
		ours = append(ours, a.Commit)
	}

	commits, err := Git(cfg.Repo, "rev-list", "--reverse", res.LandBase+".."+res.MergedTip)

	switch {
	case err != nil:
		res.AutoRefused = err.Error()
	case !slices.Equal(strings.Fields(commits), ours) || !lessonCommits(cfg.Repo, res.Merged):
		res.AutoRefused = "its commits are not exactly the lessons this run landed"
	default:
		out, err := gitCombined(ctx, cfg.Repo, "push", cfg.Remote, res.MergedTip+":refs/heads/"+cfg.Branch)
		if err == nil {
			res.AutoPushed = true

			if cfg.Onto == nil {
				// The MR now starts where the target is: it offers only what is left.
				res.Base, res.From = res.MergedTip, res.MergedTip
			}

			return
		}

		res.AutoRefused = strings.TrimSpace(lastLine(out) + " (" + err.Error() + ")")
		res.AutoRace = strings.Contains(out, "(fetch first)") || strings.Contains(out, "(non-fast-forward)")
	}

	if cfg.Onto == nil {
		res.Applied = append(slices.Clone(res.Merged), res.Applied...)
	} else {
		for _, a := range res.Merged {
			res.Kept = append(res.Kept, a.ID)
		}
	}

	res.Merged, res.MergedTip = nil, ""
}

// lessonCommits reports whether each commit is a lesson's own: its message names that lesson and it changes that
// lesson's file and nothing else.
func lessonCommits(repo string, applied []Applied) bool {
	for _, a := range applied {
		msg, err := Git(repo, "show", "-s", "--format=%B", a.Commit)
		if err != nil || !strings.Contains(msg, "\nLesson: "+a.ID) {
			return false
		}

		files, err := Git(repo, "diff-tree", "--no-commit-id", "--name-only", "-r", a.Commit)
		if err != nil || files != a.File {
			return false
		}
	}

	return true
}

// Finished reports whether a pushed lessons branch is done with: merged into <remote>/<branch>, or gone from the
// remote (merged with its source branch removed, or closed and deleted). merged tells which: the tip is in the
// target (a merge commit or a fast-forward), or the lessons landed another way — a squash or rebase merge — which
// the target's messages since base naming every lesson, or the target carrying every line the lessons added, shows.
func Finished(repo, remote, branch, target, base, tip string, ids []string) (done, merged bool, err error) {
	if remote == "" {
		remote = "origin"
	}

	if _, err := Git(repo, "fetch", "-q", remote, target); err != nil {
		return false, false, err
	}

	into := remote + "/" + target
	merged = tip != "" && isAncestor(repo, tip, into)

	heads, err := Git(repo, "ls-remote", "--heads", remote, branch)
	if err != nil {
		return false, false, err
	}

	if !merged && (heads == "" || tip != "") {
		merged = landed(repo, into, base, tip, ids)
	}

	return merged || heads == "", merged, nil
}

// landed: the lessons are in the target though the tip is not — every lesson named in a message since base, or
// every line each lesson commit added found in the target's copy of its file.
func landed(repo, into, base, tip string, ids []string) bool {
	if base == "" || len(ids) == 0 {
		return false
	}

	if msgs, err := Git(repo, "log", "--format=%B", base+".."+into); err == nil {
		all := true

		for _, id := range ids {
			if !strings.Contains(msgs+"\n", "Lesson: "+id+"\n") {
				all = false
				break
			}
		}

		if all {
			return true
		}
	}

	if tip == "" {
		return false
	}

	commits, err := Git(repo, "rev-list", base+".."+tip)
	if err != nil || commits == "" {
		return false
	}

	for _, c := range strings.Fields(commits) {
		file, err := Git(repo, "diff-tree", "--no-commit-id", "--name-only", "-r", c)
		if err != nil || file == "" || strings.Contains(file, "\n") {
			return false
		}

		now, err := Git(repo, "show", into+":"+file)
		if err != nil {
			return false
		}

		diff, err := Git(repo, "show", "--format=", "-U0", c)
		if err != nil {
			return false
		}

		for _, l := range strings.Split(diff, "\n") {
			if strings.HasPrefix(l, "+") && !strings.HasPrefix(l, "+++") && strings.TrimSpace(l[1:]) != "" &&
				!strings.Contains(now, l[1:]) {
				return false
			}
		}
	}

	return true
}

func isAncestor(repo, a, b string) bool {
	_, err := Git(repo, "merge-base", "--is-ancestor", a, b)

	return err == nil
}

// Catchup brings the checkout the roles read up to <remote>/<branch> when that is a plain fast-forward: on that
// branch, clean, not ahead. Otherwise it changes nothing and says the one command for the owner.
func Catchup(checkout, remote, branch string) (bool, string) {
	if remote == "" {
		remote = "origin"
	}

	cmd := fmt.Sprintf("git -C %s pull --no-rebase %s %s", checkout, remote, branch)

	cur, err := Git(checkout, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil || cur != branch {
		return false, cmd
	}

	if st, err := Git(checkout, "status", "--porcelain", "--untracked-files=no"); err != nil || st != "" {
		return false, cmd
	}

	if ahead, err := Git(checkout, "rev-list", "--count", remote+"/"+branch+"..HEAD"); err != nil || ahead != "0" {
		return false, cmd
	}

	if _, err := Git(checkout, "merge", "--ff-only", "-q", remote+"/"+branch); err != nil {
		return false, cmd
	}

	return true, ""
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func firstLine(s string) string { l, _, _ := strings.Cut(strings.TrimSpace(s), "\n"); return l }

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, "\n"); i >= 0 {
		return s[i+1:]
	}

	return s
}
