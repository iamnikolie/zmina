// Package sweep persists retry times for periodic ledger and parked-item checks.
package sweep

import (
	"encoding/json"
	"io"
	"os"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// maxBytes bounds what is read of the marker.
const maxBytes = 1 << 12

// Marker is the small file (Layout.LaterSweep) that lets a beat, a new process every minute, know it is too early without
// reading the ledger or the parked list. NotBefore is the time before which no sweep is due, Failed when the last attempt failed
// and Reason (a hash) and Told which failure was last put in the event log and when. A marker that is missing or does not read is
// one that says to look; nothing decides by it but when to look.
type Marker struct {
	NotBefore time.Time `json:"not_before,omitzero"`
	Failed    time.Time `json:"failed,omitzero"`
	Reason    string    `json:"reason,omitempty"`
	Told      time.Time `json:"told,omitzero"`
}

// Read reads the marker; the zero one when it is not there or does not read.
func Read(path string) Marker {
	var m Marker

	f, err := os.Open(path)
	if err != nil {
		return m
	}

	raw, _ := io.ReadAll(io.LimitReader(f, maxBytes))
	_ = f.Close()

	if json.Unmarshal(raw, &m) != nil {
		return Marker{}
	}

	return m
}

// Write keeps the marker. A directory that cannot keep it makes every beat look, which is no worse than having none.
func (m Marker) Write(path string) {
	if raw, err := json.Marshal(m); err == nil {
		_ = fsx.WriteFile(path, append(raw, '\n'), 0o600)
	}
}
