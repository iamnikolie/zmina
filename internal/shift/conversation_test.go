package shift

import (
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
)

func TestTaskConversationSurvivesCopyEndAndSelectsCompatibleHistory(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	f.s.Node = "local"
	require.NoError(t, f.s.Up("designer#2"))
	f.status("designer#2", "idle", *f.now)
	f.rg.context["sid-designer#2"] = 100
	f.tk.list = []task.Task{{ID: "T-1", Role: "designer#2", State: task.Open}}
	require.NoError(t, f.s.Down("designer#2", DownOptions{}))
	assert.NotContains(t, f.s.State.Roles, "designer#2")
	got, err := f.tk.Get("T-1")
	require.NoError(t, err)
	require.Len(t, got.Conversations, 1)
	assert.Equal(t, "designer#2", got.Conversations[0].Role)
	opts, mode, err := f.s.TaskStart("designer#3", got, false, true)
	require.NoError(t, err)
	assert.Equal(t, "sid-designer#2", opts.Resume)
	assert.Contains(t, mode, "continue")
	fresh, _, err := f.s.TaskStart("designer", got, true, false)
	require.NoError(t, err)
	assert.True(t, fresh.Fresh)
	assert.Empty(t, fresh.Resume)
	for _, change := range []func(*task.Conversation){func(c *task.Conversation) { c.Runtime = "codex" }, func(c *task.Conversation) { c.Node = "remote" }, func(c *task.Conversation) { c.Home = "/different" }, func(c *task.Conversation) { c.Cwd = "/different" }} {
		copy := got
		copy.Conversations = append([]task.Conversation(nil), got.Conversations...)
		change(&copy.Conversations[0])
		_, _, err := f.s.TaskStart("designer", copy, false, true)
		require.ErrorContains(t, err, "--fresh")
	}
	opts, _, err = f.s.TaskStart("designer", task.Task{ID: "T-2"}, false, false)
	require.NoError(t, err)
	assert.True(t, opts.Fresh)
}

// A task's conversation that another instance of the role runs again (up on it, on its next task) is never resumed by a
// second instance: it starts fresh, and --continue says where the conversation runs.
func TestTaskStartPassesOverAConversationAnotherInstanceRuns(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	f.s.Node = "local"
	require.NoError(t, f.s.Up("designer#2"))
	f.status("designer#2", "idle", *f.now)
	f.rg.context["sid-designer#2"] = 100
	f.tk.list = []task.Task{{ID: "T-1", Role: "designer#2", State: task.Open}}
	require.NoError(t, f.s.Down("designer#2", DownOptions{}))
	got, err := f.tk.Get("T-1")
	require.NoError(t, err)
	require.Len(t, got.Conversations, 1)

	require.NoError(t, f.s.Up("designer#2"))
	f.status("designer#2", "busy", *f.now)
	require.Equal(t, got.Conversations[0].Session, f.s.sessionOf("designer#2"), "designer#2 runs the task's conversation again")

	opts, mode, err := f.s.TaskStart("designer#3", got, false, false)
	require.NoError(t, err)
	assert.True(t, opts.Fresh)
	assert.Empty(t, opts.Resume)
	assert.Equal(t, "fresh (its conversation runs at designer#2)", mode)

	_, _, err = f.s.TaskStart("designer#3", got, false, true)
	require.ErrorContains(t, err, "runs at designer#2")

	require.NoError(t, f.s.Down("designer#2", DownOptions{}))
	opts, _, err = f.s.TaskStart("designer#3", got, false, true)
	require.NoError(t, err)
	assert.Equal(t, "sid-designer#2", opts.Resume, "once no one runs it, it is resumed")
}

func TestParkKeepsConversationObservedDuringParking(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	require.NoError(t, f.s.Up("designer"))
	f.status("designer", "idle", *f.now)
	f.rg.context["sid-designer"] = 42
	tsk := task.Task{ID: "T-1", Role: "designer", State: task.Open}
	f.tk.list = []task.Task{tsk}
	_, err := f.s.Park(tsk, "Remaining work")
	require.NoError(t, err)
	got, err := f.tk.Get("T-1")
	require.NoError(t, err)
	require.Len(t, got.Conversations, 1)
	assert.True(t, strings.HasPrefix(got.Conversations[0].Session, "sid-"))
}

func TestRestartContinuationRetainsDirectoryAndChecksHomeAfterCopyCleanup(t *testing.T) {
	s, tm, _, _ := fixture(t)
	name := "designer#2"
	require.NoError(t, s.Up(name))
	runtime, home := s.runtimeScope(s.Crew.Roles["designer"])
	dir := t.TempDir()
	rs := s.State.Role(name)
	rs.LastSession = "saved-copy"
	rs.LastRuntime = runtime
	rs.LastHome = home
	rs.LastDir = dir
	opts, err := s.RestartOptions(name, false, true)
	require.NoError(t, err)
	assert.Equal(t, "saved-copy", opts.Resume)
	assert.Equal(t, dir, opts.Dir)
	delete(s.State.Roles, name)
	delete(tm.up, name)
	// Configuration changes while shutdown waited outside the state lock cannot change the target's scope.
	s.Crew.Namespace = t.TempDir()
	require.ErrorContains(t, s.UpWith(name, opts), "continuation scope changed")
	s.Crew.Namespace = home
	require.NoError(t, s.UpWith(name, opts))
	assert.Equal(t, dir, s.State.Role(name).Dir)
}

