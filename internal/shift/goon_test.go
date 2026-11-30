package shift

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/task"
)

// onLedger moves the fixture's tasks into a task store on disk and gives the ledger the commands write them through, so a
// role's zmina task set and zmina task checkpoint change T-1 as they do in a crew.
func onLedger(t *testing.T, f fix) *ledger.Ledger {
	t.Helper()

	store := &task.Store{Dir: filepath.Join(t.TempDir(), "tasks")}
	for _, tk := range f.tk.list {
		require.NoError(t, store.Put(tk))
	}

	f.s.Tasks = store

	return &ledger.Ledger{Store: store, Dispatcher: f.s.Crew.Dispatcher, Now: f.s.Now}
}

// checkpointOn saves the role's checkpoint of a task as zmina task checkpoint does: bound to the task as it stands.
func checkpointOn(t *testing.T, f fix, l *ledger.Ledger, id string) {
	t.Helper()

	tk, err := l.Store.Get(id)
	require.NoError(t, err)
	r, err := f.s.Role(tk.Role)
	require.NoError(t, err)

	shape := f.s.Crew.HandoffFor(r)
	values := map[string]string{}
	for _, sec := range shape.Sections {
		values[sec.Name] = "logo half drawn; next the icons"
	}

	at := f.s.Now().UTC()
	ref, err := record.Save(f.s.Crew.StateDir(), record.Document{Version: 1, Kind: "checkpoint", Task: id, Role: tk.Role,
		By: tk.Role, At: at, Shape: shape, Values: values})
	require.NoError(t, err)

	tk.Checkpoint, tk.Updated, tk.CheckpointTaskUpdated = &ref, at, at
	require.NoError(t, l.Store.Put(tk))
}

// asked is turnEnding at 262k with T-1 on a ledger: the turn's end asked designer for its note, and the request showed.
func asked(t *testing.T) (fix, *fakePeer, *ledger.Ledger) {
	t.Helper()

	f, p := turnEnding(t, "", 262_000)
	l := onLedger(t, f)

	f.s.TurnEnd("designer", "sid-designer")
	require.True(t, f.ev.has("designer", "restart-asked"))
	p.showAll()

	return f, p, l
}

// noteTurn is the turn designer writes its note in: what it writes, then the turn ends and it waits.
func noteTurn(t *testing.T, f fix, write func()) {
	t.Helper()

	*f.now = f.now.Add(40 * time.Second)
	write()
	f.status("designer", "idle", *f.now)
	f.rg.endedAt["sid-designer"] = *f.now
	f.s.TurnEnd("designer", "sid-designer")
}

// The role saves its checkpoint and then, in the same second, says where it stands with its own task set: the note is
// still the one it starts from, and it is restarted with it. Before, that set moved the task's Updated past the
// checkpoint's, the note counted as stale, and the restart was given up after ten minutes.
func TestRestartTakesTheNoteFollowedByTheRolesOwnTaskSet(t *testing.T) {
	f, _, l := asked(t)

	noteTurn(t, f, func() {
		checkpointOn(t, f, l, "T-1")
		*f.now = f.now.Add(time.Second / 2)
		_, err := l.Set("T-1", ledger.Change{State: task.Open, Note: "checkpoint saved; waiting for the restart", By: "designer"})
		require.NoError(t, err)
	})

	*f.now = f.now.Add(restartDueSettle)
	did := f.s.Tick()
	require.Len(t, f.s.Restarts, 1, "%v", did)
	assert.Equal(t, []string{"T-1"}, f.s.Restarts[0].Tasks)
	assert.False(t, f.ev.has("designer", "restart-off"))
}

