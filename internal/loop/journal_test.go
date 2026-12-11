package loop

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/task"
)

// A successful fast-forward and an interrupted ledger write leave one
// obligation. A corrupt journal must neither repeat it nor move Since past it.
func TestDamagedJournalPreservesPendingMerge(t *testing.T) {
	f := fixture(t)
	stop := errors.New("interrupted ledger write")
	f.crew.putErr = func(tk task.Task) error {
		if tk.Loop != nil && tk.Loop.Merge != "" {
			return stop
		}
		return nil
	}
	_, err := f.l.Pass(context.Background())
	require.ErrorIs(t, err, stop)
	f.crew.putErr = nil
	require.Equal(t, "merge1", f.git.main)
	require.Nil(t, f.crew.tasks["T-1"].Reached)
	before := f.record()
	require.Equal(t, Merging, before.Phase)
	raw, err := os.ReadFile(f.l.Record)
	require.NoError(t, err)
	broken := raw[:len(raw)-2]
	require.NoError(t, os.WriteFile(f.l.Record, broken, 0o600))
	f.at(time.Minute)
	next := &Loop{Config: f.l.Config, Env: f.env, Crew: f.crew}
	for range 2 {
		_, err = next.Pass(context.Background())
		require.ErrorContains(t, err, "journal")
		got, err := os.ReadFile(f.l.Record)
		require.NoError(t, err)
		require.Equal(t, broken, got)
		require.Nil(t, f.crew.tasks["T-1"].Reached)
	}

	require.NoError(t, os.WriteFile(f.l.Record, raw, 0o600))
	_, err = next.Pass(context.Background())
	require.NoError(t, err)
	require.Empty(t, f.record().Phase)
	require.Equal(t, before.Since, f.record().Since)
	require.Equal(t, []string{"merge1"}, f.git.ffs)
	require.NotNil(t, f.crew.tasks["T-1"].Reached)
	require.Equal(t, before.Merge, f.crew.tasks["T-1"].Reached.Commit)
}

func TestJournalRefusesInvalidCheckpoints(t *testing.T) {
	const since = `"since":"2026-01-02T03:04:05Z"`
	for name, data := range map[string]string{
		"empty": "", "null": "null", "no since": "{}",
		"unknown":       `{` + since + `,"phase":"newer"}`,
		"invalid type":  `{` + since + `,"phase":42}`,
		"missing merge": `{` + since + `,"phase":"merging","task":"T-1","head":"a","base":"b"}`,
		"missing task":  `{` + since + `,"phase":"failing","gate":"red","fails":1}`,
		"missing ask":   `{` + since + `,"phase":"held","task":"T-1"}`,
		"missing phase": `{` + since + `,"task":"T-1","merge":"new"}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := fixture(t)
			require.NoError(t, os.WriteFile(f.l.Record, []byte(data), 0o600))
			_, err := f.l.Pass(context.Background())
			require.ErrorContains(t, err, "journal")
			got, err := os.ReadFile(f.l.Record)
			require.NoError(t, err)
			require.Equal(t, data, string(got))
			require.Zero(t, f.git.merges)
		})
	}
}

func TestJournalReadFailureDoesNotBootstrap(t *testing.T) {
	f := fixture(t)
	require.NoError(t, os.Remove(f.l.Record))
	require.NoError(t, os.Symlink("missing-loop.json", f.l.Record))
	_, err := f.l.Pass(context.Background())
	require.ErrorContains(t, err, "journal")
	_, err = os.Readlink(f.l.Record)
	require.NoError(t, err)
	require.Zero(t, f.git.merges)
}
