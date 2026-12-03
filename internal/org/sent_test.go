package org

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The nodes a declaration was sent to: a push with no answer keeps what an earlier answer said and marks the rev sent; an answer
// replaces both; a file that does not read is an error, never an empty list (a revocation would miss a node).
func TestSentRecordsRecipients(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	t0 := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	got, err := s.Sent("acme")
	require.NoError(t, err)
	assert.Empty(t, got)

	require.NoError(t, s.NoteSending("acme", "beta", 1, t0))
	require.NoError(t, s.NoteAnswer("acme", "beta", 1, t0.Add(time.Second)))
	require.NoError(t, s.NoteSending("acme", "beta", 2, t0.Add(time.Minute)))
	require.NoError(t, s.NoteSending("acme", "gamma", 2, t0.Add(time.Minute)))

	got, err = s.Sent("acme")
	require.NoError(t, err)
	assert.Equal(t, map[string]Sent{
		"beta":  {Rev: 1, Sending: 2, At: t0.Add(time.Minute)},
		"gamma": {Sending: 2, At: t0.Add(time.Minute)},
	}, got)

	require.NoError(t, s.NoteAnswer("acme", "beta", 2, t0.Add(time.Hour)))
	got, err = s.Sent("acme")
	require.NoError(t, err)
	assert.Equal(t, Sent{Rev: 2, At: t0.Add(time.Hour)}, got["beta"])

	// Names lists declarations only: a directory with the record of where one went is no declaration held.
	names, err := s.Names()
	require.NoError(t, err)
	assert.Empty(t, names)

	require.NoError(t, os.WriteFile(filepath.Join(s.Dir, "acme", "sent.json"), []byte("{"), 0o600))
	_, err = s.Sent("acme")
	require.Error(t, err)
	require.Error(t, s.NoteSending("acme", "beta", 3, t0), "a record that does not read is not written over")

	_, err = s.Sent("../x")
	require.Error(t, err)
}
