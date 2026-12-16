package clitest

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/stretchr/testify/require"
)

const (
	// reviewSeats are the roles of the crews these tests run the loop in; every one is down until zmina starts it. A review
	// goes to the other model family than its author's: dev runs claude, reviewer and dev2 name a model of the other family.
	ReviewSeats = "  dev: {}\n  dev2: {model: gpt-6}\n  reviewer: {model: gpt-6}\n"
	// reviewRoutes names reviewer for a first review and dev2 for a later one (dev for work of dev2's family); the pool is
	// the two developers.
	ReviewRoutes = "routes:\n  - review: {first: reviewer, again: [dev2, dev]}\n  - pool: {seats: [dev, dev2]}\n"
)

// ReviewCrew is a crew with an api repo and the review loop on (or off, with key ""): key is the lines put with the roles.
func ReviewCrew(t *testing.T, seats, key string) string {
	t.Helper()

	return ReviewCrewRoutes(t, seats, ReviewRoutes, key)
}

// ReviewCrewRoutes is reviewCrew with routes of its own.
func ReviewCrewRoutes(t *testing.T, seats, routes, key string) string {
	t.Helper()

	file := Crew(t, seats+routes+key)

	repo := filepath.Join(filepath.Dir(file), "api")
	require.NoError(t, os.MkdirAll(repo, 0o700))
	testgit.Run(t, repo, "init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "a"), []byte("a"), 0o600))
	testgit.Run(t, repo, "add", ".")
	testgit.Run(t, repo, "commit", "-q", "-m", "a")

	return file
}

// As runs what follows as a role of the crew (a session's $ZMINA_ROLE); "" is the owner's hand.
func As(t *testing.T, role string) { t.Helper(); t.Setenv("ZMINA_ROLE", role) }

// WorkTask records a task for role with a worktree and a commit in it, as the owner's hand, and returns its id.
func WorkTask(t *testing.T, file, role string) string {
	t.Helper()

	As(t, "")

	out, _, err := Zm(t, file, "task", "new", role, "--repo", "api", "--worktree", "fix the login form")
	require.NoError(t, err)

	id := strings.Fields(out)[0]
	Commit(t, strings.Fields(strings.SplitN(out, "worktree ", 2)[1])[0], "work-"+id)

	return id
}

// CloseAs closes a task as a role, as its session does, and returns what the command said.
func CloseAs(t *testing.T, file, role, id string, args ...string) string {
	t.Helper()

	As(t, role)
	SaveHandoff(t, file, id, args)

	out, errOut, err := Zm(t, file, append([]string{"task", "done", id}, args...)...)
	require.NoError(t, err, errOut)
	As(t, "")

	return out
}

// TestHandoff is the result a test's role saves before it closes a step of a work.
const TestHandoff = `{"summary":"done","done":"the change","remaining":"nothing","open_questions":"none","artifacts":"the branch","next_step":"none"}`

// SaveHandoff saves the handoff a step of a work closes with, as its role would, unless the close brings its own (--result,
// a review's --verdict, a verify's --findings, --force) or the task is no step or has one saved already.
func SaveHandoff(t *testing.T, file, id string, args []string) {
	t.Helper()

	for _, a := range args {
		if a == "--result" || a == "--verdict" || a == "--findings" || a == "--force" || strings.HasPrefix(a, "--result=") ||
			strings.HasPrefix(a, "--verdict=") {
			return
		}
	}

	tk, err := cli.TaskStore(MustCrew(t, file)).Get(id)
	if err != nil || len(tk.Works) == 0 || tk.Result != nil || tk.Review != nil || tk.Verify != nil || !tk.State.Active() {
		return
	}

	path := HandoffFile(t, file, id)

	_, errOut, err := Zm(t, file, "task", "result", id, "--file", path)
	require.NoError(t, err, errOut)
}

// ReadTask is task id of the crew in file.
func ReadTask(t *testing.T, file, id string) task.Task {
	t.Helper()

	got, err := cli.TaskStore(MustCrew(t, file)).Get(id)
	require.NoError(t, err)

	return got
}

// TaskCount is how many tasks the crew in file has.
func TaskCount(t *testing.T, file string) int {
	t.Helper()

	all, err := cli.TaskStore(MustCrew(t, file)).All()
	require.NoError(t, err)

	return len(all)
}

// DispatcherLines are what waits for the dispatcher: signals and notes, as written.
func DispatcherLines(t *testing.T, file string) []string {
	t.Helper()

	a := Wired(&cli.App{Out: io.Discard, Err: io.Discard, CrewFile: file})

	var out []string

	require.NoError(t, a.ReadState(func(s *shift.Shift) error {
		for _, sig := range s.State.Signals {
			out = append(out, shift.SignalBody(sig))
		}

		out = append(out, s.State.Notes...)

		return nil
	}))

	return out
}

// IsUp reports whether role is up in the state of the crew in file.
func IsUp(t *testing.T, file, role string) bool {
	t.Helper()

	a := Wired(&cli.App{Out: io.Discard, Err: io.Discard, CrewFile: file})

	var up bool

	require.NoError(t, a.ReadState(func(s *shift.Shift) error {
		p, err := s.Tmux.Probe(role)
		up = p.State == tmux.Up

		return err
	}))

	return up
}

// beat runs the ticker's review step and returns what it printed.
func ReviewBeatOutput(t *testing.T, file string) string {
	t.Helper()

	var out bytes.Buffer

	a := Wired(&cli.App{Out: &out, Err: &out, CrewFile: file})
	a.Beat("review", time.Now())

	return out.String()
}

// HandoffFile is a handoff in the shape of task id's role, every section said, written to a file.
func HandoffFile(t *testing.T, file, id string) string {
	t.Helper()

	c := MustCrew(t, file)
	body := TestHandoff

	tk, err := cli.TaskStore(c).Get(id)
	require.NoError(t, err)

	if r, err := c.Role(strings.SplitN(tk.Role, "#", 2)[0]); err == nil {
		values := map[string]string{}
		for _, sec := range c.HandoffFor(r).Sections {
			values[sec.Name] = "done"
		}

		raw, err := json.Marshal(values)
		require.NoError(t, err)

		body = string(raw)
	}

	path := filepath.Join(t.TempDir(), "handoff.json")
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))

	return path
}

// EventsNamed are the events of the crew in file named name.
func EventsNamed(t *testing.T, file, name string) []events.Event {
	t.Helper()

	all, err := cli.EventLog(MustCrew(t, file)).Read(events.Filter{})
	require.NoError(t, err)

	var out []events.Event

	for _, e := range all {
		if e.Event == name {
			out = append(out, e)
		}
	}

	return out
}

// Commit commits a new file in a worktree, so the task has a commit beyond its base.
func Commit(t *testing.T, wt, name string) string {
	t.Helper()

	require.NoError(t, os.WriteFile(filepath.Join(wt, name), []byte(name), 0o600))
	testgit.Run(t, wt, "add", ".")
	testgit.Run(t, wt, "commit", "-q", "-m", name)

	return testgit.Run(t, wt, "rev-parse", "HEAD")
}

// CountIn is how many lines of a queue hold part.
func CountIn(lines []string, part string) int {
	n := 0

	for _, l := range lines {
		if strings.Contains(l, part) {
			n++
		}
	}

	return n
}

// ResultFile writes a result of one section and returns its path.
func ResultFile(t *testing.T) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), "result.json")
	require.NoError(t, os.WriteFile(p, []byte(`{"summary":"it is done"}`), 0o600))

	return p
}