// A change by anyone else after the checkpoint still voids it: no note, the restart is given up, and the role that sat
// waiting for it is told to go on with its task.
func TestRestartNoteVoidedByTheDispatcherThenToldToGoOn(t *testing.T) {
	f, p, l := asked(t)

	noteTurn(t, f, func() {
		checkpointOn(t, f, l, "T-1")
		*f.now = f.now.Add(time.Second / 2)
		_, err := l.Set("T-1", ledger.Change{Note: "the owner wants the icons first", By: "dispatcher"})
		require.NoError(t, err)
	})

	*f.now = f.now.Add(restartNoteWait)
	did := f.s.Tick()
	assert.Empty(t, f.s.Restarts)
	assert.Equal(t, "sid-designer", f.s.State.Role("designer").RestartGaveUp)
	assert.Contains(t, strings.Join(f.s.State.Notes, "|"), "designer: wrote no note within 10m0s")
	assert.Contains(t, did, "designer: restart called off, no note within 10m0s; told to go on")

	want := "[zmina] go on: restart called off, no note within 10m0s; go on with T-1 (zmina task show T-1; your last " +
		"checkpoint: zmina task checkpoint T-1)."
	require.Contains(t, p.posted["sid-designer"], want, "posted at the beat it was called off")
	assert.Equal(t, 1, f.ev.count("designer", "go-on"))
	require.NotNil(t, f.s.State.Role("designer").GoOn)
	assert.Equal(t, []string{"T-1"}, f.s.State.Role("designer").GoOn.Tasks)

	for range 3 {
		*f.now = f.now.Add(time.Minute)
		f.s.Tick()
	}

	assert.Equal(t, 1, sameLines(p.posted["sid-designer"], want), "once")
	assert.Equal(t, 1, f.ev.count("designer", "go-on"))
}

func sameLines(lines []string, line string) int {
	n := 0

	for _, l := range lines {
		if l == line {
			n++
		}
	}

	return n
}

// givenUp is the restart of designer given up for want of a note, at a beat with designer as the case leaves it.
func givenUp(t *testing.T, set func(f fix)) (fix, *fakePeer) {
	t.Helper()

	f, p := turnEnding(t, "", 262_000)
	f.s.TurnEnd("designer", "sid-designer")
	require.True(t, f.ev.has("designer", "restart-asked"))
	p.showAll()

	*f.now = f.now.Add(restartNoteWait)
	f.idle("designer", 270_000, 5*time.Second)
	f.rg.endedAt["sid-designer"] = f.now.Add(-5 * time.Second)

	if set != nil {
		set(f)
	}

	f.s.Tick()
	require.True(t, f.ev.has("designer", "restart-off"))

	return f, p
}

// No line to go on for a task that waits, to a role that is busy (it is at work anyway), or with a line already waiting
// for it, or while the owner talks with it.
func TestGoOnOnlyToAnIdleRoleWithAnOpenTask(t *testing.T) {
	for name, set := range map[string]func(f fix){
		"waiting": func(f fix) { f.tk.list[0].State = task.Waiting },
		"busy":    func(f fix) { f.status("designer", "busy", *f.now) },
		"a line waits": func(f fix) {
			f.s.enqueue("designer", "[alex] the icons too", Facts{From: "alex"})
		},
		"a draft": func(f fix) { f.tm.drafts["designer"] = "one more" },
	} {
		t.Run(name, func(t *testing.T) {
			f, p := givenUp(t, set)

			assert.False(t, f.ev.has("designer", "go-on"))
			assert.Nil(t, f.s.State.Role("designer").GoOn)

			for _, line := range p.posted["sid-designer"] {
				assert.False(t, strings.HasPrefix(line, goOnOpening), line)
			}
		})
	}
}

