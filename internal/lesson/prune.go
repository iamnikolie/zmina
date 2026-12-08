package lesson

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The prune pass is the other half of the lessons: the triage only ever adds rules to the instruction files, and
// every role pays for every line on every turn. Once a week a read-only seat gives each rule a lesson added (and, when
// asked, each rule written by hand) a verdict — keep, merge with another, stale, contradicts another — with the
// smallest edit; a second seat checks each proposal on its own; zmina applies what passed, one commit per rule, on a
// branch cut from origin, and offers it as one draft merge request. Nothing here merges it, whatever the lessons block
// says of merging: taking a rule away is the owner's.
//
// "Never needed" is not a verdict. A rule earns its place by a mistake that did not happen, which nothing zmina
// records shows: no event names the rule a turn followed, and reading the transcripts' text is what this pass does not
// do. A rule nobody needed and nothing contradicts stays until it turns stale or repeats another.

// PruneBranchPrefix names every branch the pass pushes: under BranchPrefix, so the lessons' only refs stay theirs.
const PruneBranchPrefix = BranchPrefix + "prune-"

// Verdicts the prune seat gives a rule.
const (
	PruneKeep        = "keep"
	PruneMerge       = "merge"       // another rule says the same or more: this one goes
	PruneStale       = "stale"       // the repository shows it no longer holds
	PruneContradicts = "contradicts" // against a rule that stands: this one goes
)

// maxPruneEdits is the most edits one rule's removal may make: the rule out, and the rule it merges into widened.
const maxPruneEdits = 2

// Rule is one rule of the instruction files: the lines a lesson's commit added that the file still has, or a rule
// written by hand the seat quoted.
type Rule struct {
	// ID is the lesson's (LS-n; LS-n+LS-m for a commit that names several), or H-<hash> for a hand-written one.
	ID   string `json:"id"`
	File string `json:"file"`
	// Text is the rule as the file has it now: a lesson's lines that are still there, or the seat's quote.
	Text string `json:"text"`
	// Why is the lesson's reason, from its commit.
	Why    string    `json:"why,omitempty"`
	Commit string    `json:"-"`
	Added  time.Time `json:"added,omitzero"`
}

func (r Rule) lesson() bool { return r.Commit != "" }

// Edit is one replacement in a file: Old found once, New in its place (empty deletes it).
type Edit struct {
	File string `json:"file"`
	Old  string `json:"old"`
	New  string `json:"new"`
}

// RuleVerdict is the seat's word on one rule.
type RuleVerdict struct {
	ID      string `json:"id"`
	Verdict string `json:"verdict"`
	// File and Rule name a hand-written rule: its file and its text copied exactly.
	File string `json:"file,omitempty"`
	Rule string `json:"rule,omitempty"`
	// With is the other rule (merge, contradicts), copied exactly from its file.
	With string `json:"with,omitempty"`
	// Evidence says what shows the verdict; EvidencePath, for stale, is the file of the repository that shows it.
	Evidence     string `json:"evidence,omitempty"`
	EvidencePath string `json:"evidence_path,omitempty"`
	Edits        []Edit `json:"edits,omitempty"`
	Reason       string `json:"reason"`
}

// PrunePlan is the prune seat's answer.
type PrunePlan struct {
	Rules []RuleVerdict `json:"rules"`
}

// PruneSchema is the JSON schema the prune seat's answer must follow.
const PruneSchema = `{"type":"object","properties":{"rules":{"type":"array","items":{"type":"object","properties":{` +
	`"id":{"type":"string"},"verdict":{"type":"string","enum":["keep","merge","stale","contradicts"]},` +
	`"file":{"type":"string"},"rule":{"type":"string"},"with":{"type":"string"},"evidence":{"type":"string"},` +
	`"evidence_path":{"type":"string"},"edits":{"type":"array","items":{"type":"object","properties":{` +
	`"file":{"type":"string"},"old":{"type":"string"},"new":{"type":"string"}},"required":["file","old","new"]}},` +
	`"reason":{"type":"string"}},"required":["id","verdict","reason"]}}},"required":["rules"]}`

