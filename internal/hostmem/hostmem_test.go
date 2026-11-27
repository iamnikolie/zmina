package hostmem

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMeminfo(t *testing.T) {
	ok := "MemTotal:       16303512 kB\nMemFree:          412000 kB\nMemAvailable:    6123456 kB\n"
	assert.Empty(t, fromMeminfo(strings.NewReader(ok)))

	low := "MemTotal:       16303512 kB\nMemAvailable:     401234 kB\n"
	assert.Equal(t, "MemAvailable 391 MiB of 15.5 GiB", fromMeminfo(strings.NewReader(low)))

	// Over 512 MiB, but under 5% of a big host.
	share := "MemTotal:       67108864 kB\nMemAvailable:    2097152 kB\n"
	assert.Equal(t, "MemAvailable 2.0 GiB of 64.0 GiB", fromMeminfo(strings.NewReader(share)))

	assert.Empty(t, fromMeminfo(strings.NewReader("MemTotal: 100 kB\n")), "no MemAvailable: not told")
	assert.Empty(t, fromMeminfo(strings.NewReader("")))
}

func TestPressure(t *testing.T) {
	calm := "some avg10=3.10 avg60=1.00 avg300=0.20 total=123\nfull avg10=0.50 avg60=0.10 avg300=0.00 total=45\n"
	assert.Empty(t, fromPressure(strings.NewReader(calm)))

	stalled := "some avg10=60.00 avg60=40.00 avg300=9.00 total=123\nfull avg10=31.25 avg60=20.00 avg300=4.00 total=45\n"
	assert.Equal(t, "memory pressure full avg10=31.2%", fromPressure(strings.NewReader(stalled)))
}

func TestLevel(t *testing.T) {
	assert.Empty(t, fromLevel(1))
	assert.Empty(t, fromLevel(2), "a warning is not short")
	assert.Contains(t, fromLevel(4), "critical")
}