// After the ticker's /compact took, a role holding an open task that had no turn since is told to go on; one that went
// on by itself (a turn after the compaction) is not.
func TestGoOnAfterTheTickerCompacted(t *testing.T) {
	compacted := func(t *testing.T, after time.Duration) fix {
		t.Helper()

		f := fixtureWith(t, trimCrew)
		require.NoError(t, f.s.Up("dev"))

		*f.now = f.now.Add(3 * time.Minute)
		f.rg.context["sid-dev"] = 120_000
		f.tk.list = []task.Task{{ID: "T-4", Role: "dev", State: task.Open}}
		f.status("dev", "idle", f.now.Add(-10*time.Minute))
		f.rg.endedAt["sid-dev"] = f.now.Add(-10 * time.Minute)

		f.s.Tick()
		require.Equal(t, []string{"/compact"}, f.tm.typed["dev"])

		*f.now = f.now.Add(time.Minute)
		f.rg.compacted["sid-dev"] = *f.now
		f.rg.context["sid-dev"] = 0

		if after > 0 {
			f.rg.endedAt["sid-dev"] = f.now.Add(after)
			f.rg.context["sid-dev"] = 60_000
		}

		*f.now = f.now.Add(time.Minute)
		f.s.Tick()

		return f
	}

	f := compacted(t, 0)
	want := "[zmina] go on: your conversation was compacted; go on with T-4 (zmina task show T-4; your last checkpoint: " +
		"zmina task checkpoint T-4)."
	assert.Equal(t, []string{want}, f.s.State.Role("dev").Inbox)
	assert.True(t, f.ev.has("dev", "go-on"))

	*f.now = f.now.Add(time.Minute)
	f.s.Tick()
	*f.now = f.now.Add(time.Minute)
	f.s.Tick()
	assert.Equal(t, []string{"/compact", want}, f.tm.typed["dev"], "once")

	f = compacted(t, 30*time.Second)
	assert.Empty(t, f.s.State.Role("dev").Inbox, "it went on by itself")
	assert.False(t, f.ev.has("dev", "go-on"))
}

// toldToGoOn is designer given up for want of a note and told to go on: the line posted and shown, its turn not yet begun.
func toldToGoOn(t *testing.T) (fix, *fakePeer) {
	t.Helper()

	f, p := givenUp(t, nil)
	require.NotNil(t, f.s.State.Role("designer").GoOn)
	p.showAll()

	return f, p
}

// The line did not get it going: it took the line, ended that turn with T-1 still open and sat idle. The dispatcher hears
// of it once, ten minutes after that turn's end.
func TestStalledAfterGoOnIsToldOnce(t *testing.T) {
	f, _ := toldToGoOn(t)

	*f.now = f.now.Add(time.Minute)
	f.status("designer", "idle", *f.now)
	f.rg.endedAt["sid-designer"] = *f.now
	f.s.Tick()

	*f.now = f.now.Add(goOnStall - time.Minute)
	f.s.Tick()
	assert.False(t, f.ev.has("designer", "stalled"), "nine minutes")

	*f.now = f.now.Add(time.Minute)
	did := f.s.Tick()
	note := "designer: holds T-1 open and sat idle 10m after zmina told it to go on (restart called off, no note within 10m0s); " +
		"look at it: zmina --crew " + shellWord(f.s.Crew.Path) + " peek " + shellWord("designer")
	assert.Contains(t, did, note)
	assert.Equal(t, 1, sameLines(f.s.State.Notes, note))
	assert.Nil(t, f.s.State.Role("designer").GoOn)

	*f.now = f.now.Add(time.Hour)
	f.s.Tick()
	assert.Equal(t, 1, f.ev.count("designer", "stalled"), "once an episode")
}

// It went on: a turn after the one the line began, the task no longer open, another conversation; or someone is typing
// to it. Nothing is said.
func TestStalledNotSaidOnceItWentOn(t *testing.T) {
	for name, move := range map[string]func(f fix){
		"another turn": func(f fix) {
			*f.now = f.now.Add(5 * time.Minute)
			f.status("designer", "idle", *f.now)
			f.rg.endedAt["sid-designer"] = *f.now
			f.s.Tick()
		},
		"waiting":   func(f fix) { f.tk.list[0].State = task.Waiting },
		"done":      func(f fix) { f.tk.list[0].State = task.Done },
		"restarted": func(f fix) { f.newSession("designer", "sid-fresh") },
		"a draft":   func(f fix) { f.tm.drafts["designer"] = "half a line" },
	} {
		t.Run(name, func(t *testing.T) {
			f, _ := toldToGoOn(t)

			*f.now = f.now.Add(time.Minute)
			f.status("designer", "idle", *f.now)
			f.rg.endedAt["sid-designer"] = *f.now
			f.s.Tick()

			move(f)

			for range 3 {
				*f.now = f.now.Add(goOnStall)
				f.s.Tick()
			}

			assert.False(t, f.ev.has("designer", "stalled"))
		})
	}
}

