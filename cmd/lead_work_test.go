package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/task"
)

// Work under a lead: the dispatcher's task for a worker is refused naming the lead; the lead's lands on a free copy and a
// fourth queues; the worker's own done and drop are refused; its result reaches the lead, not the dispatcher; the lead's done
// closes it; the owner's hand files for the worker too.
func TestWorkUnderALead(t *testing.T) {
	file := testCrew(t, "  research-lead:\n  researcher:\n    lead: research-lead\n    instances: 3\n")

	t.Setenv("ZMINA_ROLE", "dispatcher")

	_, _, err := zm(t, file, "task", "new", "researcher", "read the papers")
	require.ErrorContains(t, err, "researcher works under research-lead, and dispatcher is not its lead: only research-lead "+
		"(or the owner) files its tasks: zmina send research-lead")

	ls, _, err := zm(t, file, "task", "ls", "--all")
	require.NoError(t, err)
	assert.NotContains(t, ls, "T-1", "nothing made")

	t.Setenv("ZMINA_ROLE", "research-lead")

	for _, want := range []string{"T-1 · researcher (", "T-2 · researcher#2 (", "T-3 · researcher#3 ("} {
		out, _, err := zm(t, file, "task", "new", "researcher", "read the papers")
		require.NoError(t, err)
		assert.True(t, strings.HasPrefix(out, want), out)
	}

	out, _, err := zm(t, file, "task", "new", "researcher", "one more")
	require.NoError(t, err)
	assert.Contains(t, out, "T-4 · researcher (all 3 instances of researcher are taken: it queues at the least loaded")

	t.Setenv("ZMINA_ROLE", "researcher")

	for _, verb := range []string{"done", "drop"} {
		_, _, err := zm(t, file, "task", verb, "1", "--note", "found it")
		require.ErrorContains(t, err, "T-1 is research-lead's to close (researcher works under research-lead): save your result", verb)
	}

	body := filepath.Join(t.TempDir(), "result.json")
	require.NoError(t, os.WriteFile(body, []byte(`{"summary":"Found the three papers.","done":"read","remaining":"none",`+
		`"open_questions":"none","artifacts":"none","next_step":"none"}`), 0o600))
	_, _, err = zm(t, file, "task", "result", "1", "--file", body)
	require.NoError(t, err)

	lead := strings.Join(inboxOf(t, file, "research-lead"), "\n")
	assert.Contains(t, lead, "[zmina] researcher: T-1 result ready (worker-reported): Found the three papers.")
	assert.NotContains(t, strings.Join(dispatcherLines(t, file), "\n"), "T-1", "the dispatcher hears nothing of it")

	t.Setenv("ZMINA_ROLE", "research-lead")

	_, _, err = zm(t, file, "task", "done", "1", "--note", "accepted")
	require.NoError(t, err)

	show, _, err := zm(t, file, "task", "show", "1")
	require.NoError(t, err)
	assert.Contains(t, show, "done")

	t.Setenv("ZMINA_ROLE", "")

	out, _, err = zm(t, file, "task", "new", "researcher", "the owner's own")
	require.NoError(t, err)
	assert.Contains(t, out, "T-5 · researcher")
	assert.NotContains(t, strings.Join(dispatcherLines(t, file), "\n"), "queues at", "a worker's queueing is told to no dispatcher")
}

// After its hand-out (a generated packet, a worker's result) the lead accepts its worker's task; the dispatcher and an
// unrelated role are refused, done or drop, and the task stays open for the lead.
func TestLeadClosesItsWorkersTaskAfterTheHandOut(t *testing.T) {
	file := testCrew(t, "  research-lead:\n  dev:\n  researcher:\n    lead: research-lead\n")

	t.Setenv("ZMINA_ROLE", "research-lead")

	_, _, err := zm(t, file, "task", "new", "researcher", "read the papers")
	require.NoError(t, err)

	t.Setenv("ZMINA_ROLE", "dispatcher")

	_, _, err = zm(t, file, "task", "handoff", "1", "--queue")
	require.NoError(t, err)

	tk := readTask(t, file, "T-1")
	require.NotNil(t, tk.Delivery)
	require.Positive(t, tk.Delivery.Gen, "handed out")

	t.Setenv("ZMINA_ROLE", "researcher")

	body := filepath.Join(t.TempDir(), "result.json")
	require.NoError(t, os.WriteFile(body, []byte(`{"summary":"Found the three papers.","done":"read","remaining":"none",`+
		`"open_questions":"none","artifacts":"none","next_step":"none"}`), 0o600))
	_, _, err = zm(t, file, "task", "result", "1", "--file", body, "--handoff", tk.Delivery.ID)
	require.NoError(t, err)

	for _, by := range []string{"dispatcher", "dev"} {
		t.Setenv("ZMINA_ROLE", by)

		for _, verb := range []string{"done", "drop"} {
			_, _, err := zm(t, file, "task", verb, "1", "--note", "closing it")
			require.ErrorContains(t, err, "T-1 is research-lead's to close (researcher works under research-lead), and "+by+
				" is not who filed it", by, verb)
		}
	}

	assert.Equal(t, task.Open, readTask(t, file, "T-1").State, "still the lead's to judge")

	t.Setenv("ZMINA_ROLE", "research-lead")

	_, _, err = zm(t, file, "task", "done", "1", "--note", "accepted")
	require.NoError(t, err)

	got := readTask(t, file, "T-1")
	assert.Equal(t, task.Done, got.State)
	assert.Equal(t, "research-lead", got.Closed.By)
}

// A crew file without lead: files and closes as before: the dispatcher's task, the role's own done.
func TestWorkWithoutALeadIsUnchanged(t *testing.T) {
	file := testCrew(t, "  researcher:\n")

	t.Setenv("ZMINA_ROLE", "dispatcher")

	out, _, err := zm(t, file, "task", "new", "researcher", "read the papers")
	require.NoError(t, err)
	assert.Contains(t, out, "T-1 · researcher")

	t.Setenv("ZMINA_ROLE", "researcher")

	saveHandoff(t, file, "T-1", nil)

	_, _, err = zm(t, file, "task", "done", "1", "--note", "found it")
	require.NoError(t, err)
}
