package lesson

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// Origin stays with the candidate through triage. No other crew's tasks,
// filenames, original rationale, conversation or role notes travel with it.
type Origin struct {
	Place   string `json:"place"`
	ID      string `json:"id"`
	Commit  string `json:"commit"`
	Receipt string `json:"receipt"`
}

type Export struct {
	Place   string    `json:"place"`
	ID      string    `json:"id"`
	Commit  string    `json:"commit"`
	Rule    string    `json:"rule"`
	Applies Applies   `json:"applies"`
	Probe   string    `json:"probe,omitempty"`
	At      time.Time `json:"observed"`
}

// Receipt binds the exact rule, source revision and destination. The read
// challenge and observation clock are refreshed when a preview is approved.
func (x Export) Receipt(to, role string) string {
	x.At = time.Time{}
	x.Probe = ""
	raw, _ := json.Marshal([]any{"lesson-share-v1", to, role, x})
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func ValidID(id string) bool { return idRe.MatchString(id) }

func (x Export) Check(c *crew.Crew, place, id, probe string) error {
	if x.Place != place || x.ID != id || !ValidID(id) || probe == "" || x.Probe != probe || !worktree.IsSHA(x.Commit) || (x.Applies != Every && x.Applies != Role) {
		return errors.New("need a verified reusable lesson from the selected crew")
	}
	if len(x.Rule) > 4096 || SameRule(x.Rule) == "" || strings.ContainsFunc(x.Rule, unicode.IsControl) {
		return errors.New("expected a single, bounded instruction line")
	}
	deny, err := Deny(c)
	if err != nil {
		return err
	}
	if len(Scan(x.Rule, deny)) != 0 {
		return errors.New("lesson withheld by the lesson scan")
	}
	return nil
}

// ShareProof checks the actual instruction file and the commit that added
// the line. An MR URL, a mutable working copy or an unrelated mention in
// another file cannot stand in for these. Use local objects exclusively.
func ShareProof(ctx context.Context, c *crew.Crew, l Lesson, place, probe string, now time.Time) (Export, error) {
	x := Export{Place: place, ID: l.ID, Commit: l.Commit, Applies: l.Applies, Rule: l.Rule, At: now, Probe: probe}
	if l.State != Merged || l.Verdict != "applied" || l.Relapsed || l.Landed.IsZero() || l.Landed.After(now) || l.OnProbation(now, c.Lessons.ProbationD()) {
		return Export{}, errors.New("source must be landed, past probation and free of relapse")
	}
	if err := x.Check(c, place, l.ID, probe); err != nil {
		return Export{}, err
	}
	if !filepath.IsLocal(l.Reason) || filepath.Clean(l.Reason) != l.Reason || !strings.HasSuffix(strings.ToLower(l.Reason), ".md") {
		return Export{}, errors.New("missing landed instruction file")
	}
	repo, branch, err := RepoOf(c)
	if err != nil {
		return Export{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, GitTimeout)
	defer cancel()
	read := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", repo, "--literal-pathspecs"}, args...)...)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_REPLACE_OBJECTS=1", "GIT_ALLOW_PROTOCOL="}
		b, err := cmd.Output()
		return strings.TrimSuffix(string(b), "\n"), err
	}
	head, err := read("rev-parse", "--verify", "refs/heads/"+branch+"^{commit}")
	if err != nil || !worktree.IsSHA(head) {
		return Export{}, errors.New("local instruction branch unavailable")
	}
	if _, err := read("merge-base", "--is-ancestor", l.Commit, head); err != nil {
		return Export{}, errors.New("lesson commit absent from local branch")
	}
	diff, err := read("diff-tree", "--root", "--no-commit-id", "-p", "--no-ext-diff", "--no-textconv", l.Commit, "--", l.Reason)
	if err != nil || !instructionLine(diff, l.Rule, true) {
		return Export{}, errors.New("commit does not add the exact rule to its instruction file")
	}
	current, err := read("cat-file", "blob", head+":"+l.Reason)
	if err != nil || !instructionLine(current, l.Rule, false) {
		return Export{}, errors.New("exact rule no longer in the local instruction branch")
	}
	return x, nil
}

func instructionLine(text, rule string, added bool) bool {
	for line := range strings.SplitSeq(text, "\n") {
		if added {
			if !strings.HasPrefix(line, "+") || strings.HasPrefix(line, "+++") {
				continue
			}
			line = line[1:]
		}
		line = strings.TrimSpace(line)
		if line == rule || line == "- "+rule || line == "* "+rule {
			return true
		}
	}
	return false
}

// Receive runs under the destination state lock. Refuse an unreadable
// ledger, a locally dismissed rule, or a duplicate filed another way. A
// repeated receipt reuses its candidate and never manufactures a relapse.
func (s *Store) Receive(x Export, to, role, approve string, now time.Time) (Lesson, bool, error) {
	receipt := x.Receipt(to, role)
	if approve != receipt {
		return Lesson{}, false, errors.New("approval differs from the preview, review the lesson again")
	}
	for _, dir := range []string{filepath.Dir(s.Dir), s.Dir} {
		st, err := os.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return Lesson{}, false, err
		}
		if !st.IsDir() {
			return Lesson{}, false, errors.New("unsafe destination lesson directory")
		}
	}
	all, err := s.all(true)
	if err != nil {
		return Lesson{}, false, err
	}
	var old Lesson
	for _, l := range all {
		if l.Origin != nil && l.Origin.Receipt == receipt {
			old = l
			continue
		}
		if SameRule(l.Rule) == SameRule(x.Rule) {
			return Lesson{}, false, fmt.Errorf("already recorded as %s (%s)", l.ID, l.State)
		}
	}
	if old.ID != "" {
		return old, false, nil
	}
	saved, err := s.Add(Lesson{Rule: x.Rule, Why: "A verified lesson from another crew. Check its local scope before adoption.", Applies: Unsure, Role: role,
		Origin: &Origin{Place: x.Place, ID: x.ID, Commit: x.Commit, Receipt: receipt}}, now)
	return saved, err == nil, err
}
