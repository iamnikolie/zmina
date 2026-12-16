package clitest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/stretchr/testify/require"
)

// WaitClock is the time of a wait that spends none: each pause moves the clock on and runs onPause with its number, from one,
// where a test does what another process does while the command waits.
type WaitClock struct {
	Now     time.Time
	Pauses  []time.Duration
	OnPause func(n int)
}

// NewWaitClock is a wait clock at a fixed moment.
func NewWaitClock() *WaitClock {
	return &WaitClock{Now: time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)}
}

func (w *WaitClock) Clock() *cli.PollClock {
	return &cli.PollClock{
		NowFunc: func() time.Time { return w.Now },
		SleepFunc: func(d time.Duration) {
			w.Pauses = append(w.Pauses, d)
			w.Now = w.Now.Add(d)

			if w.OnPause != nil {
				w.OnPause(len(w.Pauses))
			}
		},
	}
}

// WaitResultFile is a result's JSON with the crew's default sections, summary and done as given.
func WaitResultFile(t *testing.T, summary, done string) string {
	t.Helper()

	raw, err := json.Marshal(map[string]string{"summary": summary, "done": done, "remaining": "none", "open_questions": "none",
		"artifacts": "none", "next_step": "none"})
	require.NoError(t, err)

	path := filepath.Join(t.TempDir(), "result.json")
	require.NoError(t, os.WriteFile(path, raw, 0o600))

	return path
}