// A state written before GoOn, or before GoOnDue, reads as it is.
func TestGoOnIsOptionalInTheState(t *testing.T) {
	st, _, err := decode([]byte(`{"version":5,"roles":{"dev":{"up":true}}}`))
	require.NoError(t, err)
	assert.Nil(t, st.Roles["dev"].GoOn)

	st, _, err = decode([]byte(`{"version":6,"roles":{"dev":{"up":true,"go_on":{"at":"2026-11-30T10:00:00Z",` +
		`"session":"sid-dev","tasks":["T-4"],"why":"your conversation was compacted"}}}}`))
	require.NoError(t, err)
	require.NotNil(t, st.Roles["dev"].GoOn)
	assert.Nil(t, st.Roles["dev"].GoOnDue)
}

// compactedT4 is dev compacted by the ticker with T-4 (and the tasks given) open and no turn since: the beat that saw the
// compaction take has just run. Before it, set runs (a draft in the way); busy keeps dev's status busy all along, as a
// background shell it started does, though its last turn is over.
func compactedT4(t *testing.T, busy bool, set func(f fix), tasks ...task.Task) fix {
	t.Helper()

	f := fixtureWith(t, trimCrew)
	require.NoError(t, f.s.Up("dev"))

	*f.now = f.now.Add(3 * time.Minute)
	f.rg.context["sid-dev"] = 120_000
	f.tk.list = append([]task.Task{{ID: "T-4", Role: "dev", State: task.Open}}, tasks...)
	f.status("dev", "idle", f.now.Add(-10*time.Minute))
	f.rg.endedAt["sid-dev"] = f.now.Add(-10 * time.Minute)

	if busy {
		f.status("dev", "busy", f.now.Add(-10*time.Minute))
	}

	f.s.Tick()
	require.Equal(t, []string{"/compact"}, f.tm.typed["dev"])

	*f.now = f.now.Add(time.Minute)
	f.rg.compacted["sid-dev"] = *f.now
	f.rg.context["sid-dev"] = 0

	if set != nil {
		set(f)
	}

	*f.now = f.now.Add(time.Minute)
	f.s.Tick()
	require.False(t, f.s.State.Role("dev").TrimPending)

	return f
}

const goOnT4 = "[zmina] go on: your conversation was compacted; go on with T-4 (zmina task show T-4; your last checkpoint: " +
	"zmina task checkpoint T-4)."

// A go-on line queued for a task that is no longer open there by the time it would go (done, waiting, handed to another
// role) is retired with its card, at the beat and at a delivery pass alike: it would wake a seat whose work is over, or
// tell it to go on with work that waits.
func TestGoOnRetiredBeforeDelivery(t *testing.T) {
	for name, set := range map[string]func(tk *task.Task){
		"done":    func(tk *task.Task) { tk.State = task.Done },
		"waiting": func(tk *task.Task) { tk.State = task.Waiting },
		"handed":  func(tk *task.Task) { tk.Role = "designer" },
	} {
		for _, pass := range []string{"beat", "delivery pass"} {
			t.Run(name+" "+pass, func(t *testing.T) {
				f := compactedT4(t, false, nil)
				require.Equal(t, []string{goOnT4}, f.s.State.Role("dev").Inbox)

				set(&f.tk.list[0])
				*f.now = f.now.Add(time.Minute)

				if pass == "beat" {
					f.s.Tick()
				} else {
					assert.Empty(t, f.s.FlushInbox("dev"))
				}

				rs := f.s.State.Role("dev")
				assert.Equal(t, []string{"/compact"}, f.tm.typed["dev"], "never typed")
				assert.Empty(t, rs.Inbox)
				assert.Nil(t, rs.GoOn)
				assert.True(t, f.ev.has("dev", "go-on-retired"))

				c := cardOn(t, f, "dev", goOnT4)
				require.NotNil(t, c.Closed)
				assert.Equal(t, ClosedDropped, c.Closed.How)
			})
		}
	}
}

