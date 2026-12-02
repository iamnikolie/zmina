package host

import (
	"os"
	"time"
)

func low() string {
	if f, err := os.Open("/proc/meminfo"); err == nil {
		defer func() { _ = f.Close() }()

		if why := fromMeminfo(f); why != "" {
			return why
		}
	}

	if f, err := os.Open("/proc/pressure/memory"); err == nil {
		defer func() { _ = f.Close() }()

		return fromPressure(f)
	}

	return ""
}

func woke() time.Time { return time.Time{} }
