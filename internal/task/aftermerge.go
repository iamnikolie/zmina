package task

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/donecheck"
)

// The span after the merge (or the deploy) a check after merge waits by default, and the most it may wait.
const (
	DefaultAfterMergeWindow = 24 * time.Hour
	MaxAfterMergeWindow     = 30 * 24 * time.Hour
)

// AfterMerge is a check the ticker runs once, with no model, a while after the task's branch is merged into its base (or after a
// named deploy that follows the merge): the author's word that the change held, measured (a log count, a curl, a metric), not that
// it merged. It runs in the task's repository. A failure makes a new task for the same role, linked to this one (FollowUp,
// Task.AfterMergeOf).
type AfterMerge struct {
	// Check is what runs: Run, Timeout and EnvFaultRC as a done check has them (Commit means nothing here).
	Check donecheck.Spec `json:"check"`
	// Window is how long after the merge, or the deploy, it runs: a span such as 24h, 90m or 2d; empty is 24h.
	Window string `json:"window,omitempty"`
	// Deploy names a deploy the window waits for (zmina deployed <name>): the first one marked after the merge starts it.
	Deploy string `json:"deploy,omitempty"`
	// By set it, at Set.
	By  string    `json:"by"`
	Set time.Time `json:"set"`

	// Head is the branch's head as the ticker last saw it, so that a merge is still known once the branch is deleted.
	Head string `json:"head,omitempty"`
	// Merged is when the ticker first found the head in the base; Deployed when it found the deploy marked after that.
	Merged   time.Time `json:"merged,omitzero"`
	Deployed time.Time `json:"deployed,omitzero"`
	// Ran is the run, once it ran; FollowUp the task a failed run made.
	Ran      *donecheck.Result `json:"ran,omitempty"`
	FollowUp string            `json:"follow_up,omitempty"`
	// Ended says why it will never run, when it will not: the task was dropped.
	Ended string `json:"ended,omitempty"`
}

// Pending reports whether the check is still to run.
func (a *AfterMerge) Pending() bool { return a != nil && a.Ran == nil && a.Ended == "" }

// Span is the window as a duration; the default for one that is empty or does not read.
func (a AfterMerge) Span() time.Duration {
	d, err := ParseWindow(a.Window)
	if err != nil || a.Window == "" {
		return DefaultAfterMergeWindow
	}

	return d
}

// Start is when the window began: the deploy, for a check that waits for one, else the merge; zero while it has not.
func (a AfterMerge) Start() time.Time {
	if a.Deploy != "" {
		return a.Deployed
	}

	return a.Merged
}

// Due is when it runs; zero while the window has not begun.
func (a AfterMerge) Due() time.Time {
	if s := a.Start(); !s.IsZero() {
		return s.Add(a.Span())
	}

	return time.Time{}
}

// State is the check in a few words: `waits for the merge`, `due 28 Nov 14:00`, `passed`, `failed: exit 1, T-9`.
func (a AfterMerge) State(loc *time.Location) string {
	switch {
	case a.Ended != "":
		return "will not run: " + a.Ended
	case a.Ran != nil && a.Ran.Passed():
		return "passed " + a.Ran.At.In(loc).Format("2 Jan 15:04")
	case a.Ran != nil && a.Ran.Environment():
		return "could not run: " + a.Ran.Fault()
	case a.Ran != nil:
		out := "failed: " + a.Ran.Failure(a.Check.Limit())
		if a.FollowUp != "" {
			out += ", " + a.FollowUp
		}

		return out
	case a.Merged.IsZero():
		return "waits for the merge"
	case a.Deploy != "" && a.Deployed.IsZero():
		return "merged, waits for the deploy " + a.Deploy
	}

	return "due " + a.Due().In(loc).Format("2 Jan 15:04")
}

// ParseWindow reads a window: a Go span (90m, 24h) or a number of days (2d), 0 to MaxAfterMergeWindow; empty is the default.
func ParseWindow(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return DefaultAfterMergeWindow, nil
	}

	var (
		d   time.Duration
		err error
	)

	if days, ok := strings.CutSuffix(s, "d"); ok {
		var n int
		if n, err = strconv.Atoi(days); err == nil {
			d = time.Duration(n) * 24 * time.Hour
		}
	} else {
		d, err = time.ParseDuration(s)
	}

	switch {
	case err != nil || d < 0:
		return 0, fmt.Errorf("window %q: a span such as 24h, 90m or 2d", s)
	case d > MaxAfterMergeWindow:
		return 0, fmt.Errorf("window %q: at most %s", s, donecheck.Span(MaxAfterMergeWindow))
	}

	return d, nil
}

// Validate reports what is wrong with a check after merge before it is set: its command, timeout and window, and its deploy name.
func (a AfterMerge) Validate() error {
	if a.Check.Commit {
		return errors.New("a check after merge asks for no commit: the merge is what it waits for")
	}

	if err := a.Check.Validate(); err != nil {
		return err
	}

	if _, err := ParseWindow(a.Window); err != nil {
		return err
	}

	return ValidDeploy(a.Deploy)
}

// ValidDeploy reports what is wrong with a deploy's name: a word of letters, digits, dot, dash and underscore, at most 64; empty is none.
func ValidDeploy(name string) error {
	if len(name) > 64 {
		return errors.New("a deploy's name is at most 64 characters")
	}

	for _, r := range name {
		if !deployRune(r) {
			return fmt.Errorf("deploy %q: a name of letters, digits, dot, dash and underscore", name)
		}
	}

	return nil
}

// deployRune reports whether r may be in a deploy's name.
func deployRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-", r)
}
