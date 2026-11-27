// Package host reads what the machine itself says: whether it is short of memory (on Linux by MemAvailable, /proc/meminfo, and
// the kernel's memory pressure, /proc/pressure/memory; on macOS by the kernel's pressure level) and when it last woke from sleep
// (macOS). No crew, no state, no clock.
package host

import (
	"bufio"
	"fmt"
	"io"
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

// fromMeminfo reads /proc/meminfo: short when MemAvailable is under availMin or under availShare percent of MemTotal.
func fromMeminfo(r io.Reader) string {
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

			if x, err := strconv.ParseFloat(v, 64); err == nil && x >= pressureFull {
				return fmt.Sprintf("memory pressure full avg10=%.1f%%", x)
			}
		}
	}

	return ""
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
