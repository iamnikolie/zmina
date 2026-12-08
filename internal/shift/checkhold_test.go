package shift

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/task"
)

// procsOf makes the shift see these processes, each in its working directory (cwd by pid; one not there has ended).
func procsOf(f fix, procs *[]Proc, cwd map[int]string) {
	f.s.Procs = func() ([]Proc, error) { return *procs, nil }
	f.s.Cwds = func(pids []int) (map[int]string, error) {
		out := map[int]string{}
		for _, pid := range pids {
			if d, ok := cwd[pid]; ok {
				out[pid] = d
			}
		}

		return out, nil
	}
}

// A role whose check waits for the server's turn under its own pane looks idle on its screen; it is not released while
// the check runs, and it is once the check is over.
func TestReleaseWaitsForACheckUnderThePane(t *testing.T) {
	f := releasing(t, "")
	f.tk.list = []task.Task{{ID: "T-1", Role: "designer", State: task.Open, Title: "draw the logo"}}
	pane := f.tm.up["designer"]
	procs := []Proc{
		{PID: pane, PPID: 1, Args: "claude"},
		{PID: 5001, PPID: pane, Args: "/bin/zsh -c remote-verify verify-changed BASE=abc"},
		{PID: 5002, PPID: 5001, Args: "/bin/bash /home/alex/.zmina/bin/remote-verify verify-changed BASE=abc"},
	}
	procsOf(f, &procs, nil)

	f.s.Tick()
	assert.True(t, f.tm.Has("designer"), "its check runs")
	assert.True(t, f.s.State.Role("designer").Releasing.IsZero(), "not asked to park")
	assert.Empty(t, f.tm.typed["designer"])

	procs = procs[:1] // the check is over
	*f.now = f.now.Add(time.Minute)
	f.s.Tick()
	assert.False(t, f.s.State.Role("designer").Releasing.IsZero(), "released once the check is over")
}

// A Codex seat on the shared transport runs its commands under the App Server daemon, not its pane: a review's check
// waiting for the machine's test turn in the reviewed task's worktree keeps the reviewer from being released.
func TestReleaseWaitsForAReviewsCheckInTheReviewedWorktree(t *testing.T) {
	f := releasing(t, "")
	wt := t.TempDir()
	f.tk.list = []task.Task{
		{ID: "T-1", Role: "harvester", State: task.Waiting, Worktree: wt},
		{ID: "T-2", Role: "designer", State: task.Open, Review: &task.Review{Of: "T-1", Round: 1}},
	}
	procs := []Proc{
		{PID: 7000, PPID: 1, Args: "codex app-server"},
		{PID: 7001, PPID: 7000, Args: "/bin/zsh -lc make verify"},
		{PID: 7002, PPID: 7001, Args: "/home/alex/.cache/go-build/ab/testturn go test -race ./..."},
	}
	procsOf(f, &procs, map[int]string{7001: wt, 7002: filepath.Join(wt, ".")})

	f.s.Tick()
	assert.True(t, f.tm.Has("designer"))
	assert.True(t, f.s.State.Role("designer").Releasing.IsZero(), "the review's check waits for its turn")

	// A check elsewhere is none of its own: it is released as before.
	procsOf(f, &procs, map[int]string{7001: t.TempDir(), 7002: t.TempDir()})
	f.s.Tick()
	assert.False(t, f.s.State.Role("designer").Releasing.IsZero(), "asked to park")
}

// A check that starts while the role is being released calls the release off: the role is not put down under it.
func TestACheckCallsAReleaseOff(t *testing.T) {
	f := releasing(t, "")
	wt := t.TempDir()
	f.tk.list = []task.Task{{ID: "T-1", Role: "designer", State: task.Open, Worktree: wt}}
	var procs []Proc
	procsOf(f, &procs, map[int]string{8001: wt})

	f.s.Tick()
	require.False(t, f.s.State.Role("designer").Releasing.IsZero())

	procs = []Proc{{PID: 8001, PPID: 1, Args: "zmina --crew /home/alex/.zmina/crew.yaml task done T-1"}}
	*f.now = f.now.Add(releaseWait)
	f.s.Tick()
	assert.True(t, f.tm.Has("designer"), "not put down under its check")
	assert.True(t, f.s.State.Role("designer").Releasing.IsZero())
	assert.True(t, f.ev.has("designer", "release-off"))
	assert.Empty(t, f.lt.list, "nothing parked")
}