// PruneCheckSchema is the JSON schema of the prune checker's answer.
const PruneCheckSchema = `{"type":"object","properties":{"checks":{"type":"array","items":{"type":"object","properties":{` +
	`"id":{"type":"string"},"ok":{"type":"boolean"},"problem":{"type":"string","enum":["","evidence","not-covered",` +
	`"not-contradictory","loses-more","unclear"]},"reason":{"type":"string"}},"required":["id","ok","reason"]}}},` +
	`"required":["checks"]}`

// Pruned is a rule taken out on the branch, one commit.
type Pruned struct {
	ID, Verdict, File, Rule, With, Evidence, Commit string
	Files                                           []string
}

// FileSize is an instruction file's size at the base and at the branch's tip, in bytes.
type FileSize struct {
	File          string
	Before, After int64
}

// PruneOptions are what a pass reads beyond the run's Config.
type PruneOptions struct {
	// Hand also asks about the hand-written rules.
	Hand bool
	// Max is the most lesson rules a pass reads; Reviewed is when each was last read: the oldest go first.
	Max      int
	Reviewed map[string]time.Time
}

// PruneResult is what a pass did.
type PruneResult struct {
	Branch, Base, Tip string
	Pruned            []Pruned
	// Kept are the rules the seat kept; Reviewed every rule it was given or named.
	Kept, Reviewed []string
	// Held are the proposals not applied, a line each: the checker held them back, or zmina's own checks did.
	Held  []string
	Sizes []FileSize
	Cost  float64
	// Rules is how many lesson rules the files still have; Read how many of them this pass read.
	Rules, Read int
	MRURL       string
	Pushed      bool
	PushNote    string
	PushRefused bool
	Draft       string
	DraftVia    string
	// Trial is how many lesson rules it left out because zmina landed them and they are on probation (Config.Probation).
	Trial int
	// Made says this pass cut Branch itself (its git branch succeeded): only then is it the pass's to delete when
	// nothing was pushed. A pass that failed before (a fetch, a name taken) leaves Branch a name only, and a branch of
	// that name someone else's.
	Made bool
}

// Saved is what the pass takes out of the files, in bytes.
func (r PruneResult) Saved() int64 {
	var n int64
	for _, s := range r.Sizes {
		n += s.Before - s.After
	}

	return n
}

// lessonTrailer finds the lessons a commit names.
var lessonTrailer = regexp.MustCompile(`(?m)^Lesson: (LS-[0-9]+)\s*$`)

var whyTrailer = regexp.MustCompile(`(?m)^Why: (.+)$`)

// LessonRules are the rules lessons added to the instruction files at ref: each commit that names a lesson
// (`Lesson: LS-n`), per allowed file it changed, the lines it added that the file still has. A rule whose lines are
// all gone (edited away, merged) is not one any more.
func LessonRules(repo, ref string, patterns []string) ([]Rule, error) {
	log, err := Git(repo, "log", "-E", "--grep=^Lesson: LS-[0-9]+", "--format=%H%x1f%aI%x1f%B%x1e", ref)
	if err != nil {
		return nil, err
	}

	var out []Rule

	seen := map[string]int{}
	texts := map[string]string{}

	for _, rec := range strings.Split(log, "\x1e") {
		parts := strings.SplitN(strings.TrimSpace(rec), "\x1f", 3)
		if len(parts) != 3 {
			continue
		}

		ids := lessonTrailer.FindAllStringSubmatch(parts[2], -1)
		if len(ids) == 0 {
			continue
		}

		var names []string
		for _, m := range ids {
			if !slices.Contains(names, m[1]) {
				names = append(names, m[1])
			}
		}

		why := ""
		if m := whyTrailer.FindStringSubmatch(parts[2]); m != nil {
			why = strings.TrimSpace(m[1])
		}

		added, _ := time.Parse(time.RFC3339, parts[1])

		files, err := Git(repo, "diff-tree", "--no-commit-id", "--name-only", "-r", parts[0])
		if err != nil {
			continue
		}

		for _, file := range strings.Fields(files) {
			if !allowed(file, patterns) {
				continue
			}

			now, ok := texts[file]
			if !ok {
				now, _ = Git(repo, "show", ref+":"+file)
				texts[file] = now
			}

			diff, err := Git(repo, "show", "--format=", "-U0", parts[0], "--", file)
			if err != nil {
				continue
			}

			have := lineSet(now)

			var kept []string

			for _, l := range strings.Split(diff, "\n") {
				if !strings.HasPrefix(l, "+") || strings.HasPrefix(l, "+++") {
					continue
				}

				if line := strings.TrimRight(l[1:], " \t\r"); strings.TrimSpace(line) != "" && have[line] {
					kept = append(kept, line)
				}
			}

			if len(kept) == 0 {
				continue
			}

			id := strings.Join(names, "+")
			if seen[id]++; seen[id] > 1 {
				id += "#" + strconv.Itoa(seen[id])
			}

			out = append(out, Rule{ID: id, File: file, Text: strings.Join(kept, "\n"), Why: why, Commit: parts[0], Added: added})
		}
	}

	return out, nil
}

