package asks

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A typed ask about a branch keeps the snapshot it was made with, every field of it, through a write and a read.
func TestSnapshotRoundTrip(t *testing.T) {
	s := &Store{Dir: filepath.Join(t.TempDir(), "asks")}
	now := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)

	snap := &Snapshot{
		Landed: []LandedTask{
			{Task: "T-1", Status: "done", Seat: "alex", Closer: "alex-2", Commit: "c1", Prev: "c0", Criteria: true, CriteriaBy: "lead",
				Check: true, CheckBy: "alex", CriteriaSum: "a1", CheckSum: "b2", CheckSetBy: "lead", OpenDecided: []string{"alex"}},
			{Task: "T-2", Status: "done", Seat: "sam", Commit: "c2"},
		},
		Reviews:  []BranchReview{{Task: "T-3", Head: "c2", Round: 2, Seat: "rev", Closer: "rev", Bound: true, Passes: true}},
		Landings: []Landing{{Task: "T-4", Commit: "c3"}},
		Repo:     "/work/acme",
	}

	a, err := s.Add(Ask{Kind: Decided, Text: "Took next into local main", Role: "alex", State: Yes,
		Rule: &Rule{Kind: "accept", Version: 2, Mode: RuleShadow, Branch: "next", Head: "c2", Base: "c0", Snapshot: snap}}, now)
	require.NoError(t, err)

	got, err := s.Get(a.ID)
	require.NoError(t, err)
	require.NotNil(t, got.Rule)
	assert.Equal(t, snap, got.Rule.Snapshot)

	raw, err := os.ReadFile(filepath.Join(s.Dir, a.ID+".json"))
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"open_decided": [`)
	assert.Contains(t, string(raw), `"criteria_by": "lead"`)
	assert.Contains(t, string(raw), `"criteria_sum": "a1"`)
	assert.Contains(t, string(raw), `"check_set_by": "lead"`)
}

// An ask written before the snapshot was kept loads with none and is written back exactly as it was.
func TestSnapshotOldAskUnchanged(t *testing.T) {
	s := &Store{Dir: filepath.Join(t.TempDir(), "asks")}
	require.NoError(t, os.MkdirAll(s.Dir, 0o700))

	old := `{
  "id": "A-3",
  "kind": "decided",
  "text": "Took next into local main",
  "role": "alex",
  "state": "yes",
  "created": "2026-11-02T10:00:00Z",
  "updated": "2026-11-02T10:00:00Z",
  "rule": {
    "kind": "accept",
    "version": 2,
    "answer": "owner",
    "facts": [
      {
        "name": "members",
        "want": "at least one",
        "got": "T-1",
        "held": true
      }
    ],
    "mode": "shadow",
    "at": "2026-11-02T10:05:00Z",
    "branch": "next",
    "head": "c2",
    "base": "c0"
  }
}`
	path := filepath.Join(s.Dir, "A-3.json")
	require.NoError(t, os.WriteFile(path, []byte(old), 0o600))

	a, err := s.Get("A-3")
	require.NoError(t, err)
	require.NotNil(t, a.Rule)
	assert.Nil(t, a.Rule.Snapshot)
	assert.Equal(t, "next", a.Rule.Branch)

	require.NoError(t, s.Put(a))

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, old, string(raw))
}

// A snapshot that holds nothing, empty lists included, writes no key and reads back as none.
func TestSnapshotEmptyWritesNoKey(t *testing.T) {
	s := &Store{Dir: filepath.Join(t.TempDir(), "asks")}
	now := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)

	for _, snap := range []*Snapshot{{}, {Landed: []LandedTask{}, Reviews: []BranchReview{}, Landings: []Landing{}}} {
		a, err := s.Add(Ask{Kind: Decided, Text: "Took next into local main", Role: "alex", State: Yes,
			Rule: &Rule{Kind: "accept", Mode: RuleShadow, Branch: "next", Snapshot: snap}}, now)
		require.NoError(t, err)

		raw, err := os.ReadFile(filepath.Join(s.Dir, a.ID+".json"))
		require.NoError(t, err)
		assert.NotContains(t, string(raw), "snapshot")

		got, err := s.Get(a.ID)
		require.NoError(t, err)
		assert.Nil(t, got.Rule.Snapshot)
	}

	assert.True(t, (*Snapshot)(nil).IsZero())
	assert.False(t, (&Snapshot{Repo: "/work/acme"}).IsZero())
}
