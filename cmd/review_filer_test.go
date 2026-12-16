package cmd

import (
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/review"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

// filedTask records a task for role with a worktree and a commit in it, filed by filer (a role's session), and returns its id.
func filedTask(t *testing.T, file, filer, role string) string {
	t.Helper()

	as(t, filer)

	out, _, err := zm(t, file, "task", "new", role, "--repo", "api", "--worktree", "fix the login form")
	require.NoError(t, err)

	id := strings.Fields(out)[0]
	commit(t, strings.Fields(strings.SplitN(out, "worktree ", 2)[1])[0], "work-"+id)

	return id
}

// An accept is told to the task's filer too, in one line queued for it about the task, naming the accepted head; the
// dispatcher hears it as before.
func TestAnAcceptIsToldToTheFiler(t *testing.T) {
	file := reviewCrew(t, reviewSeats+"  lead: {}\n", "auto_review: on\n")
	id := filedTask(t, file, "lead", "dev")
	require.Equal(t, "lead", readTask(t, file, id).By)
	closeAs(t, file, "dev", id, "--note", "shipped")

	out := closeAs(t, file, "reviewer", "T-2", "--verdict", "accept", "--note", "fine")
	assert.Contains(t, out, "review: told lead, who filed T-1\n")

	head := readTask(t, file, "T-2").Review.Head
	require.NotEmpty(t, head)

	assert.Equal(t, []string{"reviewer: T-1 accepted in review T-2 (round 1): fine (zmina task show T-1)"}, dispatcherLines(t, file))

	lines := inboxOf(t, file, "lead")
	require.Len(t, lines, 1)
	assert.Contains(t, lines[0], "T-1 accepted in review T-2 at "+head[:8]+": fix the login form; it is not merged yet (zmina task show T-1)")

	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: file}}
	require.NoError(t, a.ReadState(func(s *shift.Shift) error {
		cards := shift.ReadCards(s.Crew.Layout(), "lead")
		require.NotEmpty(t, cards)
		assert.Equal(t, "T-1", cards[len(cards)-1].Task, "the line is about the task, so a newer line on it marks it")
		assert.Equal(t, "zmina", cards[len(cards)-1].From)

		return nil
	}))

	// Told once: the review's step run again tells nobody again.
	closeAs(t, file, "reviewer", "T-2", "--verdict", "accept", "--note", "fine")
	assert.Len(t, inboxOf(t, file, "lead"), 1)
}

// With the merge loop on for the task's repository, the filer's line says the loop takes it.
func TestAnAcceptToldToTheFilerNamesTheLoop(t *testing.T) {
	file := reviewCrew(t, reviewSeats+"  lead: {}\n", "auto_review: on\nloop: {repo: api}\n")
	id := filedTask(t, file, "lead", "dev")
	closeAs(t, file, "dev", id, "--note", "shipped")
	closeAs(t, file, "reviewer", "T-2", "--verdict", "accept", "--note", "fine")

	lines := inboxOf(t, file, "lead")
	require.Len(t, lines, 1)
	assert.Contains(t, lines[0], ": fix the login form; the merge loop takes it (zmina task show T-1)")
}

// A task the owner filed, or the dispatcher, is told to nobody but the dispatcher.
func TestAnAcceptOfTheOwnersOrTheDispatchersTaskGoesToTheDispatcherAlone(t *testing.T) {
	for _, filer := range []string{"", "dispatcher"} {
		t.Run("by "+filer, func(t *testing.T) {
			file := reviewCrew(t, reviewSeats+"  lead: {}\n", "auto_review: on\n")
			id := filedTask(t, file, filer, "dev")
			closeAs(t, file, "dev", id, "--note", "shipped")

			out := closeAs(t, file, "reviewer", "T-2", "--verdict", "accept", "--note", "fine")
			assert.NotContains(t, out, "told ")
			assert.Len(t, dispatcherLines(t, file), 1)

			for _, role := range []string{"dispatcher", "lead", "dev"} {
				for _, line := range inboxOf(t, file, role) {
					assert.NotContains(t, line, "accepted in review", role)
				}
			}
		})
	}
}

// review.Filer names a live role of this crew here, never the owner, zmina, the dispatcher, the author, a role gone from the
// crew file or a copy gone down.
func TestReviewFilerSkips(t *testing.T) {
	file := reviewCrew(t, reviewSeats+"  lead: {}\n", "auto_review: on\n")
	withRole(t, file, "dev#2", func(rs *shift.RoleState) { rs.Instance = true })

	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: file}}
	require.NoError(t, a.ReadState(func(s *shift.Shift) error {
		for by, want := range map[string]string{
			"lead":       "lead",
			"dev#2":      "dev#2",
			"hand":       "",
			"ui":         "",
			"owner":      "",
			"zmina":      "",
			"ticker":     "",
			"dispatcher": "",
			"dev":        "",
			"olddev":     "",
			"lead#3":     "",
			"lead@alpha": "",
			"":           "",
		} {
			assert.Equal(t, want, review.Filer(s, task.Task{ID: "T-1", Role: "dev", By: by}), "by %q", by)
		}

		return nil
	}))
}
