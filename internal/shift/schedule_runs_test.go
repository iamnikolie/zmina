package shift

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/task"
)

// nightlyKey is the schedule key of the nightly role these tests run.
var nightlyKey = ScheduleKey("nightly", "0 22 * * *")

// nightly is a crew with a nightly run at 22:00 whose next run is counted (21:58); due is the beat that runs it.
func nightly(t *testing.T) (f fix, due func() []string) {
	t.Helper()

	f = fixtureWith(t, crewYAML+"  nightly:\n    schedule: \"0 22 * * *\"\n    prompt: run the harvest\n")
	*f.now = time.Date(2026, 10, 24, 21, 58, 0, 0, time.UTC)
	f.s.Tick()
	require.Equal(t, time.Date(2026, 10, 24, 22, 0, 0, 0, time.UTC), f.s.State.Role("nightly").NextRun)

	return f, func() []string {
		*f.now = f.now.Add(24 * time.Hour)

		return f.s.Tick()
	}
}

// held puts a task on the nightly role's ledger.
func (f fix) hold(t task.Task) {
	t.Role = "nightly"
	if t.State == "" {
		t.State = task.Open
	}

	f.tk.list = append(f.tk.list, t)
}

func taskOf(f fix, id string) task.Task {
	for _, t := range f.tk.list {
		if t.ID == id {
			return t
		}
	}

	return task.Task{}
}

// A run records its schedule's key, which the next run knows it by.
func TestAScheduledRunRecordsItsKey(t *testing.T) {
	f, due := nightly(t)
	due()
	require.Len(t, f.tk.list, 1)
	assert.Equal(t, nightlyKey, f.tk.list[0].Schedule)
}

// The role's own earlier run of the same schedule still open does not hold the next run: it is dropped, superseded by the
// new one, and its line that still waits in the queue is taken out.
func TestAScheduledRunSupersedesItsOwnEarlierRun(t *testing.T) {
	f, due := nightly(t)
	f.hold(task.Task{ID: "T-1", Asked: "run the harvest", By: "schedule", Schedule: nightlyKey})
	f.s.State.Role("nightly").Inbox = []string{"[zmina T-1, scheduled] run the harvest"}

	did := due()
	require.Len(t, f.tk.list, 2)

	old := taskOf(f, "T-1")
	assert.Equal(t, task.Dropped, old.State)
	require.NotNil(t, old.Closed)
	assert.Equal(t, "superseded by T-2", old.Closed.Note)
	assert.Equal(t, task.Dropped, old.Closed.State)
	assert.Equal(t, "superseded by T-2", old.Note)

	assert.Equal(t, task.Open, taskOf(f, "T-2").State)
	assert.Equal(t, []string{"[zmina T-2, scheduled] run the harvest"}, f.s.State.Role("nightly").Inbox,
		"the line of the run called off is taken out")
	assert.Contains(t, did, "nightly: scheduled run T-2 (supersedes T-1), started")
	assert.True(t, f.ev.has("nightly", "superseded"))
	assert.False(t, f.ev.has("nightly", "schedule-skipped"))
}

// The key, not the prompt's words, says which runs are the same schedule's: a reworded prompt still supersedes, a run of another
// schedule (the spec changed) holds, and a run recorded before the key was kept is taken as the role's one schedule's.
func TestTheScheduleKeyNotTheTextSaysWhatIsSuperseded(t *testing.T) {
	for name, c := range map[string]struct {
		run        task.Task
		superseded bool
	}{
		"reworded prompt, same key":      {task.Task{ID: "T-1", Asked: "older words", By: "schedule", Schedule: nightlyKey}, true},
		"recorded before the key":        {task.Task{ID: "T-1", Asked: "run the harvest", By: "schedule"}, true},
		"another schedule's key":         {task.Task{ID: "T-1", Asked: "run the harvest", By: "schedule", Schedule: ScheduleKey("nightly", "0 6 * * *")}, false},
		"same words, not the schedule's": {task.Task{ID: "T-1", Asked: "run the harvest", By: "dispatcher"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			f, due := nightly(t)
			f.hold(c.run)
			due()

			if c.superseded {
				assert.Equal(t, task.Dropped, taskOf(f, "T-1").State)
				assert.Len(t, f.tk.list, 2)

				return
			}

			assert.Equal(t, task.Open, taskOf(f, "T-1").State)
			assert.Len(t, f.tk.list, 1, "the run is skipped")
			assert.True(t, f.ev.has("nightly", "schedule-skipped"))
		})
	}
}