func lineSet(text string) map[string]bool {
	out := map[string]bool{}
	for _, l := range strings.Split(text, "\n") {
		out[strings.TrimRight(l, " \t\r")] = true
	}

	return out
}

// onTrial reports whether a lesson rule (its ID LS-n, LS-n+LS-m, with a #k when a lesson has several) names a lesson
// on probation.
func onTrial(id string, probation []Lesson) bool {
	id, _, _ = strings.Cut(id, "#")

	for one := range strings.SplitSeq(id, "+") {
		for _, l := range probation {
			if l.ID == one {
				return true
			}
		}
	}

	return false
}

// trialEdit is the rule on probation the edits would change, by its ID; empty when none. It applies them to the files
// in wt as applyPrune would and counts each of the rule's lines before and after: any part of a line taken or changed
// is a line fewer, whatever text the edit names. An edit applyPrune would refuse is left to it.
func trialEdit(wt string, edits []Edit, trial []Rule, patterns []string) string {
	before, after := map[string]string{}, map[string]string{}

	for _, e := range edits {
		file := path.Clean(filepath.ToSlash(e.File))
		if !allowed(file, patterns) {
			continue
		}

		if _, ok := after[file]; !ok {
			raw, err := os.ReadFile(filepath.Join(wt, filepath.FromSlash(file)))
			if err != nil {
				continue
			}

			before[file], after[file] = string(raw), string(raw)
		}

		if e.Old != "" && strings.Count(after[file], e.Old) == 1 {
			after[file] = strings.Replace(after[file], e.Old, e.New, 1)
		}
	}

	for _, r := range trial {
		text, ok := after[r.File]
		if !ok {
			continue
		}

		for line := range strings.SplitSeq(r.Text, "\n") {
			if lineCount(text, line) < lineCount(before[r.File], line) {
				return r.ID
			}
		}
	}

	return ""
}

// lineCount is how many lines of text are line, trailing blanks aside (as LessonRules reads them).
func lineCount(text, line string) int {
	n := 0

	for l := range strings.SplitSeq(text, "\n") {
		if strings.TrimRight(l, " \t\r") == line {
			n++
		}
	}

	return n
}

// pick is the rules a pass reads: those read longest ago (never first), the oldest added first, at most max.
func pick(rules []Rule, opt PruneOptions) []Rule {
	out := slices.Clone(rules)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := opt.Reviewed[out[i].ID], opt.Reviewed[out[j].ID]
		if !a.Equal(b) {
			return a.Before(b)
		}

		if !out[i].Added.Equal(out[j].Added) {
			return out[i].Added.Before(out[j].Added)
		}

		return num(strings.SplitN(out[i].ID, "+", 2)[0]) < num(strings.SplitN(out[j].ID, "+", 2)[0])
	})

	if opt.Max > 0 && len(out) > opt.Max {
		out = out[:opt.Max]
	}

	return out
}

// HandID is a hand-written rule's id: its file and its words, so the same rule has the same id every week.
func HandID(file, text string) string {
	sum := sha256.Sum256([]byte(path.Clean(file) + "\n" + strings.Join(strings.Fields(text), " ")))

	return "H-" + strings.ToUpper(hex.EncodeToString(sum[:4]))
}

