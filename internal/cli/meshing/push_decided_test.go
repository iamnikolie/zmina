package meshing_test

import (
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli/meshing"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/todolist"
	"github.com/stretchr/testify/assert"
)

// No notify_on mode pushes a decided item, blocking or not.
func TestPushNeverSendsADecidedItem(t *testing.T) {
	start := time.Date(2026, 11, 9, 10, 0, 0, 0, time.UTC)

	for _, modes := range []string{"[blocking]", "[ask]", "[reminder]", "[reminder, blocking, ask]"} {
		c := pushCrew(t, "notify_on: "+modes+"\n")
		st := shift.NewState()
		st.PushFrom = start

		// Even one that says it blocks, by hand or by a bug, and one that says it is a reminder's.
		decided := []todolist.Item{
			{ID: "A-1", Kind: "decided", Title: "a call", Created: start.Add(time.Minute)},
			{ID: "A-2", Kind: "decided", Title: "another", Blocks: "dev", Created: start.Add(time.Minute)},
			{ID: "A-3", Kind: "decided", Title: "a third", ByAlarm: true, Created: start.Add(time.Minute)},
		}
		assert.Empty(t, ids(meshing.PushDue(c, st, decided, start.Add(2*time.Minute))), modes)
		assert.Empty(t, st.Pushed, modes)

		// Beside one that is due (when the mode sends any), that one alone goes.
		want := []string{"A-4"}
		if modes == "[reminder]" {
			want = []string{}
		}

		check := todolist.Item{ID: "A-4", Kind: "check", Title: "login", Blocks: "dev", Created: start.Add(time.Minute)}
		assert.Equal(t, want, ids(meshing.PushDue(c, st, append(decided, check), start.Add(3*time.Minute))), modes)
	}
}