// A task that waits on a person does not hold a scheduled run: the role is idle for it. It stays waiting.
func TestAWaitingTaskDoesNotBlockAScheduledRun(t *testing.T) {
	f, due := nightly(t)
	f.hold(task.Task{ID: "T-1", Asked: "ask alex", By: "dispatcher", State: task.Waiting})

	did := due()
	require.Len(t, f.tk.list, 2)
	assert.Equal(t, task.Waiting, taskOf(f, "T-1").State, "it waits as before")
	assert.Equal(t, task.Open, taskOf(f, "T-2").State)
	assert.Contains(t, did, "nightly: scheduled run T-2, started")
}

// An open earlier run and a task waiting on a person: the run supersedes the one, leaves the other waiting, and goes.
func TestOpenScheduledTaskAndWaitingTask(t *testing.T) {
	f, due := nightly(t)
	f.hold(task.Task{ID: "T-1", Asked: "run the harvest", By: "schedule", Schedule: nightlyKey})
	f.hold(task.Task{ID: "T-2", Asked: "ask alex", By: "dispatcher", State: task.Waiting})

	due()
	require.Len(t, f.tk.list, 3)
	assert.Equal(t, task.Dropped, taskOf(f, "T-1").State)
	assert.Equal(t, "superseded by T-3", taskOf(f, "T-1").Closed.Note)
	assert.Equal(t, task.Waiting, taskOf(f, "T-2").State)
	assert.Equal(t, task.Open, taskOf(f, "T-3").State)
}

// A role busy with an open task of other work still skips its run, and an earlier run it holds beside it is left as it is: a
// skipped run supersedes nothing.
func TestBusyOpenNonScheduledTaskStillSkips(t *testing.T) {
	f, due := nightly(t)
	f.hold(task.Task{ID: "T-1", Asked: "run the harvest", By: "schedule", Schedule: nightlyKey})
	f.hold(task.Task{ID: "T-2", Asked: "a fix", By: "dispatcher"})

	did := due()
	assert.Len(t, f.tk.list, 2, "no run is recorded")
	assert.Equal(t, task.Open, taskOf(f, "T-1").State, "nothing is superseded by a run that did not go")
	assert.Contains(t, did, "nightly: scheduled run skipped, holds T-2")
	assert.Contains(t, f.s.State.Notes, "nightly: scheduled run skipped, still holds T-2")
	assert.True(t, f.ev.has("nightly", "schedule-skipped"))
}

