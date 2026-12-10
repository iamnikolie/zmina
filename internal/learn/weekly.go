package learn

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/fsx"
)

// The weekly pass: when it is due, what it cost this week, its process, the state it leaves and doctor's look at it. The
// model run, the question and the commands are cmd's.

// RunStale is how long a pass marked running is taken as going; one older is gone.
const RunStale = time.Hour

// LockWaitFor is how long a pass that ran waits for the lock to write what it did: a count holds it for seconds.
const LockWaitFor = 2 * time.Minute

// LockWait takes the learn lock, waiting up to wait for a holder to let it go.
func LockWait(ctx context.Context, c *crew.Crew, wait time.Duration) (func(), bool) {
	deadline := time.Now().Add(wait)

	for {
		if unlock, ok := Lock(c); ok {
			return unlock, true
		}

		if time.Now().After(deadline) {
			return nil, false
		}

		select {
		case <-ctx.Done():
			return nil, false
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// Monday is the Monday of the week now is in, on the clock, as 2006-01-02.
func Monday(now time.Time, loc *time.Location) string {
	local := now.In(loc)

	return local.AddDate(0, 0, -(int(local.Weekday())+6)%7).Format(time.DateOnly)
}

// PassDue says whether the week's pass should start: weekly on, Monday past its time (or later in a week that had
// none), not passed this week, none going, no question of an earlier one unsettled.
func PassDue(c *crew.Crew, st State, now time.Time) bool {
	if !c.Learn.WeeklyOn() || st.Passed == Monday(now, c.Location()) || st.Open != nil {
		return false
	}

	if !st.Running.IsZero() && now.Sub(st.Running) < RunStale {
		return false
	}

	local := now.In(c.Location())
	h, m := c.Learn.RunAt()
	monday, _ := time.ParseInLocation(time.DateOnly, Monday(now, c.Location()), c.Location())

	return !local.Before(time.Date(monday.Year(), monday.Month(), monday.Day(), h, m, 0, 0, c.Location()))
}

// WeekSpend is what the passes cost since Monday, from the carrier's log; a log that does not read is an error,
// never a week that spent nothing.
func WeekSpend(c *crew.Crew, now time.Time) (float64, error) {
	monday, _ := time.ParseInLocation(time.DateOnly, Monday(now, c.Location()), c.Location())

	evs, err := (&events.Log{Path: c.Layout().Events()}).Read(events.Filter{Since: monday})
	if err != nil {
		return 0, fmt.Errorf("the week's spend does not read: %w", err)
	}

	var sum float64

	for _, e := range evs {
		if e.Event == "learn-cost" {
			if v, err := strconv.ParseFloat(strings.TrimPrefix(strings.Fields(e.Detail + " ")[0], "$"), 64); err == nil {
				sum += v
			}
		}
	}

	return sum, nil
}

// SpawnPass starts `zmina learn pass --scheduled` in a process of its own, its output in learn/run.log.
func SpawnPass(c *crew.Crew) {
	exe, err := os.Executable()
	if err != nil || fsxMkdir(Dir(c)) != nil {
		return
	}

	logf, err := os.OpenFile(filepath.Join(Dir(c), "run.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}

	defer func() { _ = logf.Close() }()

	cmd := exec.Command(exe, "--crew", c.Path, "learn", "pass", "--scheduled")
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	if err := cmd.Start(); err == nil {
		_ = cmd.Process.Release()
	}
}

func fsxMkdir(dir string) error { return fsx.MkdirAll(dir, 0o700) }

// PastOf is the candidates offered before, each with the verdict its pick has by now.
func PastOf(st State) []Past {
	out := slices.Clone(st.Past)

	for i := range out {
		for _, p := range st.Picks {
			if p.ID == out[i].ID && p.Verdict != "" {
				out[i].Verdict = p.Verdict
			}
		}
	}

	return out
}

// Said is what a pass came to, for an error that has to say it.
func Said(res Result, err error) string {
	if err != nil {
		return err.Error()
	}

	return res.Said
}

// Result is what a pass did, for the record.
type Result struct {
	All, Risen []Rise
	Open       *Open
	Spent      float64
	Ran        bool
	Said       string
}

// Doctor checks a crew with the weekly pass on: zmina's source found, claude on PATH, the last pass. Each is a level
// and a line.
func Doctor(c *crew.Crew) [][2]string {
	if !c.Learn.WeeklyOn() {
		return nil
	}

	var out [][2]string

	switch {
	case c.Learn.Repo == "":
		out = append(out, [2]string{"fail", "learn.repo is not set: the weekly pass reads zmina's source from a checkout"})
	case !fileExists(filepath.Join(c.Learn.Repo, ".git")):
		out = append(out, [2]string{"fail", "learn.repo " + c.Learn.Repo + " is not a git checkout"})
	default:
		out = append(out, [2]string{"ok", "zmina's source: " + c.Learn.Repo})
	}

	if _, err := exec.LookPath("claude"); err != nil {
		out = append(out, [2]string{"fail", "claude is not on PATH: the weekly pass cannot run"})
	}

	st, err := ReadState(c)

	switch {
	case err != nil:
		out = append(out, [2]string{"fail", err.Error() + ": no pass starts and the beat writes nothing until it reads"})
	case st.LastError != "":
		out = append(out, [2]string{"warn", "the last pass failed: " + st.LastError})
	case st.Passed != "":
		out = append(out, [2]string{"ok", "the last pass: the week of " + st.Passed})
	}

	return out
}

// fileExists is cmd's, copied.
func fileExists(path string) bool {
	_, err := os.Stat(path)

	return err == nil
}
