package turn

import (
	"bytes"
	"fmt"
	"os"
	"strconv"
)

// startTime is when pid started, in clock ticks after boot: field 22 of /proc/<pid>/stat (a zombie's too).
func startTime(pid int) (int64, error) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, err
	}

	// The command name, field 2, is in parentheses and may hold spaces or ')': the fields after it follow the last ')'.
	_, after, ok := bytes.CutLast(b, []byte(")"))
	if !ok {
		return 0, fmt.Errorf("/proc/%d/stat: no command name", pid)
	}

	f := bytes.Fields(after)
	if len(f) < 20 {
		return 0, fmt.Errorf("/proc/%d/stat: %d fields after the command name", pid, len(f))
	}

	return strconv.ParseInt(string(f[19]), 10, 64)
}