// PruneRules runs the prune pass: a branch cut from <remote>/<branch> in a worktree of zmina's own, the seat's
// verdicts on the rules, the checker's reading of each proposal, and one commit per rule that passed both and zmina's
// own checks. It does not push: PushPrune does.
func PruneRules(ctx context.Context, cfg Config, opt PruneOptions, seat Seat) (PruneResult, error) {
	if cfg.Remote == "" {
		cfg.Remote = "origin"
	}

	res := PruneResult{Branch: PruneBranchPrefix + cfg.Now.Format("2006-01-02")}

	if _, err := GitContext(ctx, cfg.Repo, "fetch", "-q", cfg.Remote, cfg.Branch); err != nil {
		return res, err
	}

	base, err := GitContext(ctx, cfg.Repo, "rev-parse", cfg.Remote+"/"+cfg.Branch)
	if err != nil {
		return res, err
	}

	res.Base = base

	for n := 2; branchTaken(cfg.Repo, cfg.Remote, res.Branch); n++ {
		res.Branch = fmt.Sprintf("%s%s-%d", PruneBranchPrefix, cfg.Now.Format("2006-01-02"), n)
	}

	wt := filepath.Join(cfg.Work, strings.ReplaceAll(res.Branch, "/", "-"))
	_, _ = Git(cfg.Repo, "worktree", "remove", "--force", wt)

	// A path git would refuse is refused before it, so no branch is cut for a worktree that cannot be added.
	if _, err := os.Lstat(wt); err == nil {
		return res, fmt.Errorf("worktree add %s: the path is there already", wt)
	}

	// The branch and its worktree in one call: worktree add -b refuses a name that is there, so a branch it made is
	// this pass's, and one another crew cut since branchTaken looked is never taken for it. A failed add leaves any
	// branch of the name alone.
	if _, err := GitContext(ctx, cfg.Repo, "worktree", "add", "-q", "-b", res.Branch, wt, base); err != nil {
		return res, err
	}

	res.Made = true

	defer func() { _, _ = Git(cfg.Repo, "worktree", "remove", "--force", wt) }()

	patterns := allowlist(cfg)

	all, err := LessonRules(wt, "HEAD", patterns)
	if err != nil {
		return res, err
	}

	// A rule zmina landed is on trial until its probation ends: a removal now would leave the lesson Landed with its
	// lines gone, so the same mistake filed again would count against a rule no longer there. The pass reads it after.
	var trial []Rule

	rest := make([]Rule, 0, len(all))

	for _, r := range all {
		if onTrial(r.ID, cfg.Probation) {
			trial = append(trial, r)
		} else {
			rest = append(rest, r)
		}
	}

	rules := pick(rest, opt)
	res.Rules, res.Read, res.Trial = len(all), len(rules), len(trial)

	if len(rules) == 0 && !opt.Hand {
		return res, nil
	}

	var plan PrunePlan

	cost, err := ask(ctx, seat, wt, prunePrompt(rules, patterns, opt.Hand), PruneSchema, cfg.Budget*0.6, &plan)
	res.Cost += cost

	if err != nil {
		return res, fmt.Errorf("the prune seat: %w", err)
	}

	byID := map[string]Rule{}
	for _, r := range rules {
		byID[r.ID] = r
	}

	// Each verdict tied to its rule: a lesson's as zmina read it, a hand-written one as the seat quoted it.
	type proposal struct {
		v RuleVerdict
		r Rule
	}

	var props []proposal

	seen := map[string]bool{}

	for _, v := range plan.Rules {
		v.ID = strings.ToUpper(strings.TrimSpace(v.ID))

		r, ok := byID[v.ID]

		switch {
		case ok:
		case opt.Hand && strings.HasPrefix(v.ID, "H-") && v.File != "" && strings.TrimSpace(v.Rule) != "":
			file := path.Clean(filepath.ToSlash(v.File))
			r = Rule{ID: HandID(file, v.Rule), File: file, Text: v.Rule}
		default:
			continue
		}

		if seen[r.ID] {
			continue
		}

		seen[r.ID] = true

		res.Reviewed = append(res.Reviewed, r.ID)

		v.ID = r.ID
		if v.Verdict == PruneKeep {
			res.Kept = append(res.Kept, r.ID)

			continue
		}

		props = append(props, proposal{v, r})
	}

	// The checker reads each proposal again on its own: a removal it does not pass stays out of the MR.
	if len(props) > 0 {
		var checked struct {
			Checks []Check `json:"checks"`
		}

		vs := make([]RuleVerdict, 0, len(props))
		for _, p := range props {
			v := p.v
			v.File, v.Rule = p.r.File, p.r.Text
			vs = append(vs, v)
		}

		cost, err := ask(ctx, seat, wt, pruneCheckPrompt(vs), PruneCheckSchema, cfg.Budget*0.4, &checked)
		res.Cost += cost

		if err != nil {
			return res, fmt.Errorf("the prune checker: %w", err)
		}

		ok := map[string]Check{}
		for _, c := range checked.Checks {
			ok[strings.ToUpper(strings.TrimSpace(c.ID))] = c
		}

		touched := map[string]bool{}

		for _, p := range props {
			head := fmt.Sprintf("%s (%s, %s: %s)", p.r.ID, p.v.Verdict, p.r.File, clipText(oneLine(p.r.Text), 120))

			c, found := ok[p.r.ID]
			if !found || !c.OK {
				why := "the checker did not look at it"
				if found {
					why = "the checker: " + strings.TrimSpace(c.Problem+" "+c.Reason)
				}

				res.Held = append(res.Held, head+": held back, "+why)

				continue
			}

			// A hand-written verdict or a merge's second edit may still reach a rule on probation: it stays.
			if id := trialEdit(wt, p.v.Edits, trial, patterns); id != "" {
				res.Held = append(res.Held, head+": not applied, it changes "+id+", on probation")

				continue
			}

			sha, files, why := applyPrune(wt, p.v, p.r, patterns, cfg.Deny)
			if why != "" {
				res.Held = append(res.Held, head+": not applied, "+why)

				continue
			}

			for _, f := range files {
				touched[f] = true
			}

			res.Pruned = append(res.Pruned, Pruned{ID: p.r.ID, Verdict: p.v.Verdict, File: p.r.File, Rule: p.r.Text,
				With: p.v.With, Evidence: evidenceLine(p.v), Commit: sha, Files: files})
		}

		for _, f := range slices.Sorted(maps.Keys(touched)) {
			before, _ := Git(cfg.Repo, "cat-file", "-s", base+":"+f)
			b, _ := strconv.ParseInt(before, 10, 64)

			var after int64
			if info, err := os.Stat(filepath.Join(wt, filepath.FromSlash(f))); err == nil {
				after = info.Size()
			}

			res.Sizes = append(res.Sizes, FileSize{File: f, Before: b, After: after})
		}
	}

	if len(res.Pruned) > 0 {
		res.Tip, _ = Git(wt, "rev-parse", "HEAD")
	}

	return res, nil
}