// A go-on line is for the conversation it was queued in: one that changed before it went retires it.
func TestGoOnRetiredWhenSessionChanges(t *testing.T) {
	f := compactedT4(t, false, nil)
	require.Len(t, f.s.State.Role("dev").Inbox, 1)

	f.newSession("dev", "sid-fresh")
	*f.now = f.now.Add(time.Minute)
	f.s.Tick()

	assert.Equal(t, []string{"/compact"}, f.tm.typed["dev"], "the go-on line belongs to the old conversation")
	assert.Nil(t, f.s.State.Role("dev").GoOn)
	assert.True(t, f.ev.has("dev", "go-on-retired"))
}

// A go-on line for two tasks, one of which closed before it went, goes for the one still open, with a card of its own.
func TestGoOnRenewedForTheTasksStillOpen(t *testing.T) {
	f := compactedT4(t, false, nil, task.Task{ID: "T-5", Role: "dev", State: task.Open})
	both := goOnLine("your conversation was compacted", []string{"T-4", "T-5"})
	require.Equal(t, []string{both}, f.s.State.Role("dev").Inbox)

	f.tk.list[0].State = task.Done
	*f.now = f.now.Add(time.Minute)
	f.s.Tick()

	want := goOnLine("your conversation was compacted", []string{"T-5"})
	assert.Equal(t, []string{"/compact", want}, f.tm.typed["dev"])
	assert.Equal(t, []string{"T-5"}, f.s.State.Role("dev").GoOn.Tasks)
	assert.True(t, f.ev.has("dev", "go-on-renewed"))
	assert.Equal(t, ClosedDropped, cardOn(t, f, "dev", both).Closed.How)
}

// A go-on line that could not be typed and sits on the failed list is dropped from it once its task is done: zmina queue
// never offers it again.
func TestGoOnRetiredFromTheFailedList(t *testing.T) {
	f := compactedT4(t, false, nil)
	f.tm.typeErr = errNotTyped("tmux: no server")

	for range typeTries {
		f.s.deliverInbox("dev", *f.now)
		*f.now = f.now.Add(countedGap)
	}

	rs := f.s.State.Role("dev")
	require.Len(t, rs.Failed, 1)
	require.Equal(t, goOnT4, rs.Failed[0].Line)

	f.tm.typeErr = nil
	f.s.pruneTaskInbox("dev")
	assert.Len(t, rs.Failed, 1, "its task is still open")

	f.tk.list[0].State = task.Done
	f.s.pruneTaskInbox("dev")
	assert.Empty(t, rs.Failed)
}

// A compaction that ends while a background shell keeps the role's status busy owes it the line to go on: it is told once
// its status is idle, with no turn of its own in between.
func TestGoOnAfterBackgroundCompaction(t *testing.T) {
	f := compactedT4(t, true, nil)

	rs := f.s.State.Role("dev")
	assert.Empty(t, rs.Inbox, "busy: not yet")
	require.NotNil(t, rs.GoOnDue)
	assert.Equal(t, "sid-dev", rs.GoOnDue.Session)

	*f.now = f.now.Add(time.Minute)
	f.s.Tick()
	assert.Empty(t, rs.Inbox, "still busy")

	f.status("dev", "idle", *f.now)

	for range 12 {
		*f.now = f.now.Add(time.Minute)
		f.s.Tick()
	}

	assert.True(t, f.ev.has("dev", "go-on"))
	assert.Equal(t, 1, sameLines(f.tm.typed["dev"], goOnT4), "once")
	assert.Nil(t, rs.GoOnDue)
}