// A role with no task goes down at once as before, whatever runs under its pane.
func TestReleaseWithoutTasksIgnoresChecks(t *testing.T) {
	f := releasing(t, "")
	pane := f.tm.up["designer"]
	procs := []Proc{{PID: 5002, PPID: pane, Args: "bash remote-verify verify"}}
	procsOf(f, &procs, nil)

	f.s.Tick()
	assert.False(t, f.tm.Has("designer"))
	assert.Contains(t, f.s.State.Notes, "released designer after 31m idle")
}

// Processes that cannot be read keep the seat: a check may run.
func TestReleaseHoldsWhenProcessesCannotBeRead(t *testing.T) {
	f := releasing(t, "")
	wt := t.TempDir()
	f.tk.list = []task.Task{{ID: "T-1", Role: "designer", State: task.Open, Worktree: wt}}
	f.s.Procs = func() ([]Proc, error) { return nil, errors.New("ps timed out") }

	f.s.Tick()
	assert.True(t, f.tm.Has("designer"))
	assert.True(t, f.s.State.Role("designer").Releasing.IsZero())

	// A check elsewhere whose directory cannot be read holds as well; the directories are read once, for the checks only.
	var asked [][]int
	f.s.Procs = func() ([]Proc, error) {
		return []Proc{{PID: 9001, PPID: 1, Args: "bash remote-verify verify"}, {PID: 9002, PPID: 1, Args: "vim notes"}}, nil
	}
	f.s.Cwds = func(pids []int) (map[int]string, error) {
		asked = append(asked, pids)

		return nil, errors.New("lsof failed")
	}

	f.s.Tick()
	assert.True(t, f.s.State.Role("designer").Releasing.IsZero())
	assert.Equal(t, [][]int{{9001}}, asked)
}

func TestIsCheck(t *testing.T) {
	for args, want := range map[string]bool{
		"/bin/bash /home/alex/.zmina/bin/remote-verify verify":   true,
		"remote-verify verify-changed BASE=abc":                  true,
		"/tmp/go-build123/b001/exe/testturn go test ./...":       true,
		"/bin/sh /home/alex/.zmina/bin/done-check":               true,
		"go run ./tools/verifychanged -base abc":                 true,
		"lockf -k /tmp/zmina-test-turn.1 sleep 5":                true,
		"flock -w 1800 /tmp/ztest-test-turn.1":                   true,
		"/usr/local/bin/zmina --crew /a/crew.yaml task done T-1": true,
		"zmina task show T-1":                                    false,
		"zmina done":                                             false,
		"go test ./internal/shift -run TestIsCheck":              false,
		"/bin/zsh -lc git status":                                false,
		"vim internal/shift/remote-verify.md":                    false,
		"codex app-server --listen unix:///tmp/codex.sock":       false,
	} {
		assert.Equal(t, want, isCheck(args), args)
	}
}

func TestWithinAndDescends(t *testing.T) {
	assert.True(t, inDir("/w/a", "/w/a"))
	assert.True(t, inDir("/w/a", "/w/a/cmd"))
	assert.False(t, inDir("/w/a", "/w/ab"))
	assert.False(t, inDir("/w/a", "/w"))

	parent := map[int]int{10: 1, 11: 10, 12: 11, 20: 20}
	assert.True(t, descends(parent, 12, 10))
	assert.True(t, descends(parent, 10, 10))
	assert.False(t, descends(parent, 12, 11+100))
	assert.False(t, descends(parent, 20, 10), "a loop ends")
}
