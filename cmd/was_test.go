package cmd

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

// A role whose entry says was: [<old>] is its old name too: a task of the old name shows as the role's, a line to the old
// name, queued before or after, waits in the role's queue, and the old name's last conversation is the role's, saved so.
func TestOldNameIsTheRole(t *testing.T) {
	file := testCrew(t, "  analyst: {}\n  analyst-beta: {}\n")

	// Before the two are one: a task and a conversation under the old name.
	plain := &task.Store{Dir: filepath.Join(filepath.Dir(file), "tasks")}
	made, err := plain.Add(task.Task{Role: "analyst-beta", Asked: "look into it", State: task.Open}, time.Now())
	require.NoError(t, err)

	a := &app{App: &cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard}}
	require.NoError(t, a.WithState(func(s *shift.Shift) error {
		s.State.Role("analyst-beta").LastSession, s.State.Role("analyst-beta").LastRuntime = "conv-old", "claude"

		return nil
	}))

	_, _, err = zm(t, file, "send", "--when-idle", "analyst-beta", "early")
	require.NoError(t, err)

	// The pair merges: the old entry goes, its name stays as was:.
	body := string(mustRead(t, file))
	require.Contains(t, body, "  analyst: {}\n  analyst-beta: {}\n")
	body = strings.Replace(body, "  analyst: {}\n  analyst-beta: {}\n", "  analyst: {was: [analyst-beta]}\n", 1)
	require.NoError(t, os.WriteFile(file, []byte(body), 0o600))

	out, _, err := zm(t, file, "task", "show", made.ID)
	require.NoError(t, err)
	assert.Contains(t, out, made.ID+" · analyst ·")

	out, _, err = zm(t, file, "task", "ls", "--role", "analyst-beta")
	require.NoError(t, err)
	assert.Contains(t, out, made.ID)

	_, _, err = zm(t, file, "send", "--when-idle", "analyst-beta", "hi")
	require.NoError(t, err)

	st := stateOf(t, file)
	require.NotContains(t, st.Roles, "analyst-beta", "saved under the role by the command that took the lock")
	inbox := st.Roles["analyst"].Inbox
	require.Len(t, inbox, 2, "the old name's queued line and the new one")
	assert.True(t, strings.HasPrefix(inbox[0], "early"), inbox[0])
	assert.True(t, strings.HasPrefix(inbox[1], "hi"), inbox[1])
	assert.Equal(t, "conv-old", st.Roles["analyst"].LastSession, "up analyst resumes the old name's conversation")

	_, _, err = zm(t, file, "task", "new", "analyst-beta", "one more")
	require.NoError(t, err)

	all, err := plain.All()
	require.NoError(t, err)
	require.Len(t, all, 2)
	assert.Equal(t, "analyst", all[1].Role, "a task new to the old name is the role's")
}