// DropPruneBranch deletes a pass's branch that was not pushed: only one the pass cut itself, only when its history
// from the base to the tip the pass left is exactly the commits the pass made (none: the tip is the base), and only
// while it is still at that tip. Any other branch is kept, and said in the error.
func DropPruneBranch(repo string, res PruneResult) error {
	if !res.Made || res.Branch == "" || res.Base == "" {
		return nil
	}

	want := res.Tip
	if want == "" {
		want = res.Base
	}

	var mine []string
	for _, p := range res.Pruned {
		mine = append(mine, p.Commit)
	}

	out, err := Git(repo, "rev-list", "--reverse", res.Base+".."+want)
	if err != nil {
		return fmt.Errorf("kept branch %s: its history from %s cannot be read: %w", res.Branch, clipText(res.Base, 12), err)
	}

	if have := strings.Fields(out); !slices.Equal(have, mine) {
		return fmt.Errorf("kept branch %s: its history from %s is not only this pass's commits (%d there, %d made)",
			res.Branch, clipText(res.Base, 12), len(have), len(mine))
	}

	if _, err := Git(repo, "update-ref", "-d", "refs/heads/"+res.Branch, want); err != nil {
		return fmt.Errorf("kept branch %s: it moved from where the pass left it: %w", res.Branch, err)
	}

	return nil
}