// The second skip in a row of a schedule goes on the owner's todo as a look, once for the stretch of skips: a third skip adds
// none, nor does one after he closed it. The run that goes at last closes it; the next stretch puts up one of its own.
func TestASecondSkipInARowGoesOnTheOwnersTodoOnce(t *testing.T) {
	f, due := nightly(t)
	store := withTodo(f)
	f.hold(task.Task{ID: "T-1", Asked: "a fix", By: "dispatcher"})

	scheduled := func() []asks.Ask {
		all, _, err := store.Scan()
		require.NoError(t, err)

		var out []asks.Ask

		for _, a := range all {
			if a.By == scheduleAskBy {
				out = append(out, a)
			}
		}

		return out
	}

	due()
	assert.Empty(t, scheduled(), "one skip is only the dispatcher's")

	did := due()
	items := scheduled()
	require.Len(t, items, 1)
	assert.Equal(t, nightlyKey, items[0].Cond)
	assert.Equal(t, asks.Look, items[0].Class, "a look for his digest, not a decide")
	assert.Equal(t, asks.Check, items[0].Kind)
	assert.False(t, items[0].Decides())
	assert.Contains(t, items[0].Text, "T-1")
	assert.Contains(t, did, "nightly: scheduled run skipped, holds T-1; told the owner ("+items[0].ID+")")

	due()
	assert.Len(t, scheduled(), 1, "a third skip adds none")

	_, err := store.Close(items[0].ID, asks.Done, "seen", *f.now)
	require.NoError(t, err)
	due()
	assert.Len(t, scheduled(), 1, "nor one after the owner closed it, while the stretch lasts")

	// A fresh item of this stretch, open, is closed by the run that goes.
	_, err = store.Add(asks.Ask{Kind: asks.Check, Class: asks.Look, Title: "t", Text: "t", Role: "ticker", By: scheduleAskBy,
		Cond: nightlyKey}, *f.now)
	require.NoError(t, err)

	f.tk.list[0].State = task.Done
	due()
	require.Len(t, f.tk.list, 2, "the run goes")

	for _, a := range scheduled() {
		assert.False(t, a.Open(), "the run that went closes its item")
	}

	f.tk.list[0].State = task.Open
	f.tk.list[1].State = task.Done
	due()
	due()
	open := 0

	for _, a := range scheduled() {
		if a.Open() {
			open++
		}
	}

	assert.Equal(t, 1, open, "a new stretch of skips is told again")
}

// A role of fresh_each_run that holds a task waiting on a person keeps its conversation for the run: the answer comes back
// to it.
func TestFreshEachRunKeepsTheConversationOfAWaitingTask(t *testing.T) {
	f := polling(t, "    fresh_each_run: true\n", 80_000)
	f.tk.list = append(f.tk.list, task.Task{ID: "T-5", Role: "poller", Asked: "ask alex", State: task.Waiting, By: "dispatcher"})

	f.s.Tick()
	require.Len(t, f.tk.list, 3, "the run goes")
	assert.Empty(t, f.s.Restarts, "not restarted fresh")
	assert.NotContains(t, f.tm.typed["poller"], "/exit")
}

func TestScheduleOnlyPassesHumanWaitsAndOpenRuns(t *testing.T) {
	for name, tc := range map[string]struct {
		state  task.State
		on     string
		passes bool
	}{
		"owner":                {task.Waiting, "", true},
		"outside person":       {task.Waiting, "alex", true},
		"other seat":           {task.Waiting, "designer", false},
		"another task":         {task.Waiting, "T-8", false},
		"pace":                 {task.Waiting, task.PacedOn, false},
		"unknown active state": {"future", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			f, due := nightly(t)
			f.hold(task.Task{ID: "T-1", State: tc.state, On: tc.on, By: "schedule", Schedule: nightlyKey})
			due()
			assert.Equal(t, tc.state, f.tk.list[0].State)
			assert.Equal(t, tc.passes, len(f.tk.list) == 2)
			assert.Equal(t, !tc.passes, f.ev.has("nightly", "schedule-skipped"))
		})
	}
}

func TestScheduleRenamedRoleAndLegacyWaiting(t *testing.T) {
	f := fixtureWith(t, crewYAML+`  nightly:
    was: [evening]
    schedule: "0   22 * * *"
    prompt: run
`)
	store := &task.Store{Dir: t.TempDir(), Rename: f.s.Crew.Canonical}
	f.s.Tasks = store
	require.NoError(t, store.Put(task.Task{ID: "T-1", Role: "evening", By: "schedule", Schedule: ScheduleKey("evening", "0 22 * * *"), State: task.Open}))
	require.NoError(t, store.Put(task.Task{ID: "T-2", Role: "evening", State: "waiting-alex"}))
	f.s.Tick()
	*f.now = f.now.Add(24 * time.Hour)
	f.s.Tick()
	all, err := store.All()
	require.NoError(t, err)
	require.Len(t, all, 3)
	assert.Equal(t, task.Dropped, all[0].State)
	assert.Equal(t, task.Waiting, all[1].State)
	assert.Equal(t, nightlyKey, all[2].Schedule)
}

