// Package host reads what the machine itself says: whether it is short of memory (on Linux by MemAvailable, /proc/meminfo, and
// the kernel's memory pressure, /proc/pressure/memory; on macOS by the kernel's pressure level), the same as figures, the
// resident memory of a process and every process under it (Linux), and when it last woke from sleep (macOS). No crew, no
// state, no clock.
package host

import (
	"bufio"
	"fmt"
	"io"
	"io/fs"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	// availMin is the least MemAvailable, in KiB, a host may have; availShare the least share of MemTotal (in percent).
	availMin   = 512 << 10
	availShare = 5
	// pressureFull is the share of the last ten seconds (avg10, percent) every task stalled on memory past which it is short.
	pressureFull = 10.0
)

// MemoryLow says why the host is short of memory now, empty when it is not or cannot be told.
func MemoryLow() string { return low() }

// Woke is when the machine last woke from sleep; zero when it never slept since its boot, or it cannot be told (Linux).
func Woke() time.Time { return woke() }

// Memory is what the host says of its memory now, as figures; a figure it does not give stays zero (nil for Full).
type Memory struct {
	// OS is the system the build runs on ("linux", "darwin", ...).
	OS string
	// Avail and Total are MemAvailable and MemTotal in KiB (Linux, /proc/meminfo).
	Avail int64
	Total int64
	// Full is the full line's avg10 of /proc/pressure/memory in percent (Linux): the share of the last ten seconds every task
	// stalled on memory.
	Full *float64
	// Level is macOS's kern.memorystatus_vm_pressure_level: 1 normal, 2 warning, 4 critical.
	Level uint32
}

// Figures is the host's memory now, as figures.
func Figures() Memory {
	m := figures()
	m.OS = runtime.GOOS

	return m
}

// RSS is the resident memory, in KiB, of the process pid and every process under it; false when the host cannot tell (no
// /proc: not Linux) or the process is gone.
func RSS(pid int) (int64, bool) { return rss(pid) }

// meminfo is /proc/meminfo's figures by name, in KiB.
func meminfo(r io.Reader) map[string]int64 {
	kb := map[string]int64{}

	sc := bufio.NewScanner(r)
	for sc.Scan() {
		name, rest, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}

		f := strings.Fields(rest)
		if len(f) == 0 {
			continue
		}

		if n, err := strconv.ParseInt(f[0], 10, 64); err == nil {
			kb[name] = n
		}
	}

	return kb
}

// fromMeminfo reads /proc/meminfo: short when MemAvailable is under availMin or under availShare percent of MemTotal.
func fromMeminfo(r io.Reader) string {
	kb := meminfo(r)

	avail, ok := kb["MemAvailable"]
	total := kb["MemTotal"]

	if !ok || total <= 0 {
		return ""
	}

	if avail < availMin || avail*100 < total*availShare {
		return fmt.Sprintf("MemAvailable %s of %s", size(avail), size(total))
	}

	return ""
}

// fromPressure reads /proc/pressure/memory: short when the full line's avg10 is at pressureFull or over.
func fromPressure(r io.Reader) string {
	if x, ok := fullAvg10(r); ok && x >= pressureFull {
		return fmt.Sprintf("memory pressure full avg10=%.1f%%", x)
	}

	return ""
}

// fullAvg10 is the avg10 of /proc/pressure/memory's full line, in percent; false when there is none.
func fullAvg10(r io.Reader) (float64, bool) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 2 || f[0] != "full" {
			continue
		}

		for _, kv := range f[1:] {
			v, ok := strings.CutPrefix(kv, "avg10=")
			if !ok {
				continue
			}

			if x, err := strconv.ParseFloat(v, 64); err == nil {
				return x, true
			}
		}
	}

	return 0, false
}

// treeRSS is the resident memory, in KiB, of pid and every process under it, read from a /proc (proc): each process's parent
// from its stat, its VmRSS from its status (a kernel thread has none: nothing). False when pid itself is not there.
func treeRSS(proc fs.FS, pid int) (int64, bool) {
	entries, err := fs.ReadDir(proc, ".")
	if err != nil {
		return 0, false
	}

	children := map[int][]int{}
	seen := false

	for _, e := range entries {
		p, err := strconv.Atoi(e.Name())
		if err != nil || !e.IsDir() {
			continue
		}

		seen = seen || p == pid

		raw, err := fs.ReadFile(proc, e.Name()+"/stat")
		if err != nil {
			continue
		}

		if parent, ok := parentOf(string(raw)); ok {
			children[parent] = append(children[parent], p)
		}
	}

	if !seen {
		return 0, false
	}

	var total int64

	for todo, done := []int{pid}, map[int]bool{}; len(todo) > 0; {
		p := todo[0]
		todo = todo[1:]

		if done[p] {
			continue
		}

		done[p] = true
		todo = append(todo, children[p]...)

		if raw, err := fs.ReadFile(proc, strconv.Itoa(p)+"/status"); err == nil {
			total += vmRSS(string(raw))
		}
	}

	return total, true
}

// parentOf is the parent's pid in a /proc/<pid>/stat line: the fourth field, counted after the command's closing parenthesis
// (the command may hold spaces and parentheses itself).
func parentOf(stat string) (int, bool) {
	i := strings.LastIndexByte(stat, ')')
	if i < 0 {
		return 0, false
	}

	f := strings.Fields(stat[i+1:])
	if len(f) < 2 {
		return 0, false
	}

	p, err := strconv.Atoi(f[1])

	return p, err == nil
}

// vmRSS is the VmRSS line of a /proc/<pid>/status, in KiB; 0 when it has none.
func vmRSS(status string) int64 {
	for line := range strings.Lines(status) {
		rest, ok := strings.CutPrefix(line, "VmRSS:")
		if !ok {
			continue
		}

		if f := strings.Fields(rest); len(f) > 0 {
			if n, err := strconv.ParseInt(f[0], 10, 64); err == nil {
				return n
			}
		}
	}

	return 0
}

// fromLevel reads macOS's kern.memorystatus_vm_pressure_level: 1 normal, 2 warning, 4 critical. Only critical is short.
func fromLevel(level uint32) string {
	if level >= 4 {
		return "memory pressure critical (kern.memorystatus_vm_pressure_level " + strconv.FormatUint(uint64(level), 10) + ")"
	}

	return ""
}

func size(kb int64) string {
	if kb >= 1<<20 {
		return fmt.Sprintf("%.1f GiB", float64(kb)/(1<<20))
	}

	return fmt.Sprintf("%d MiB", kb>>10)
}
