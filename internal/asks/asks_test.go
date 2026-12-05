package asks

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAsks(t *testing.T) {
	s := &Store{Dir: filepath.Join(t.TempDir(), "asks")}
	now := time.Date(2026, 10, 29, 14, 0, 0, 0, time.UTC)

	a, err := s.Add(Ask{Kind: Decision, Text: "rename the flag?", Rec: "keep it", Blocks: "dev"}, now)
	require.NoError(t, err)
	assert.Equal(t, "A-1", a.ID)
	assert.Equal(t, Open, a.State)

	require.NoError(t, os.WriteFile(filepath.Join(s.Dir, "A-7.json"), []byte("{broken"), 0o600))

	b, err := s.Add(Ask{Kind: Check, Text: "sign in"}, now)
	require.NoError(t, err)
	assert.Equal(t, "A-8", b.ID, "numbered above every file, readable or not")

	got, err := s.Close("1", Answered, "rename it to --strict", now.Add(time.Hour))
	require.NoError(t, err)
	assert.Equal(t, Answered, got.State)
	assert.Equal(t, "rename it to --strict", got.Answer)

	_, err = s.Close("a-1", Yes, "", now)
	assert.ErrorContains(t, err, "already answered")

	pending := s.Pending()
	require.Len(t, pending, 1)
	assert.Equal(t, "A-8", pending[0].ID)

	_, problems, err := s.Scan()
	require.NoError(t, err)
	assert.Len(t, problems, 1, "the damaged file is named, the rest read")
}

func TestParseKind(t *testing.T) {
	k, err := ParseKind("", "yes")
	require.NoError(t, err)
	assert.Equal(t, Decision, k)

	k, err = ParseKind("", "")
	require.NoError(t, err)
	assert.Equal(t, Check, k)

	_, err = ParseKind("vote", "")
	assert.Error(t, err)
}

