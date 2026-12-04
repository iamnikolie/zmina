package mesh

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A lead's close of a task and reply to an ask name the task or the ask only, from a role, to no role; a state, an action and
// the words of an answer are checked as the receiver checks them.
func TestCrewBodyTaskCloseAndAskReply(t *testing.T) {
	for _, c := range []struct {
		kind, from string
		payload    any
		want       string
	}{
		{KindTaskClose, "lead", TaskClose{TaskID: "T-3", State: "done", Note: "good"}, ""},
		{KindTaskClose, "lead#2", TaskClose{TaskID: "T-3", State: "dropped"}, ""},
		{KindTaskClose, "lead", TaskClose{TaskID: "T-3", State: "open", Note: "the table misses a column"}, ""},
		{KindTaskClose, "", TaskClose{TaskID: "T-3", State: "done"}, "task-close: needs from_role"},
		{KindTaskClose, "lead", TaskClose{TaskID: "3", State: "done"}, `task-close: invalid task id "3"`},
		{KindTaskClose, "lead", TaskClose{TaskID: "T-3", State: "review"}, `task-close: state "review", want one of done, dropped, open`},
		{KindAskReply, "lead", AskReply{AskID: "A-2", Action: "answer", Answer: "the archive"}, ""},
		{KindAskReply, "lead", AskReply{AskID: "A-2", Action: "yes"}, ""},
		{KindAskReply, "lead", AskReply{AskID: "A-2", Action: "lift"}, ""},
		{KindAskReply, "", AskReply{AskID: "A-2", Action: "yes"}, "ask-reply: needs from_role"},
		{KindAskReply, "lead", AskReply{AskID: "A-2", Action: "answer", Answer: "  "}, "an answer carries words, and only an answer"},
		{KindAskReply, "lead", AskReply{AskID: "A-2", Action: "yes", Answer: "x"}, "an answer carries words, and only an answer"},
		{KindAskReply, "lead", AskReply{AskID: "T-2", Action: "yes"}, `ask-reply: invalid ask id "T-2"`},
		{KindAskReply, "lead", AskReply{AskID: "A-2", Action: "park"}, `ask-reply: action "park"`},
	} {
		b, err := NewCrewBody(c.kind, "alpha-1", c.from, "", "", c.payload)
		if c.want != "" {
			require.ErrorContains(t, err, c.want, c.payload)

			continue
		}

		require.NoError(t, err, c.payload)

		body, err := EncodeCrewBody(b)
		require.NoError(t, err)

		got, err := DecodeCrewBody(body)
		require.NoError(t, err)
		assert.Equal(t, c.kind, got.Kind)
		assert.Equal(t, c.from, got.FromRole)
		assert.Empty(t, got.ToRole)
	}

	// A field the payload does not have is refused, as every typed body's is.
	b, err := NewCrewBody(KindTaskClose, "alpha-1", "lead", "", "", map[string]string{"task_id": "T-1", "state": "done", "by": "x"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "task-close payload")
	assert.Equal(t, KindTaskClose, b.Kind)
}