// A task write landed, then the state save failed. The old queue, including its failed head,
// must lose only the obsolete prompt and the retry must use the recorded task and prompt.
func TestScheduleRetriesAfterLedgerWritesBeforeQueueSave(t *testing.T) {
	f, due := nightly(t)
	f.hold(task.Task{ID: "T-1", Asked: "old prompt", By: "schedule"})
	rs := f.s.State.Role("nightly")
	const old = "[zmina T-1, scheduled] old prompt"
	rs.Inbox = []string{old, "keep this"}
	rs.Failed = []Failed{{Line: old}, {Line: "keep failure"}}
	rs.Attempts, rs.TriedAt = 2, *f.now
	before, err := json.Marshal(f.s.State)
	require.NoError(t, err)
	due()
	require.Len(t, f.tk.list, 2)
	require.Equal(t, task.Dropped, f.tk.list[0].State)

	f.s.State, _, err = decode(before)
	require.NoError(t, err)
	f.s.Crew.Roles["nightly"].Prompt = "changed after crash"
	f.s.Tick()
	rs = f.s.State.Role("nightly")
	require.Len(t, f.tk.list, 2)
	assert.Equal(t, []string{"keep this", "[zmina T-2, scheduled] run the harvest"}, rs.Inbox)
	assert.Equal(t, []Failed{{Line: "keep failure"}}, rs.Failed)
	assert.Zero(t, rs.Attempts)
	assert.True(t, rs.TriedAt.IsZero())
	assert.NotEqual(t, rs.ScheduleRun, f.tk.list[1].ScheduleRun)
}

type failScheduleAdd struct{ *fakeTasks }

func (failScheduleAdd) Add(task.Task, time.Time) (task.Task, error) {
	return task.Task{}, errors.New("disk full")
}

func TestScheduleRetriesFailedLedgerWritesWithoutLosingRunOrSkip(t *testing.T) {
	f, due := nightly(t)
	store := withTodo(f)
	f.hold(task.Task{ID: "T-1", By: "schedule", Schedule: nightlyKey})
	f.hold(task.Task{ID: "T-2", By: "dispatcher"})
	due()
	due()
	require.Len(t, store.Pending(), 1)
	f.tk.list[1].State = task.Done
	rs := f.s.State.Role("nightly")
	next := rs.NextRun
	f.s.Tasks = failScheduleAdd{f.tk}
	due()
	require.Equal(t, next, rs.NextRun)
	assert.NotEmpty(t, rs.SkipNoted)
	require.Len(t, f.tk.list, 2)
	assert.Equal(t, task.Open, f.tk.list[0].State)
	assert.Len(t, store.Pending(), 1)

	f.s.Tasks = putFails{f.tk}
	f.s.Tick()
	require.Len(t, f.tk.list, 3)
	assert.Equal(t, next, rs.NextRun)
	assert.Empty(t, rs.Inbox)
	assert.Len(t, store.Pending(), 1)
	f.s.Tasks = f.tk
	f.s.Tick()
	require.Len(t, f.tk.list, 3)
	assert.Equal(t, task.Dropped, f.tk.list[0].State)
	assert.Equal(t, "superseded by T-3", f.tk.list[0].Closed.Note)
	assert.Equal(t, []string{"[zmina T-3, scheduled] run the harvest"}, rs.Inbox)
	assert.True(t, rs.NextRun.After(*f.now))
	assert.Empty(t, rs.SkipNoted)
	assert.Empty(t, store.Pending())
}

type failScheduleClose struct{ *asks.Store }

