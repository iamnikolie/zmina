package host

import (
	"time"

	"golang.org/x/sys/unix"
)

func low() string {
	level, err := unix.SysctlUint32("kern.memorystatus_vm_pressure_level")
	if err != nil {
		return ""
	}

	return fromLevel(level)
}

func figures() Memory {
	level, err := unix.SysctlUint32("kern.memorystatus_vm_pressure_level")
	if err != nil {
		return Memory{}
	}

	return Memory{Level: level}
}

// rss is not told on macOS: no /proc, and the seat rule there reads the pressure level only.
func rss(int) (int64, bool) { return 0, false }

func woke() time.Time {
	tv, err := unix.SysctlTimeval("kern.waketime")
	if err != nil || tv.Sec <= 0 {
		return time.Time{}
	}

	return time.Unix(tv.Sec, int64(tv.Usec)*1000)
}
