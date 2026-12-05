package host

import (
	"strings"
	"testing"
	"testing/fstest"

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

func TestFullAvg10(t *testing.T) {
	x, ok := fullAvg10(strings.NewReader("some avg10=3.10 avg60=1.00 avg300=0.20 total=123\nfull avg10=0.50 avg60=0.10 avg300=0.00 total=45\n"))
	assert.True(t, ok)
	assert.InDelta(t, 0.5, x, 1e-9)

	_, ok = fullAvg10(strings.NewReader("some avg10=3.10 avg60=1.00 avg300=0.20 total=123\n"))
	assert.False(t, ok, "no full line: not told")
}

func TestMeminfoFigures(t *testing.T) {
	kb := meminfo(strings.NewReader("MemTotal:       16303512 kB\nMemAvailable:    6123456 kB\nbad line\nHugePages_Total:       0\n"))
	assert.Equal(t, int64(6123456), kb["MemAvailable"])
	assert.Equal(t, int64(16303512), kb["MemTotal"])
	assert.Equal(t, int64(0), kb["HugePages_Total"])
}

// TestTreeRSS sums a process and every one under it, from a /proc of fixtures: 10 runs 11 (whose command holds a space and
// parentheses) and 12, 11 runs 13; 20 is apart; 14 is a kernel thread with no VmRSS.
func TestTreeRSS(t *testing.T) {
	proc := fstest.MapFS{
		"10/stat":   {Data: []byte("10 (claude) S 1 10 10 0")},
		"10/status": {Data: []byte("Name:\tclaude\nVmRSS:\t  400000 kB\n")},
		"11/stat":   {Data: []byte("11 (node (x) y) S 10 10 10 0")},
		"11/status": {Data: []byte("Name:\tnode\nVmRSS:\t  100000 kB\n")},
		"12/stat":   {Data: []byte("12 (sh) S 10 10 10 0")},
		"12/status": {Data: []byte("Name:\tsh\nVmRSS:\t    2000 kB\n")},
		"13/stat":   {Data: []byte("13 (go) R 11 10 10 0")},
		"13/status": {Data: []byte("Name:\tgo\nVmRSS:\t   50000 kB\n")},
		"14/stat":   {Data: []byte("14 (kworker/0:1) I 10 0 0 0")},
		"14/status": {Data: []byte("Name:\tkworker\n")},
		"20/stat":   {Data: []byte("20 (other) S 1 20 20 0")},
		"20/status": {Data: []byte("Name:\tother\nVmRSS:\t  900000 kB\n")},
		"meminfo":   {Data: []byte("MemTotal: 1 kB\n")},
		"self/stat": {Data: []byte("1 (init) S 0 1 1 0")},
	}

	got, ok := treeRSS(proc, 10)
	assert.True(t, ok)
	assert.Equal(t, int64(552000), got)

	got, ok = treeRSS(proc, 13)
	assert.True(t, ok)
	assert.Equal(t, int64(50000), got)

	_, ok = treeRSS(proc, 99)
	assert.False(t, ok, "a process that is gone is not measured")
}

func TestParentOf(t *testing.T) {
	p, ok := parentOf("11 (a) b) S 42 1 1")
	assert.True(t, ok)
	assert.Equal(t, 42, p)

	_, ok = parentOf("garbage")
	assert.False(t, ok)
}