// The line owed is dropped once it no longer holds: a turn ended after the compaction (the background work's end woke the
// role, and it went on), its task closed or waits, another conversation.
func TestGoOnOwedIsDroppedOnceItNoLongerHolds(t *testing.T) {
	for name, set := range map[string]func(f fix){
		"a turn ended":         func(f fix) { f.rg.endedAt["sid-dev"] = *f.now },
		"done":                 func(f fix) { f.tk.list[0].State = task.Done },
		"waiting":              func(f fix) { f.tk.list[0].State = task.Waiting },
		"another conversation": func(f fix) { f.newSession("dev", "sid-fresh") },
	} {
		t.Run(name, func(t *testing.T) {
			f := compactedT4(t, true, nil)
			require.NotNil(t, f.s.State.Role("dev").GoOnDue)

			*f.now = f.now.Add(time.Minute)
			f.status("dev", "idle", *f.now)
			set(f)

			for range 12 {
				*f.now = f.now.Add(time.Minute)
				f.s.Tick()
			}

			assert.False(t, f.ev.has("dev", "go-on"))
			assert.True(t, f.ev.has("dev", "go-on-void"))
			assert.Nil(t, f.s.State.Role("dev").GoOnDue)
			assert.Zero(t, sameLines(f.tm.typed["dev"], goOnT4))
		})
	}
}

// What holds the line back a moment (a draft in the role's input line, the owner's talk) does not lose it: it goes once
// that is gone.
func TestGoOnOwedWaitsOutATransientGuard(t *testing.T) {
	f := compactedT4(t, false, func(f fix) { f.tm.drafts["dev"] = "half a line" })

	rs := f.s.State.Role("dev")
	assert.Empty(t, rs.Inbox, "a draft in the way")
	require.NotNil(t, rs.GoOnDue)

	*f.now = f.now.Add(time.Minute)
	f.s.Tick()
	assert.Empty(t, rs.Inbox)
	require.NotNil(t, rs.GoOnDue, "kept")

	delete(f.tm.drafts, "dev")

	for range 3 {
		*f.now = f.now.Add(time.Minute)
		f.s.Tick()
	}

	assert.Equal(t, 1, sameLines(f.tm.typed["dev"], goOnT4))
	assert.Nil(t, rs.GoOnDue)
}

// What keeps back the ask a turn's end over restart_at would make is said once in the log: the owner's line in the last
// 15 min, a pause after an ask called off. The next turn's end once it is gone asks.
func TestRestartHeldAtTheTurnEndIsSaidOnce(t *testing.T) {
	f, p := turnEnding(t, "", 262_000)
	f.rg.activity["sid-designer"] = registry.Activity{Prompt: f.now.Add(-10 * time.Minute), Owner: f.now.Add(-10 * time.Minute)}

	assert.Len(t, f.s.TurnEnd("designer", "sid-designer"), 0)
	f.s.TurnEnd("designer", "sid-designer")
	assert.Equal(t, 1, f.ev.count("designer", "restart-held"))
	assert.Empty(t, p.posted["sid-designer"])
	assert.False(t, f.ev.has("designer", "restart-asked"))

	*f.now = f.now.Add(6 * time.Minute)
	f.rg.endedAt["sid-designer"] = f.now.Add(-5 * time.Second)
	f.status("designer", "idle", f.now.Add(-5*time.Second))
	f.s.TurnEnd("designer", "sid-designer")
	assert.True(t, f.ev.has("designer", "restart-asked"), "the owner quiet 16 min: asked at the next turn's end")
}