// Decided is named, never read from a recommendation; its reason and what was not done are kept in the ask's file, and a
// file written before the field reads as it did.
func TestDecidedKind(t *testing.T) {
	k, err := ParseKind("decided", "")
	require.NoError(t, err)
	assert.Equal(t, Decided, k)

	k, err = ParseKind("decided", "yes")
	require.NoError(t, err)
	assert.Equal(t, Decided, k, "named, so it stays what it is named")

	k, err = ParseKind("", "yes")
	require.NoError(t, err)
	assert.Equal(t, Decision, k, "a recommendation makes a decision, never a decided item")

	k, err = ParseKind("", "")
	require.NoError(t, err)
	assert.Equal(t, Check, k)

	_, err = ParseKind("Decided", "")
	assert.Error(t, err)

	s := &Store{Dir: filepath.Join(t.TempDir(), "asks")}
	now := time.Date(2026, 10, 29, 14, 0, 0, 0, time.UTC)

	a, err := s.Add(Ask{Kind: Decided, Text: "keep the old flag name", Reason: "links point at it", Instead: "rename it",
		Role: "dev"}, now)
	require.NoError(t, err)

	got, err := s.Get(a.ID)
	require.NoError(t, err)
	assert.Equal(t, Decided, got.Kind)
	assert.Equal(t, "links point at it", got.Reason)
	assert.Equal(t, "rename it", got.Instead)
	assert.True(t, got.Open())

	raw, err := os.ReadFile(filepath.Join(s.Dir, "A-1.json"))
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"instead": "rename it"`)

	old := `{"id":"A-2","kind":"decision","text":"rename?","rec":"no","state":"open","created":"2026-10-01T10:00:00Z","updated":"2026-10-01T10:00:00Z"}`
	require.NoError(t, os.WriteFile(filepath.Join(s.Dir, "A-2.json"), []byte(old), 0o600))

	got, err = s.Get("A-2")
	require.NoError(t, err)
	assert.Empty(t, got.Instead)
	assert.Equal(t, "no", got.Rec)

	raw, err = json.Marshal(Ask{ID: "A-3", Kind: Check})
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "instead", "omitted when empty")
}

// An ask may be addressed to a role (to): it is kept in its file and read back. One without it, written before it was kept,
// reads as the owner's, and an ask given none is written with no to at all.
func TestAskTo(t *testing.T) {
	s := &Store{Dir: filepath.Join(t.TempDir(), "asks")}
	now := time.Date(2026, 10, 29, 14, 0, 0, 0, time.UTC)

	old := []byte(`{"id":"A-3","kind":"check","text":"sign in","role":"dev","state":"open","created":"2026-10-29T14:00:00Z","updated":"2026-10-29T14:00:00Z"}`)
	require.NoError(t, os.MkdirAll(s.Dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(s.Dir, "A-3.json"), old, 0o600))

	got, err := s.Get("A-3")
	require.NoError(t, err)
	assert.Empty(t, got.To)
	assert.True(t, got.ForOwner(), "an ask from before the field is the owner's")
	assert.True(t, got.Open())

	a, err := s.Add(Ask{Kind: Decision, Text: "which source?", Rec: "the docs", Role: "worker", To: "lead"}, now)
	require.NoError(t, err)

	got, err = s.Get(a.ID)
	require.NoError(t, err)
	assert.Equal(t, "lead", got.To)
	assert.Equal(t, "lead", got.Addressee())
	assert.False(t, got.ForOwner())

	raw, err := os.ReadFile(filepath.Join(s.Dir, a.ID+".json"))
	require.NoError(t, err)

	var fields map[string]any
	require.NoError(t, json.Unmarshal(raw, &fields))
	assert.Equal(t, "lead", fields["to"])

	b, err := s.Add(Ask{Kind: Check, Text: "sign in"}, now)
	require.NoError(t, err)

	raw, err = os.ReadFile(filepath.Join(s.Dir, b.ID+".json"))
	require.NoError(t, err)
	assert.NotContains(t, string(raw), `"to"`, "an ask given no addressee is written as before")

	assert.True(t, Ask{To: "  "}.ForOwner(), "blanks are no role")
}

// An ask with no rule reads and is written as before; a typed one keeps its kind, answer and facts through a write and a read.
func TestAskRule(t *testing.T) {
	s := &Store{Dir: filepath.Join(t.TempDir(), "asks")}
	now := time.Date(2026, 10, 29, 14, 0, 0, 0, time.UTC)

	old := []byte(`{"id":"A-3","kind":"decision","text":"merge it?","rec":"yes","state":"open","created":"2026-10-29T14:00:00Z","updated":"2026-10-29T14:00:00Z"}`)
	require.NoError(t, os.MkdirAll(s.Dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(s.Dir, "A-3.json"), old, 0o600))

	got, err := s.Get("A-3")
	require.NoError(t, err)
	assert.Nil(t, got.Rule, "an ask from before the field has no rule")

	plain, err := s.Add(Ask{Kind: Check, Text: "sign in"}, now)
	require.NoError(t, err)

	raw, err := os.ReadFile(filepath.Join(s.Dir, plain.ID+".json"))
	require.NoError(t, err)
	assert.NotContains(t, string(raw), `"rule"`, "an ask with no rule is written as before")

	typed, err := s.Add(Ask{Kind: Decision, Text: "merge T-1?", Rec: "yes", Task: "T-1", Rule: &Rule{
		Kind: "accept", Version: 1, Answer: AnswerOwner, Mode: "shadow", At: now,
		Facts: []Fact{{Name: "review", Want: "accepted at abc123", Got: "accepted at abc123", Held: true},
			{Name: "verify", Want: "green", Got: "red", Held: false}},
	}}, now)
	require.NoError(t, err)

	got, err = s.Get(typed.ID)
	require.NoError(t, err)
	require.NotNil(t, got.Rule)
	assert.Equal(t, "accept", got.Rule.Kind)
	assert.Equal(t, AnswerOwner, got.Rule.Answer)
	assert.Equal(t, typed.Rule.Facts, got.Rule.Facts)
	assert.Empty(t, got.Rule.Agreed)

	raw, err = os.ReadFile(filepath.Join(s.Dir, typed.ID+".json"))
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"held": false`, "a fact that fails says so")
}

// A typed ask from before an ask could be about a branch reads and is written back without branch, head or base; one about a
// branch keeps all three through a write and a read.
func TestAskRuleBranchFieldsAreOptional(t *testing.T) {
	s := &Store{Dir: filepath.Join(t.TempDir(), "asks")}
	now := time.Date(2026, 12, 5, 14, 0, 0, 0, time.UTC)

	old := []byte(`{"id":"A-3","kind":"decision","text":"merge T-1?","rec":"yes","task":"T-1","state":"open",` +
		`"created":"2026-10-29T14:00:00Z","updated":"2026-10-29T14:00:00Z","rule":{"kind":"accept","mode":"shadow"}}`)
	require.NoError(t, os.MkdirAll(s.Dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(s.Dir, "A-3.json"), old, 0o600))

	got, err := s.Get("A-3")
	require.NoError(t, err)
	require.NotNil(t, got.Rule)
	assert.Equal(t, Rule{Kind: "accept", Mode: "shadow"}, *got.Rule, "an older typed ask reads as it was")

	require.NoError(t, s.Put(got))

	raw, err := os.ReadFile(filepath.Join(s.Dir, "A-3.json"))
	require.NoError(t, err)

	for _, key := range []string{`"branch"`, `"head"`, `"base"`} {
		assert.NotContains(t, string(raw), key, "an older typed ask is written back as before")
	}

	batch, err := s.Add(Ask{Kind: Decision, Text: "next into local main", Rec: "yes", Rule: &Rule{
		Kind: "accept", Mode: "shadow", Branch: "next", Head: "1111111", Base: "2222222",
	}}, now)
	require.NoError(t, err)

	again, err := s.Get(batch.ID)
	require.NoError(t, err)
	require.NotNil(t, again.Rule)
	assert.Equal(t, *batch.Rule, *again.Rule)
}