func evidenceLine(v RuleVerdict) string {
	e := oneLine(v.Evidence)
	if v.EvidencePath != "" {
		e += " (" + v.EvidencePath + ")"
	}

	return e
}

func clipText(s string, n int) string {
	if len(s) <= n {
		return s
	}

	return strings.TrimSpace(s[:n-3]) + "..."
}

// applyPrune takes one rule out in the worktree and commits it; why says what stopped it. Beyond the checker's word,
// zmina holds the proposal to what it can check itself: a verdict that removes, its evidence named (stale: a path the
// repository has; merge and contradicts: the other rule found in the instruction files), at most two edits on allowed
// files, each old text found once, the rule no longer whole in its file afterwards, the files shorter, the new text
// and the commit message scanned.
func applyPrune(wt string, v RuleVerdict, r Rule, patterns, deny []string) (sha string, files []string, why string) {
	switch v.Verdict {
	case PruneMerge, PruneStale, PruneContradicts:
	default:
		return "", nil, fmt.Sprintf("%q is not a verdict that removes a rule", v.Verdict)
	}

	if strings.TrimSpace(v.Evidence) == "" {
		return "", nil, "it names no evidence"
	}

	texts := map[string]string{}
	modes := map[string]os.FileMode{}

	load := func(file string) (string, string) {
		file = path.Clean(filepath.ToSlash(file))
		if t, ok := texts[file]; ok {
			return file, t
		}

		if !allowed(file, patterns) {
			return file, "\x00" + fmt.Sprintf("%q is not an instruction file it may change", file)
		}

		full := filepath.Join(wt, filepath.FromSlash(file))

		info, err := os.Lstat(full)
		if err != nil || !info.Mode().IsRegular() || !inside(wt, full) {
			return file, "\x00" + file + " is not a file in the repository"
		}

		raw, err := os.ReadFile(full)
		if err != nil {
			return file, "\x00" + err.Error()
		}

		texts[file], modes[file] = string(raw), info.Mode().Perm()

		return file, string(raw)
	}

	switch v.Verdict {
	case PruneStale:
		p := path.Clean(filepath.ToSlash(strings.TrimSpace(v.EvidencePath)))
		full := filepath.Join(wt, filepath.FromSlash(p))

		if v.EvidencePath == "" || path.IsAbs(p) || strings.HasPrefix(p, "..") || !inside(wt, full) {
			return "", nil, fmt.Sprintf("its evidence %q is not a path in the repository", v.EvidencePath)
		}
	default:
		with := strings.TrimSpace(v.With)
		if with == "" || with == strings.TrimSpace(r.Text) {
			return "", nil, "it names no other rule"
		}

		found := false

		for _, p := range patterns {
			matches, _ := filepath.Glob(filepath.Join(wt, filepath.FromSlash(p)))
			for _, m := range matches {
				rel, err := filepath.Rel(wt, m)
				if err != nil {
					continue
				}

				if _, t := load(filepath.ToSlash(rel)); !strings.HasPrefix(t, "\x00") && strings.Contains(t, with) {
					found = true
				}
			}
		}

		if !found {
			return "", nil, fmt.Sprintf("the rule it names (%s) is not in the instruction files", clipText(oneLine(with), 80))
		}
	}

	if len(v.Edits) == 0 || len(v.Edits) > maxPruneEdits {
		return "", nil, fmt.Sprintf("it makes %d edits, not 1 or %d", len(v.Edits), maxPruneEdits)
	}

	before := map[string]string{}
	changed := 0

	// survivor is the rule this one merges into, or the one that stands against it, as the edits leave it: a merge's
	// second edit may widen it with the point this one has, and then it is that new text that has to be there.
	survivor := strings.TrimSpace(v.With)

	for _, e := range v.Edits {
		file, text := load(e.File)
		if strings.HasPrefix(text, "\x00") {
			return "", nil, text[1:]
		}

		if _, ok := before[file]; !ok {
			before[file] = text
		}

		if e.Old == "" || strings.Count(text, e.Old) != 1 {
			return "", nil, fmt.Sprintf("the text to replace is found %d times in %s, not once", strings.Count(text, e.Old), file)
		}

		texts[file] = strings.Replace(text, e.Old, e.New, 1)
		changed += changedLines(e.Old, e.New)

		if v.Verdict == PruneMerge && survivor != "" {
			switch {
			case strings.Contains(e.Old, survivor):
				survivor = strings.TrimSpace(e.New)
			case strings.Contains(survivor, e.Old):
				survivor = strings.TrimSpace(strings.Replace(survivor, e.Old, e.New, 1))
			}
		}

		if f := Scan(e.New, deny); len(f) > 0 {
			return "", nil, "the edit carries " + f[0].Rule
		}

		if !slices.Contains(files, file) {
			files = append(files, file)
		}
	}

	if changed > maxChanged {
		return "", nil, fmt.Sprintf("the edits change %d lines, more than %d", changed, maxChanged)
	}

	var was, now int

	for _, f := range files {
		was += len(before[f])
		now += len(texts[f])
	}

	if now >= was {
		return "", nil, "the edits do not make the files shorter"
	}

	if _, ok := before[r.File]; !ok {
		return "", nil, "no edit is in the rule's file " + r.File
	}

	if n := ruleCount(before[r.File], r); n == 0 || ruleCount(texts[r.File], r) >= n {
		return "", nil, "the edits do not take the rule out of " + r.File
	}

	// The rule it merges into, or the one that stands against it, is still there once this one is out.
	if v.Verdict != PruneStale {
		stands := false

		for _, t := range texts {
			if survivor != "" && !strings.HasPrefix(t, "\x00") && strings.Contains(t, survivor) {
				stands = true
			}
		}

		if !stands {
			return "", nil, "the edits take out the rule it names too"
		}
	}

	msg := pruneMessage(v, r)
	if f := Scan(msg, deny); len(f) > 0 {
		return "", nil, "its commit message carries " + f[0].Rule
	}

	undo := func() {
		for _, f := range files {
			_, _ = Git(wt, "reset", "-q", "--", f)
			_, _ = Git(wt, "checkout", "--", f)
		}
	}

	for _, f := range files {
		if err := os.WriteFile(filepath.Join(wt, filepath.FromSlash(f)), []byte(texts[f]), modes[f]); err != nil {
			undo()

			return "", nil, err.Error()
		}
	}

	if _, err := Git(wt, append([]string{"add", "--"}, files...)...); err != nil {
		undo()

		return "", nil, err.Error()
	}

	if _, err := Git(wt, "commit", "-q", "-m", msg); err != nil {
		undo()

		return "", nil, err.Error()
	}

	sha, _ = Git(wt, "rev-parse", "HEAD")
	slices.Sort(files)

	return sha, files, ""
}

