package execution

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestExecutionRejectsBadHistoryAndMissingEvidence(t *testing.T) {
	root := t.TempDir()
	const id = "T-1"
	appendEvent := func(e Event) State {
		t.Helper()
		e.At = time.Unix(1, 0)
		e.By = "dev"
		s, err := Append(root, id, e)
		require.NoError(t, err)
		return s
	}
	appendEvent(Event{Kind: Observe, Key: "draft", Data: "first"})
	appendEvent(Event{Kind: Save, Checkpoint: &Checkpoint{Cursor: "approved", Next: "publish", Pins: map[string]string{id: "rev"}}})
	act := appendEvent(Event{Kind: Start, Key: "publish", Input: "input"}).Operations["publish"]
	require.NotEmpty(t, act.Token)
	_, err := Append(root, id, Event{Kind: Finish, By: "dev", At: time.Unix(2, 0), Key: "publish", Token: "different", Receipt: "ok"})
	require.ErrorContains(t, err, "matching")
	appendEvent(Event{Kind: Absent, Key: "publish", Token: act.Token, Receipt: "provider says absent"})
	retry := appendEvent(Event{Kind: Start, Key: "publish", Input: "input"})
	second := retry.Operations["publish"]
	require.Equal(t, act.ID, second.ID)
	require.NotEqual(t, act.Token, second.Token)
	_, err = Append(root, id, Event{Kind: Absent, By: "hand", At: time.Unix(3, 0), Key: "publish", Token: act.Token, Receipt: "late"})
	require.ErrorContains(t, err, "matching")
	final := appendEvent(Event{Kind: Finish, Key: "publish", Token: second.Token, Receipt: "sent", Data: "recorded result"})
	for _, full := range []bool{false, true} {
		j, err := Read(root, id)
		require.NoError(t, err)
		st, err := j.Replay(full)
		require.NoError(t, err)
		require.Equal(t, Digest(final), Digest(st))
		for _, breakIt := range []func(*Journal){
			func(j *Journal) { j.Events[0].Data = "substitute" },
			func(j *Journal) { j.Snapshot.Checkpoint.Cursor = "stolen" },
			func(j *Journal) { j.Events[1].Version++ },
			func(j *Journal) { j.Events = j.Events[:len(j.Events)-1] },
			func(j *Journal) { j.Events[2], j.Events[3] = j.Events[3], j.Events[2] },
		} {
			j, err := Read(root, id)
			require.NoError(t, err)
			breakIt(&j)
			_, err = j.Replay(full)
			require.Error(t, err)
		}
	}
	path := location(root, id)
	require.NoError(t, os.WriteFile(path, []byte("{"), 0600))
	_, err = Append(root, id, Event{Kind: Observe, Key: "x", At: time.Unix(1, 0), By: "dev", Data: "v"})
	require.Error(t, err)
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "{", string(raw))
}

func TestExecutionLockAndIdentity(t *testing.T) {
	dir := t.TempDir()
	unlock, err := Acquire(dir, "T-1")
	require.NoError(t, err)
	_, err = Acquire(dir, "T-1")
	require.ErrorContains(t, err, "busy")
	unlock()
	release, err := Acquire(dir, "T-1")
	require.NoError(t, err)
	release()
	_, err = Read(dir, "../T-1")
	require.Error(t, err)
	_, err = Acquire(dir, "../T-1")
	require.Error(t, err)
	var b bounded
	_, err = b.Write([]byte(strings.Repeat("x", maxOutput+1)))
	require.NoError(t, err)
	require.True(t, b.overflow)
	require.Len(t, b.data, maxOutput)
}

func TestExecutionUndoOrder(t *testing.T) {
	root := t.TempDir()
	save := func(kind, key, input, undo, token string) (State, error) {
		return Append(root, "T-1", Event{By: "hand", At: time.Unix(7, 0), Kind: kind, Key: key, Input: input, Undo: undo, Token: token, Receipt: "done"})
	}
	for _, k := range []string{"a", "b"} {
		st, err := save(Start, k, "apply", "", "")
		require.NoError(t, err)
		_, err = save(Finish, k, "", "", st.Operations[k].Token)
		require.NoError(t, err)
	}
	_, err := save(Start, "undo:a", "undo", "a", "")
	require.ErrorContains(t, err, "most recent")
	for _, k := range []string{"b", "a"} {
		st, err := save(Start, "undo:"+k, "undo", k, "")
		require.NoError(t, err)
		_, err = save(Finish, "undo:"+k, "", "", st.Operations["undo:"+k].Token)
		require.NoError(t, err)
	}
	j, err := Read(root, "T-1")
	require.NoError(t, err)
	st, err := j.Replay(true)
	require.NoError(t, err)
	require.Empty(t, st.LastApplied())
}
