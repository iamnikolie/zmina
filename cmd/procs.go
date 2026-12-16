package cmd

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"

	"github.com/iamnikolie/zmina/internal/shift"
)

// ProcList lists the machine's processes: pid, parent and command line (ps -A, POSIX on macOS and Linux; not to a
// terminal, ps does not cut the command line).
func ProcList() ([]shift.Proc, error) {
	out, err := runTool(psTimeout, false, "ps", "-A", "-o", "pid=,ppid=,args=")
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

	raw, err := runTool(psTimeout, false, "lsof", "-a", "-d", "cwd", "-p", strings.Join(list, ","), "-Fn")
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