// A role started fresh keeps its old conversation as its last one until the new one works, but it runs the new one: a task's
// old conversation of that role is free, and a second instance continues it.
func TestTaskStartContinuesAConversationItsRoleLeftForAFreshOne(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	require.NoError(t, f.s.Up("designer"))
	f.status("designer", "idle", *f.now)
	f.rg.context["sid-designer"] = 100
	f.tk.list = []task.Task{{ID: "T-1", Role: "designer", State: task.Open}}
	require.NoError(t, f.s.Down("designer", DownOptions{}))
	got, err := f.tk.Get("T-1")
	require.NoError(t, err)
	require.Len(t, got.Conversations, 1)

	require.NoError(t, f.s.UpWith("designer", UpOptions{Fresh: true}))
	f.status("designer", "idle", *f.now)
	f.rg.byPID[f.tm.up["designer"]].SessionID = "fresh-conversation"
	require.Equal(t, "sid-designer", f.s.State.Role("designer").LastSession, "kept until the fresh one works")

	opts, mode, err := f.s.TaskStart("designer#2", got, false, false)
	require.NoError(t, err)
	assert.Equal(t, "sid-designer", opts.Resume, mode)
	opts, _, err = f.s.TaskStart("designer#2", got, false, true)
	require.NoError(t, err)
	assert.Equal(t, "sid-designer", opts.Resume)
}

// The conversation an instance registered is the one it runs, before its first turn too: that one is passed over, the role's
// last one is not.
func TestTaskStartReadsTheRegisteredConversationBeforeItsFirstTurn(t *testing.T) {
	for _, sid := range []string{"previous-conversation", "sid-designer"} {
		t.Run(sid, func(t *testing.T) {
			f := fixtureWith(t, crewYAML)
			runtime, home := f.s.runtimeScope(f.s.Crew.Roles["designer"])
			require.NoError(t, f.s.Up("designer"))
			f.status("designer", "idle", *f.now)
			f.s.State.Role("designer").LastSession = "previous-conversation"
			got := task.Task{ID: "T-1", Conversations: []task.Conversation{{Node: f.s.Node, Crew: f.s.Crew.Name,
				CrewPath: f.s.Crew.Path, Role: "designer", Runtime: runtime, Home: home, Session: sid,
				Cwd: f.s.Crew.Roles["designer"].Dir}}}

			opts, mode, err := f.s.TaskStart("designer#2", got, false, false)
			require.NoError(t, err)
			if sid == "sid-designer" {
				assert.Equal(t, "fresh (its conversation runs at designer)", mode)
				assert.True(t, opts.Fresh)
			} else {
				assert.Equal(t, sid, opts.Resume, mode)
			}
		})
	}
}

// Two reopened tasks that recorded one conversation, started one after the other before the first instance registered: the
// second starts fresh, whether the first was started by this command or by another (nothing of it but the saved state).
func TestTaskStartPassesOverAConversationStartedBeforeItRegisters(t *testing.T) {
	for _, reload := range []bool{false, true} {
		t.Run(map[bool]string{false: "same command", true: "another command"}[reload], func(t *testing.T) {
			f := fixtureWith(t, crewYAML)
			runtime, home := f.s.runtimeScope(f.s.Crew.Roles["designer"])
			c := task.Conversation{Node: f.s.Node, Crew: f.s.Crew.Name, CrewPath: f.s.Crew.Path, Role: "designer",
				Runtime: runtime, Home: home, Session: "shared-old", Cwd: f.s.Crew.Roles["designer"].Dir}
			f.tk.list = []task.Task{{ID: "T-1", Role: "designer#2", State: task.Open, Conversations: []task.Conversation{c}},
				{ID: "T-2", Role: "designer#3", State: task.Open, Conversations: []task.Conversation{c}}}

			t1, err := f.tk.Get("T-1")
			require.NoError(t, err)
			started, why := f.s.StartOnTask(t1)
			require.True(t, started, why)
			require.Equal(t, "shared-old", f.s.Resumed("designer#2"))
			require.Nil(t, f.s.session("designer#2"), "not registered yet")
			if reload {
				f.s.resumed = nil
				reloadAcceptanceState(t, f)
			}

			t2, err := f.tk.Get("T-2")
			require.NoError(t, err)
			started, why = f.s.StartOnTask(t2)
			require.True(t, started, why)
			assert.Empty(t, f.s.Resumed("designer#3"))
			assert.NotContains(t, f.tm.argv["designer#3"], "shared-old")

			_, _, err = f.s.TaskStart("designer#3", t2, false, true)
			require.ErrorContains(t, err, "runs at designer#2")
		})
	}
}

// A task conversation recorded under an old name of the role (was:) is the role's: a start of the task continues it.
func TestTaskStartContinuesAConversationOfAnOldName(t *testing.T) {
	f := fixtureWith(t, crewYAML+"  dev:\n    was: [dev-beta]\n")
	require.NoError(t, f.s.Up("dev"))
	f.status("dev", "idle", *f.now)
	f.rg.context["sid-dev"] = 100
	f.tk.list = []task.Task{{ID: "T-1", Role: "dev", State: task.Open}}
	require.NoError(t, f.s.Down("dev", DownOptions{}))
	got, err := f.tk.Get("T-1")
	require.NoError(t, err)
	require.Len(t, got.Conversations, 1)

	// As the task was kept before the merge: under the old name, its conversation too.
	got.Role, got.Conversations[0].Role = "dev-beta", "dev-beta"

	opts, mode, err := f.s.TaskStart("dev", got, false, true)
	require.NoError(t, err)
	assert.Equal(t, "sid-dev", opts.Resume, mode)
	opts, _, err = f.s.TaskStart("dev", got, false, false)
	require.NoError(t, err)
	assert.False(t, opts.Fresh)
	assert.Equal(t, "sid-dev", opts.Resume)
}