// blind are the looks that tell nothing of a role (observe, a transcript, the ledger): each fails, then reads again.
var blind = map[string]struct{ fail, heal func(f fix, role string) }{
	"tmux does not answer": {
		func(f fix, role string) { f.tm.probeErr[role] = errors.New("tmux list-panes: no answer in 10s") },
		func(f fix, role string) { delete(f.tm.probeErr, role) },
	},
	"the registry does not read": {
		func(f fix, _ string) { f.rg.pidErr = errors.New("registry: permission denied") },
		func(f fix, _ string) { f.rg.pidErr = nil },
	},
	"the transcript does not read": {
		func(f fix, role string) {
			f.rg.lastErr = map[string]error{"sid-" + role: errors.New("transcript: busy")}
		},
		func(f fix, _ string) { f.rg.lastErr = nil },
	},
	"the ledger does not list": {
		func(f fix, _ string) { f.tk.allErr = errors.New("tasks: permission denied") },
		func(f fix, _ string) { f.tk.allErr = nil },
	},
	// The process is up and has not written its session file yet, or has written it without its conversation's id.
	"no session file yet": {
		func(f fix, role string) { hideSession(f, role, nil) },
		func(f fix, role string) { showSession(f, role) },
	},
	"a session file without its id": {
		func(f fix, role string) {
			hideSession(f, role, func(s registry.Session) *registry.Session { s.SessionID = ""; return &s })
		},
		func(f fix, role string) { showSession(f, role) },
	},
}

// hideSession takes the role's session file out of the registry (put in its place: nil, none), kept aside under the negative
// pid for showSession to put back.
func hideSession(f fix, role string, put func(registry.Session) *registry.Session) {
	pid := f.tm.up[role]
	saved := f.rg.byPID[pid]
	f.rg.byPID[-pid] = saved

	if put == nil {
		delete(f.rg.byPID, pid)

		return
	}

	f.rg.byPID[pid] = put(*saved)
}

func showSession(f fix, role string) {
	pid := f.tm.up[role]
	f.rg.byPID[pid] = f.rg.byPID[-pid]
	delete(f.rg.byPID, -pid)
}

// A look that told nothing is no proof the role is down, in another conversation or done with its task: the queued go-on
// line is kept, at the beat and at a delivery pass alike, and goes once, when the look reads again.
func TestQueuedGoOnSurvivesALookThatToldNothing(t *testing.T) {
	for name, look := range blind {
		for _, pass := range []string{"beat", "delivery pass"} {
			t.Run(name+" "+pass, func(t *testing.T) {
				f := compactedT4(t, false, nil)
				rs := f.s.State.Role("dev")
				require.Equal(t, []string{goOnT4}, rs.Inbox)

				look.fail(f, "dev")
				*f.now = f.now.Add(time.Minute)

				if pass == "beat" {
					f.s.Tick()
				} else {
					f.s.FlushInbox("dev")
				}

				assert.False(t, f.ev.has("dev", "go-on-retired"))
				require.NotNil(t, rs.GoOn, "still tracked")

				if c := cardOn(t, f, "dev", goOnT4); c.Closed != nil {
					assert.NotEqual(t, ClosedDropped, c.Closed.How)
				}

				look.heal(f, "dev")

				for range 3 {
					*f.now = f.now.Add(time.Minute)
					f.s.Tick()
				}

				assert.Equal(t, 1, sameLines(f.tm.typed["dev"], goOnT4), "told once")
			})
		}
	}
}

// The line owed is kept through a look that told nothing, and told once the look reads again.
func TestGoOnOwedSurvivesALookThatToldNothing(t *testing.T) {
	for name, look := range blind {
		t.Run(name, func(t *testing.T) {
			f := compactedT4(t, true, nil)
			rs := f.s.State.Role("dev")
			require.NotNil(t, rs.GoOnDue)

			*f.now = f.now.Add(time.Minute)
			f.status("dev", "idle", *f.now)
			look.fail(f, "dev")
			f.s.Tick()

			assert.False(t, f.ev.has("dev", "go-on-void"))
			require.NotNil(t, rs.GoOnDue, "kept")

			look.heal(f, "dev")

			for range 3 {
				*f.now = f.now.Add(time.Minute)
				f.s.Tick()
			}

			assert.Equal(t, 1, sameLines(f.tm.typed["dev"], goOnT4), "told once")
			assert.Nil(t, rs.GoOnDue)
		})
	}
}

