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

func woke() time.Time {
	tv, err := unix.SysctlTimeval("kern.waketime")
	if err != nil || tv.Sec <= 0 {
		return time.Time{}
	}

	return time.Unix(tv.Sec, int64(tv.Usec)*1000)
}
