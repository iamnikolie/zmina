package shift

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
)

// Proc is a process on the machine as ps lists it: its pid, its parent's and its command line.
type Proc struct {
	PID  int
	PPID int
	Args string
}

// checkWords are the programs that run a check or wait for its turn: the server's check (remote-verify), the machine's test
// turn (tools/testturn, which make test and make verify run under), the crew's done check and verifychanged. Matched by
// a word's base name, so a script run by its shell (bash …/remote-verify verify) counts as well.
var checkWords = []string{"remote-verify", "testturn", "done-check", "verifychanged"}

// isCheck reports whether a command line runs a check or waits for the machine's test turn: one of checkWords, a lock
// tool on a turn's slot file (flock or lockf on …-test-turn.<n>), or zmina task done, which takes the turn for the done
// check it runs.
func isCheck(args string) bool {
	words := strings.Fields(args)
	for i, w := range words {
		base := filepath.Base(w)
		if slices.Contains(checkWords, base) || strings.Contains(base, "-test-turn") {
			return true
		}

		if base == "zmina" {
			rest := words[i+1:]
			if j := slices.Index(rest, "task"); j >= 0 && slices.Contains(rest[j+1:], "done") {
				return true
			}
		}
	}

	return false
}

// checkRuns names a check that runs for a role holding tasks (mine), empty when there is none: a process that runs a
// check or waits for its turn (isCheck), under the role's pane or in a directory of one of its tasks (checkDirs). A Codex
// seat on the shared transport runs its commands under the App Server daemon, not its pane: for such a seat the
// directory is what ties a check to it. Such a role looks idle on its screen while the check waits, minutes at a time,
// for the machine's or the server's turn; putting it down kills the check. The processes are listed once, and only the
// checks among them have their directories read, in one call. When they cannot be read the answer is the safe one: a
// check may run. Without Procs nothing is seen.
func (s *Shift) checkRuns(name string, mine []task.Task) string {
	if s.Procs == nil || len(mine) == 0 {
		return ""
	}

	procs, err := s.Procs()
	if err != nil {
		return "processes unreadable: " + err.Error()
	}

	pane := 0
	if p, err := s.probe(name); err == nil && p.State == tmux.Up {
		pane = p.PID
	}

	parent := make(map[int]int, len(procs))
	for _, p := range procs {
		parent[p.PID] = p.PPID
	}

	var checks []Proc

	for _, p := range procs {
		if !isCheck(p.Args) {
			continue
		}

		if pane > 1 && descends(parent, p.PID, pane) {
			return "pid " + strconv.Itoa(p.PID) + " under its pane: " + p.Args
		}

		checks = append(checks, p)
	}

	dirs := s.checkDirs(mine)
	if len(checks) == 0 || len(dirs) == 0 || s.Cwds == nil {
		return ""
	}

	pids := make([]int, 0, len(checks))
	for _, p := range checks {
		pids = append(pids, p.PID)
	}

	cwds, err := s.Cwds(pids)
	if err != nil {
		return "working directories of checks unreadable: " + err.Error()
	}

	for _, p := range checks {
		cwd, ok := cwds[p.PID]
		if !ok {
			continue // it ended meanwhile
		}

		if real, err := filepath.EvalSymlinks(cwd); err == nil {
			cwd = real
		}

		if slices.ContainsFunc(dirs, func(d string) bool { return inDir(d, cwd) }) {
			return "pid " + strconv.Itoa(p.PID) + " in " + cwd + ": " + p.Args
		}
	}

	return ""
}

// checkDirs are the directories a role's tasks are worked in, where a check of theirs runs: each task's worktree, else its
// repository, and for a review the worktree of the task it reviews (a review has none of its own).
func (s *Shift) checkDirs(mine []task.Task) []string {
	var dirs []string

	add := func(d string) {
		if d == "" {
			return
		}

		d = filepath.Clean(d)
		if real, err := filepath.EvalSymlinks(d); err == nil {
			d = real
		}

		if !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}

	for _, t := range mine {
		if t.Worktree != "" {
			add(t.Worktree)
		} else {
			add(t.Repo)
		}

		if t.Review != nil && t.Review.Of != "" && s.Tasks != nil {
			if of, err := s.Tasks.Get(t.Review.Of); err == nil {
				add(of.Worktree)
			}
		}
	}

	return dirs
}

// inDir reports whether path p is dir or under it.
func inDir(dir, p string) bool {
	rel, err := filepath.Rel(dir, filepath.Clean(p))

	return err == nil && filepath.IsLocal(rel)
}

// descends reports whether pid is top or under it, by the parents in parent.
func descends(parent map[int]int, pid, top int) bool {
	for i := 0; i < ancestorsMax && pid > 1; i++ {
		if pid == top {
			return true
		}

		next, ok := parent[pid]
		if !ok || next == pid {
			return false
		}

		pid = next
	}

	return false
}