// ruleCount is how much of the rule a text has: a lesson's lines found whole, or a hand-written rule's quote.
func ruleCount(text string, r Rule) int {
	if !r.lesson() {
		return strings.Count(text, r.Text)
	}

	have := lineSet(text)
	n := 0

	for _, l := range strings.Split(r.Text, "\n") {
		if have[strings.TrimRight(l, " \t\r")] {
			n++
		}
	}

	return n
}

// pruneMessage is one rule's commit: the rule, the verdict, the evidence, the other rule, and its id.
func pruneMessage(v RuleVerdict, r Rule) string {
	subject := fmt.Sprintf("Prune %s (%s): %s", r.ID, v.Verdict, oneLine(r.Text))
	if len(subject) > 72 {
		subject = strings.TrimSpace(subject[:69]) + "..."
	}

	body := []string{"Rule: " + clipText(oneLine(r.Text), 300) + " (" + r.File + ")", "Verdict: " + v.Verdict,
		"Evidence: " + clipText(evidenceLine(v), 300)}

	if w := oneLine(v.With); w != "" {
		body = append(body, "With: "+clipText(w, 300))
	}

	if w := oneLine(v.Reason); w != "" {
		body = append(body, "Reason: "+clipText(w, 300))
	}

	body = append(body, "Prune: "+r.ID)

	return subject + "\n\n" + strings.Join(body, "\n")
}

