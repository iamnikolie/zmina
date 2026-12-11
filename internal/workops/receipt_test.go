package workops

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/stretchr/testify/require"
)

func TestReceiptBoundedAndResolvable(t *testing.T) {
	dir := t.TempDir()
	w := work.Work{ID: "W-1", Closed: &work.Closure{}}
	for _, id := range []string{"T-1", "T-2", "T-3", "T-4"} {
		shape := crew.HandoffShape{Sections: []crew.Section{{Name: "summary", Guidance: "What changed"}}}
		ref, err := record.Save(dir, record.Document{Task: id, Kind: "result", Role: "dev", Shape: shape, Version: 1,
			Values: map[string]string{"summary": strings.Repeat("ü", 80000)}})
		require.NoError(t, err)
		w.Closed.Proof = append(w.Closed.Proof, work.StepProof{Task: id, Revision: ref.Revision})
	}
	text := receiptText(dir, w)
	require.True(t, utf8.ValidString(text))
	require.Less(t, len(text), receiptLimit+100)
	require.Contains(t, text, "zmina task result T-1 --revision "+w.Closed.Proof[0].Revision+" --full")
	require.True(t, strings.HasSuffix(text, "zmina work show W-1 --json"))
}

func TestAutomaticClosureTracksTheFailedRevision(t *testing.T) {
	w := work.Work{Closed: &work.Closure{Proof: []work.StepProof{{Task: "T-1", Head: "accepted", Revision: "result"}}}}
	tk := task.Task{ID: "T-1", State: task.Done, Closed: &task.Closure{}, Result: &record.Ref{Revision: "result"}, Loop: &task.Loop{Head: "accepted"}}
	require.True(t, supports(w, tk))
	tk.Loop.Head = "later"
	require.False(t, supports(w, tk))
	tk.Loop.Head = "accepted"
	tk.Result.Revision = "not-the-same"
	require.False(t, supports(w, tk))
}
