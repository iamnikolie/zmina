package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"

	"github.com/iamnikolie/zmina/internal/donecheck"
)

// SpanText is a span as a person writes it in the crew file: 14d, 12h, 90s.
func SpanText(d time.Duration) string {
	if d > 0 && d%(24*time.Hour) == 0 {
		return fmt.Sprintf("%dd", d/(24*time.Hour))
	}

	return donecheck.Span(d)
}

// SweepMarkerMax bounds what is read of the marker.
const SweepMarkerMax = 1 << 12

// SweepMarker is the small file (Layout.LaterSweep) that lets a beat, a new process every minute, know it is too early without
// reading the ledger or the parked list. NotBefore is the time before which no sweep is due, Failed when the last attempt failed
// and Reason (a hash) and Told which failure was last put in the event log and when. A marker that is missing or does not read is
// one that says to look; nothing decides by it but when to look.
type SweepMarker struct {
	NotBefore time.Time `json:"not_before,omitzero"`
	Failed    time.Time `json:"failed,omitzero"`
	Reason    string    `json:"reason,omitempty"`
	Told      time.Time `json:"told,omitzero"`
}

// ReadSweepMarker reads the marker; the zero one when it is not there or does not read.
func ReadSweepMarker(path string) SweepMarker {
	var m SweepMarker

	f, err := os.Open(path)
	if err != nil {
		return m
	}

	raw, _ := io.ReadAll(io.LimitReader(f, SweepMarkerMax))
	_ = f.Close()

	if json.Unmarshal(raw, &m) != nil {
		return SweepMarker{}
	}

	return m
}

// Write keeps the marker. A directory that cannot keep it makes every beat look, which is no worse than having none.
func (m SweepMarker) Write(path string) {
	if raw, err := json.Marshal(m); err == nil {
		_ = fsx.WriteFile(path, append(raw, '\n'), 0o600)
	}
}