// PushPrune pushes the pass's branch, and only it, opening a draft merge request into the target branch. It refuses
// a branch whose commits over the base are not exactly the pass's own, each naming its rule and changing only its
// files. It never asks the forge to merge.
func PushPrune(cfg Config, res *PruneResult, title, description string) error {
	if cfg.Remote == "" {
		cfg.Remote = "origin"
	}

	if !strings.HasPrefix(res.Branch, PruneBranchPrefix) || len(res.Pruned) == 0 {
		return fmt.Errorf("refusing to push %q: not a prune branch with commits", res.Branch)
	}

	commits, err := Git(cfg.Repo, "rev-list", "--reverse", res.Base+".."+res.Branch)
	if err != nil {
		return err
	}

	var ours []string
	for _, p := range res.Pruned {
		ours = append(ours, p.Commit)
	}

	if !slices.Equal(strings.Fields(commits), ours) || !pruneCommits(cfg.Repo, res.Pruned) {
		return fmt.Errorf("refusing to push %s: its commits are not exactly the rules this pass took out", res.Branch)
	}

	url, note, err := draftPush(cfg, res.Branch, title, description)
	if err != nil {
		res.PushRefused = true

		return err
	}

	res.Pushed, res.MRURL, res.PushNote = true, url, note

	return nil
}

func pruneCommits(repo string, pruned []Pruned) bool {
	for _, p := range pruned {
		msg, err := Git(repo, "show", "-s", "--format=%B", p.Commit)
		if err != nil || !strings.Contains(msg+"\n", "\nPrune: "+p.ID+"\n") {
			return false
		}

		files, err := Git(repo, "diff-tree", "--no-commit-id", "--name-only", "-r", p.Commit)
		if err != nil || !slices.Equal(strings.Fields(files), p.Files) {
			return false
		}
	}

	return true
}

// FinishedPrune reports whether a pushed prune branch is done with, as Finished does for a lessons MR: its tip in the
// target, or the target's messages since base naming every rule, or every line its commits took out gone from the
// target's files (a squash or rebase merge); or the branch gone from the remote (closed).
func FinishedPrune(repo, remote, branch, target, base, tip string, ids []string) (done, merged bool, err error) {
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
		merged = prunedLanded(repo, into, base, tip, ids)
	}

	return merged || heads == "", merged, nil
}

func prunedLanded(repo, into, base, tip string, ids []string) bool {
	if base == "" || len(ids) == 0 {
		return false
	}

	if msgs, err := Git(repo, "log", "--format=%B", base+".."+into); err == nil {
		all := true

		for _, id := range ids {
			if !strings.Contains(msgs+"\n", "Prune: "+id+"\n") {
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
		diff, err := Git(repo, "show", "--format=", "-U0", c)
		if err != nil {
			return false
		}

		var file string

		added := map[string]map[string]bool{}
		removed := map[string][]string{}

		for _, l := range strings.Split(diff, "\n") {
			switch {
			case strings.HasPrefix(l, "+++ "):
				file = strings.TrimPrefix(strings.TrimPrefix(l, "+++ "), "b/")
			case strings.HasPrefix(l, "--- "):
			case strings.HasPrefix(l, "+"):
				if added[file] == nil {
					added[file] = map[string]bool{}
				}

				added[file][strings.TrimRight(l[1:], " \t\r")] = true
			case strings.HasPrefix(l, "-"):
				if line := strings.TrimRight(l[1:], " \t\r"); strings.TrimSpace(line) != "" {
					removed[file] = append(removed[file], line)
				}
			}
		}

		for f, lines := range removed {
			now, err := Git(repo, "show", into+":"+f)
			if err != nil {
				return false
			}

			have := lineSet(now)

			for _, l := range lines {
				if have[l] && !added[f][l] {
					return false
				}
			}
		}
	}

	return true
}