func (failScheduleClose) Close(string, asks.State, string, time.Time) (asks.Ask, error) {
	return asks.Ask{}, errors.New("disk full")
}

func TestScheduleRetriesMissedNoticeAndCloseBeforeNextRun(t *testing.T) {
	f, due := nightly(t)
	store := withTodo(f)
	f.s.Asks = failingTodo{store}
	f.hold(task.Task{ID: "T-1", By: "dispatcher"})
	due()
	due()
	require.Empty(t, store.Pending())
	f.s.Asks = store
	f.s.Tick()
	require.Len(t, store.Pending(), 1)

	f.s.Asks = failScheduleClose{store}
	f.tk.list[0].State = task.Done
	due()
	require.Len(t, store.Pending(), 1)
	f.s.Asks = store
	f.s.Tick()
	assert.Empty(t, store.Pending())
	assert.Len(t, f.tk.list, 2)
}

func TestScheduleSkipReceiptSurvivesInterruptedSaveAndClockChanges(t *testing.T) {
	f, due := nightly(t)
	store := withTodo(f)
	f.hold(task.Task{ID: "T-1", By: "dispatcher"})
	due()
	raw, err := json.Marshal(f.s.State)
	require.NoError(t, err)
	due()
	opened := store.Pending()
	require.Len(t, opened, 1)
	_, err = store.Close(opened[0].ID, asks.Done, "seen", *f.now)
	require.NoError(t, err)

	f.s.State, _, err = decode(raw)
	require.NoError(t, err)
	f.s.Tick()
	assert.Empty(t, store.Pending(), "a closed look still receipts this stretch")

	// The old look's clock can be ahead of the run without silencing a later stretch.
	old, err := store.Get(opened[0].ID)
	require.NoError(t, err)
	old.Created = f.now.Add(30 * 24 * time.Hour)
	require.NoError(t, store.Put(old))
	f.tk.list[0].State = task.Done
	due()
	f.tk.list[0].State = task.Open
	due()
	due()
	require.Len(t, store.Pending(), 1)
	assert.NotEqual(t, old.Receipt, store.Pending()[0].Receipt)
}

func TestScheduleChangeClearsTheOldSkipStretch(t *testing.T) {
	f, due := nightly(t)
	store := withTodo(f)
	f.hold(task.Task{ID: "T-1", By: "dispatcher"})
	due()
	due()
	require.Len(t, store.Pending(), 1)
	f.s.Crew.Timezone = "UTC"
	f.s.Tick()
	assert.Empty(t, store.Pending())
	due()
	assert.Empty(t, store.Pending(), "first skip of the new schedule")
	due()
	require.Len(t, store.Pending(), 1)
	assert.Equal(t, nightlyKey+" @UTC", store.Pending()[0].Cond)
}

func TestScheduledRunUpgradesVersion10BeforeFirstWrite(t *testing.T) {
	f, _ := nightly(t)
	st, _, err := decode([]byte(`{"version":10,"roles":{"nightly":{"next_spec":"0 22 * * *","next_run":"2026-10-24T21:57:00Z","skip_noted":"T-1","batched_at":"2026-10-24T21:00:00Z"}}}`))
	require.NoError(t, err)
	f.s.State = st
	rs := st.Role("nightly")
	require.False(t, rs.BatchedAt.IsZero())
	require.Empty(t, rs.ScheduleRun)
	f.hold(task.Task{ID: "T-1", By: "dispatcher"})
	store := withTodo(f)
	var saved string
	f.s.Flush = func() error {
		if saved == "" && rs.ScheduleRun != "" {
			assert.Empty(t, store.Pending())
			saved = rs.ScheduleRun
		}
		return nil
	}
	f.s.Tick()
	require.NotEmpty(t, saved)
	require.Len(t, store.Pending(), 1)
	assert.Equal(t, saved, store.Pending()[0].Receipt)
}

