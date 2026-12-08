package cmd

import (
	"errors"
	"os"
	"runtime"
	"strconv"
	"strings"

	"github.com/iamnikolie/zmina/internal/shift"
)

// procList lists the machine's processes: pid, parent and command line (ps -A, POSIX on macOS and Linux; not to a
// terminal, ps does not cut the command line).
func procList() ([]shift.Proc, error) {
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

// procCwd reads a process's working directory: /proc on Linux, lsof elsewhere.
func procCwd(pid int) (string, error) {
	if runtime.GOOS == "linux" {
		return os.Readlink("/proc/" + strconv.Itoa(pid) + "/cwd")
	}

	out, err := runTool(psTimeout, false, "lsof", "-a", "-p", strconv.Itoa(pid), "-d", "cwd", "-Fn")
	if err != nil {
		return "", err
	}

	return lsofName(string(out))
}

// lsofName is the file name in lsof's -Fn output: the line that starts with n.
func lsofName(out string) (string, error) {
	for line := range strings.SplitSeq(out, "\n") {
		if name, ok := strings.CutPrefix(line, "n"); ok && name != "" {
			return name, nil
		}
	}

	return "", errors.New("lsof named no working directory")
}
