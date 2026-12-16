// Package roleproc reads process information and opens a crew’s tmux client on first use.
package roleproc

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/host"
	"github.com/iamnikolie/zmina/internal/shift"
)

// PSTimeout is the deadline of ps and lsof, which a beat may run for each role it reads: a ps stuck on a dying process
// must not hold the beat or a command for good. A variable, so tests can shorten it.
var PSTimeout = 5 * time.Second

// ProcList lists the machine's processes: pid, parent and command line (ps -A, POSIX on macOS and Linux; not to a
// terminal, ps does not cut the command line).
func ProcList() ([]shift.Proc, error) {
	out, err := host.RunTool(PSTimeout, false, "ps", "-A", "-o", "pid=,ppid=,args=")
	if err != nil {
		return nil, err
	}

	return parseProcs(string(out)), nil
}

// parseProcs reads ps's pid=,ppid=,args= lines; a line that does not read is left out.
func parseProcs(out string) []shift.Proc {
	var procs []shift.Proc

	for line := range strings.SplitSeq(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}

		pid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])

		if err1 != nil || err2 != nil {
			continue
		}

		procs = append(procs, shift.Proc{PID: pid, PPID: ppid, Args: strings.Join(f[2:], " ")})
	}

	return procs
}

// ProcCwds reads the working directories of these processes: /proc on Linux, else one lsof call for all of them. A
// process that ended, or one of another user (whose directory this user may not read; a seat runs as this user), is left
// out.
func ProcCwds(pids []int) (map[int]string, error) {
	out := make(map[int]string, len(pids))

	if runtime.GOOS == "linux" {
		for _, pid := range pids {
			d, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/cwd")

			switch {
			case err == nil:
				out[pid] = d
			case errors.Is(err, fs.ErrNotExist), errors.Is(err, fs.ErrPermission):
			default:
				return nil, err
			}
		}

		return out, nil
	}

	list := make([]string, 0, len(pids))
	for _, pid := range pids {
		list = append(list, strconv.Itoa(pid))
	}

	raw, err := host.RunTool(PSTimeout, false, "lsof", "-a", "-d", "cwd", "-p", strings.Join(list, ","), "-Fn")
	// lsof exits 1 when one of the processes asked for had nothing to list: it ended, or is another user's.
	if exit := (*exec.ExitError)(nil); err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return nil, err
	}

	return lsofCwds(string(raw)), nil
}

// lsofCwds reads lsof's -Fn output: a p<pid> line opens each process, its n<name> line is the directory.
func lsofCwds(raw string) map[int]string {
	out := map[int]string{}
	pid := 0

	for line := range strings.SplitSeq(raw, "\n") {
		switch {
		case strings.HasPrefix(line, "p"):
			pid, _ = strconv.Atoi(line[1:])
		case strings.HasPrefix(line, "n") && pid > 0 && len(line) > 1:
			out[pid] = line[1:]
		}
	}

	return out
}

// self is this zmina's executable, for the hooks the roles it starts run; empty when it cannot be found.
// ProcArgs is a process's command line, as ps shows it.
func ProcArgs(pid int) (string, error) {
	out, err := host.RunTool(PSTimeout, false, "ps", "-o", "args=", "-p", strconv.Itoa(pid))

	return strings.TrimSpace(string(out)), err
}

// ProcParent reads a process's parent pid.
func ProcParent(pid int) (int, error) {
	out, err := host.RunTool(PSTimeout, false, "ps", "-o", "ppid=", "-p", strconv.Itoa(pid))
	if err != nil {
		return 0, err
	}

	return strconv.Atoi(strings.TrimSpace(string(out)))
}

// HasTranscript reports whether a Claude conversation is under a namespace (<namespace>/projects/*/<id>.jsonl). A
// namespace with no projects yet has none of them: a conversation recorded elsewhere is not there either.
var HasTranscript = func(ns, id string) bool {
	if filepath.Base(id) != id {
		return false
	}

	// Each project dir by name, never a glob: a namespace path may hold [ ] * ? as plain characters. A listing or a
	// lookup that fails for any reason but absence is no proof either way: claude is left to say.
	dirs, err := os.ReadDir(filepath.Join(ns, "projects"))
	if err != nil {
		return !errors.Is(err, os.ErrNotExist)
	}

	unsure := false

	for _, d := range dirs {
		dir := filepath.Join(ns, "projects", d.Name())

		// Only a project directory can hold a conversation: a file there (.DS_Store), or a link to one, is skipped. A
		// link that cannot be followed is unknown.
		if !d.IsDir() {
			if d.Type()&fs.ModeSymlink == 0 {
				continue
			}

			fi, err := os.Stat(dir)
			if err == nil && !fi.IsDir() || errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
				continue
			}

			if err != nil {
				unsure = true

				continue
			}
		}

		_, err := os.Stat(filepath.Join(dir, id+".jsonl"))
		if err == nil {
			return true
		}

		if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
			unsure = true
		}
	}

	return unsure
}
