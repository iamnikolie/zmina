package hostmem

import "golang.org/x/sys/unix"

func low() string {
	level, err := unix.SysctlUint32("kern.memorystatus_vm_pressure_level")
	if err != nil {
		return ""
	}

	return fromLevel(level)
}