func TestScheduleRequiresAnOutstandingOwnerWait(t *testing.T) {
	for _, mark := range []string{"answered", "ignored"} {
		t.Run(mark, func(t *testing.T) {
			f, due := nightly(t)
			f.s.Crew.Owner = []string{"alex"}
			waiting := task.Task{ID: "T-1", State: task.Waiting, On: "@Alex", Updated: f.now.Add(-time.Hour)}
			if mark == "answered" {
				waiting.Answered = *f.now
			} else {
				waiting.Ignored = *f.now
			}
			f.hold(waiting)
			due()
			require.Len(t, f.tk.list, 1)
			assert.True(t, f.ev.has("nightly", "schedule-skipped"))
			f.tk.list[0].Updated = *f.now
			due()
			require.Len(t, f.tk.list, 2)
			assert.Equal(t, task.Waiting, f.tk.list[0].State)
		})
	}
}

func TestScheduleRespectsChangesToInterruptedRun(t *testing.T) {
	for _, change := range []string{"moved", "closed", "waiting"} {
		t.Run(change, func(t *testing.T) {
			f, due := nightly(t)
			rs := f.s.State.Role("nightly")
			f.hold(task.Task{ID: "T-1", By: "schedule", Schedule: nightlyKey, ScheduleRun: rs.ScheduleRun})
			switch change {
			case "moved":
				f.tk.list[0].Role = "designer"
			case "closed":
				f.tk.list[0].State = task.Done
			case "waiting":
				f.tk.list[0].State = task.Waiting
			}
			before := f.tk.list[0]
			due()
			require.Equal(t, []task.Task{before}, f.tk.list)
			assert.Empty(t, rs.Inbox)
			assert.True(t, rs.NextRun.After(*f.now))
		})
	}
}

func TestScheduleRemovalClosesOnlyItsOwnLook(t *testing.T) {
	f, due := nightly(t)
	store := withTodo(f)
	f.hold(task.Task{ID: "T-1", By: "dispatcher"})
	due()
	due()
	require.Len(t, store.Pending(), 1)
	other, err := store.Add(asks.Ask{Kind: asks.Check, Class: asks.Look, Title: "another schedule", By: scheduleAskBy,
		Cond: ScheduleKey("nightly", "0 6 * * *")}, *f.now)
	require.NoError(t, err)
	f.s.Crew.Roles["nightly"].Schedule = ""
	reload(t, f.s)
	f.s.Tick()
	require.Len(t, store.Pending(), 1)
	assert.Equal(t, other.ID, store.Pending()[0].ID)
	assert.Empty(t, f.s.State.Role("nightly").SkipNoted)
}

func TestScheduleReadErrorDoesNotConsumeRun(t *testing.T) {
	f, due := nightly(t)
	f.tk.allErr = errors.New("unavailable")
	next := f.s.State.Role("nightly").NextRun
	due()
	assert.Empty(t, f.tk.list)
	assert.Equal(t, next, f.s.State.Role("nightly").NextRun)
	f.tk.allErr = nil
	f.s.Tick()
	require.Len(t, f.tk.list, 1)
}

func TestScheduleDoesNotDropTasksFiledByARoleNamedSchedule(t *testing.T) {
	for _, role := range []string{"  schedule: {}\n", "  planner:\n    was: [schedule]\n"} {
		f := fixtureWith(t, crewYAML+role+"  nightly:\n    schedule: \"0 22 * * *\"\n    prompt: run\n")
		f.hold(task.Task{ID: "T-1", Asked: "check the report", By: "schedule"})
		f.s.Tick()
		*f.now = f.now.Add(24 * time.Hour)
		f.s.Tick()
		require.Len(t, f.tk.list, 1)
		assert.Equal(t, task.Open, f.tk.list[0].State)

		f.tk.list[0].Schedule = nightlyKey
		*f.now = f.now.Add(24 * time.Hour)
		f.s.Tick()
		require.Len(t, f.tk.list, 2)
		assert.Equal(t, task.Dropped, f.tk.list[0].State)
	}
}
