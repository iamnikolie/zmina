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

func figures() Memory {
	var m Memory

	if f, err := os.Open("/proc/meminfo"); err == nil {
		kb := meminfo(f)
		_ = f.Close()

		m.Avail, m.Total = kb["MemAvailable"], kb["MemTotal"]
	}

	if f, err := os.Open("/proc/pressure/memory"); err == nil {
		if x, ok := fullAvg10(f); ok {
			m.Full = &x
		}

		_ = f.Close()
	}

	return m
}

func rss(pid int) (int64, bool) { return treeRSS(os.DirFS("/proc"), pid) }

func woke() time.Time { return time.Time{} }
