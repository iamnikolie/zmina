package meshing_test

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A role placed on several nodes moves one copy, named role@node: the others stay, and the file lists the node it went to
// in the place of the one it left. A bare name, or a copy on the node it goes to, is refused.
func TestMoveOfOneCopy(t *testing.T) {
	w := newMoveWorld(t, "alpha")

	for _, node := range []string{"alpha", "beta"} {
		body := readFile(t, w.file(node))
		body = strings.Replace(body, "  beta: {prefix: be-}\n", "  beta: {prefix: be-}\n  gamma: {prefix: ga-}\n", 1)
		body = strings.Replace(body, "dev: {keep: always, dir: ~/work/acme}", "dev: {keep: always, dir: ~/work/acme, place: [alpha, gamma]}", 1)
		require.NoError(t, os.WriteFile(w.file(node), []byte(body), 0o600))
	}

	_, _, err := w.move("dev", "beta")
	require.ErrorContains(t, err, "name the copy that moves, zmina seat move dev@alpha beta")

	_, _, err = w.move("dev@beta", "gamma")
	require.ErrorContains(t, err, "dev has no copy on beta")

	_, _, err = w.move("dev@alpha", "gamma")
	require.ErrorContains(t, err, "dev has a copy on gamma already")

	out, errOut, err := w.move("dev@alpha", "beta")
	require.NoError(t, err, out+errOut)
	assert.Contains(t, out, "dev: alpha to beta (move mv-")

	a, b := w.sums()
	assert.Equal(t, a, b)

	for _, node := range []string{"alpha", "beta"} {
		assert.Contains(t, readFile(t, w.file(node)), "place: [beta, gamma]")
	}

	assert.Equal(t, "beta", w.placed("beta", "dev"))
	assert.False(t, w.journal("alpha", "dev"))
}

// A hand-made pair merges into its role by command, made on the pair's node: the pair's node joins the role's place, its
// entry goes and its name stays as was:, and what it held is the role's: its task, a line to its name, its last conversation.
func TestSeatMergeFoldsAPairIntoItsRole(t *testing.T) {
	file := testCrew(t, "  analyst:\n    place: alpha   # the first copy\n  analyst-beta:\n    place: beta\n    boot: hello there\n"+spreadDecl)
	asNode(t, "beta")

	plain := &task.Store{Dir: filepath.Join(filepath.Dir(file), "tasks")}
	made, err := plain.Add(task.Task{Role: "analyst-beta", Asked: "look into it", State: task.Open}, time.Now())
	require.NoError(t, err)

	a := over(&cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard})
	require.NoError(t, a.WithState(func(s *shift.Shift) error {
		s.State.Role("analyst-beta").LastSession, s.State.Role("analyst-beta").LastRuntime = "conv-pair", "claude"

		return nil
	}))

	out, _, err := zm(t, file, "seat", "merge", "analyst-beta", "--into", "analyst")
	require.NoError(t, err)
	assert.Contains(t, out, "analyst took in analyst-beta in")
	assert.Contains(t, out, "analyst-beta's own keys (boot) went with its entry")

	c := mustCrew(t, file)
	require.Nil(t, c.Roles["analyst-beta"])
	assert.Equal(t, []string{"alpha", "beta"}, c.PlacesOf(c.Roles["analyst"]))
	assert.Equal(t, []string{"analyst-beta"}, c.Roles["analyst"].Was)

	body := readString(t, file)
	assert.Contains(t, body, "place: [alpha, beta] # the first copy")
	assert.Contains(t, body, "was: [analyst-beta]")

	out, _, err = zm(t, file, "task", "show", made.ID)
	require.NoError(t, err)
	assert.Contains(t, out, made.ID+" · analyst ·")

	_, _, err = zm(t, file, "send", "--when-idle", "analyst-beta", "hi")
	require.NoError(t, err)

	st := stateOf(t, file)
	require.NotContains(t, st.Roles, "analyst-beta")
	require.Len(t, st.Roles["analyst"].Inbox, 1)
	assert.True(t, strings.HasPrefix(st.Roles["analyst"].Inbox[0], "hi"))
	assert.Equal(t, "conv-pair", st.Roles["analyst"].LastSession, "up analyst resumes the pair's conversation")

	hist, _, err := zm(t, file, "crew", "history")
	require.NoError(t, err)
	assert.Contains(t, hist, "zmina seat merge")
}
