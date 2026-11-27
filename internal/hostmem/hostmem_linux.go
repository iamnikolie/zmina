package hostmem

import "os"

func low() string {
	if f, err := os.Open("/proc/meminfo"); err == nil {
		defer f.Close()

		if why := fromMeminfo(f); why != "" {
			return why
		}
	}

	if f, err := os.Open("/proc/pressure/memory"); err == nil {
		defer f.Close()

		return fromPressure(f)
	}

	return ""
}