// An act whose end finds the role's conversation not to be read still owes the line: the debt is bound to the conversation
// the next look reads, and told there.
func TestGoOnOwedWhenTheConversationCouldNotBeRead(t *testing.T) {
	f := compactedT4(t, true, nil)
	rs := f.s.State.Role("dev")
	rs.GoOnDue = nil

	f.tm.probeErr["dev"] = errors.New("tmux list-panes: no answer in 10s")
	assert.Empty(t, f.s.goOn("dev", "restart called off, a draft in its input line", *f.now))
	require.NotNil(t, rs.GoOnDue)
	assert.Empty(t, rs.GoOnDue.Session, "not yet bound")

	delete(f.tm.probeErr, "dev")
	f.status("dev", "idle", *f.now)

	for range 3 {
		*f.now = f.now.Add(time.Minute)
		f.s.Tick()
	}

	line := goOnLine("restart called off, a draft in its input line", []string{"T-4"})
	assert.Equal(t, 1, sameLines(f.tm.typed["dev"], line))
	require.NotNil(t, rs.GoOn)
	assert.Equal(t, "sid-dev", rs.GoOn.Session)
}

// A role told to go on is still followed through a look that told nothing: the dispatcher hears it sat once it reads again.
func TestStalledSurvivesALookThatToldNothing(t *testing.T) {
	for name, look := range blind {
		t.Run(name, func(t *testing.T) {
			f, _ := toldToGoOn(t)

			*f.now = f.now.Add(time.Minute)
			f.status("designer", "idle", *f.now)
			f.rg.endedAt["sid-designer"] = *f.now
			f.s.Tick()

			look.fail(f, "designer")
			*f.now = f.now.Add(5 * time.Minute)
			f.s.Tick()
			require.NotNil(t, f.s.State.Role("designer").GoOn, "kept")

			look.heal(f, "designer")
			*f.now = f.now.Add(goOnStall)
			f.s.Tick()
			assert.Equal(t, 1, f.ev.count("designer", "stalled"))
		})
	}
}

// A go-on line still waiting when the role went on some other way (a line sent at once, the owner's) is retired once that
// turn ends with the task still open, at the beat and at a delivery pass alike, as the line owed is (goOnVoid): told, it
// would start a turn the role does not need.
func TestQueuedGoOnRetiredAfterOtherWork(t *testing.T) {
	for _, pass := range []string{"beat", "delivery pass"} {
		t.Run(pass, func(t *testing.T) {
			f := compactedT4(t, false, nil)
			rs := f.s.State.Role("dev")
			require.Equal(t, []string{goOnT4}, rs.Inbox)

			require.NoError(t, f.s.Send("dev", "Carry on with T-4, the tests first"))
			*f.now = f.now.Add(time.Minute)
			f.rg.endedAt["sid-dev"] = *f.now
			f.status("dev", "idle", *f.now)
			*f.now = f.now.Add(time.Minute)

			if pass == "beat" {
				f.s.Tick()
			} else {
				f.s.FlushInbox("dev")
			}

			assert.Zero(t, sameLines(f.tm.typed["dev"], goOnT4))
			assert.Empty(t, rs.Inbox)
			assert.Nil(t, rs.GoOn)
			assert.True(t, f.ev.has("dev", "go-on-retired"))
			assert.Equal(t, ClosedDropped, cardOn(t, f, "dev", goOnT4).Closed.How)
		})
	}
}

// The same holds for a go-on line on the failed list: a turn that ended since it was queued retires it.
func TestFailedGoOnRetiredAfterOtherWork(t *testing.T) {
	f := compactedT4(t, false, nil)
	f.tm.typeErr = errNotTyped("tmux: no server")

	for range typeTries {
		f.s.deliverInbox("dev", *f.now)
		*f.now = f.now.Add(countedGap)
	}

	rs := f.s.State.Role("dev")
	require.Len(t, rs.Failed, 1)

	f.tm.typeErr = nil
	f.rg.endedAt["sid-dev"] = *f.now
	f.s.pruneTaskInbox("dev")
	assert.Empty(t, rs.Failed)
	assert.Nil(t, rs.GoOn)
}
