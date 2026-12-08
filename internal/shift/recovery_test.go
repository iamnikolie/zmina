package shift

import (
	"fmt"
	"github.com/iamnikolie/zmina/internal/message"
	"github.com/iamnikolie/zmina/internal/recovery"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRecoveryIncludesOpenThreadsAndKeepsOverflowIndex(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	f.tk.list = []task.Task{{ID: "T-1", Role: "designer", State: task.Open, Note: "Latest decision"}}
	st := recovery.State{Version: 1, Followups: map[string]recovery.Followup{}}
	for i := 0; i < 12; i++ {
		id := fmt.Sprintf("F-%d", i)
		st.Followups[id] = recovery.Followup{ID: id, Text: strings.Repeat("promise", 100)}
	}
	require.NoError(t, recovery.Save(f.s.Crew.StateDir(), st))
	path, p, err := f.s.RecoveryPack()
	require.NoError(t, err)
	assert.FileExists(t, path)
	assert.Equal(t, 12, p.Counts["followups"])
	require.Len(t, p.Entries["followups"], 8)
	assert.NotEmpty(t, p.Index)
	raw, err := os.ReadFile(p.Index)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "F-11")
	assert.Contains(t, p.Entries["tasks"][0].Text, "Latest decision")
	r, _ := f.s.Role("dispatcher")
	assert.Contains(t, f.s.BootText(r), "[zmina recovery]")
	require.NoError(t, os.WriteFile(filepath.Join(f.s.Crew.StateDir(), "dispatcher.json"), []byte("broken"), 0600))
	_, _, err = f.s.RecoveryPack()
	require.Error(t, err)
	raw, err = os.ReadFile(filepath.Join(f.s.Crew.StateDir(), "dispatcher.json"))
	require.NoError(t, err)
	assert.Equal(t, "broken", string(raw))
}

// The pack keeps the newest follow-ups: by when they were recorded, then by number, never F-100 before F-99 by text.
func TestRecoveryPackKeepsNewestFollowups(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	st := recovery.State{Version: 1, Followups: map[string]recovery.Followup{}}
	at := time.Date(2026, 12, 2, 21, 0, 0, 0, time.UTC)
	for n := 95; n <= 110; n++ {
		id := fmt.Sprintf("F-%d", n)
		st.Followups[id] = recovery.Followup{ID: id, Text: "promise " + id, At: at.Add(time.Duration(n) * time.Minute)}
	}
	st.Followups["F-243"] = recovery.Followup{ID: "F-243", Text: "the newest", At: at.Add(24 * time.Hour)}
	st.Followups["F-111"] = recovery.Followup{ID: "F-111", Text: "kept", At: at.Add(25 * time.Hour), Resolved: at.Add(26 * time.Hour)}
	require.NoError(t, recovery.Save(f.s.Crew.StateDir(), st))

	_, p, err := f.s.RecoveryPack()
	require.NoError(t, err)
	assert.Equal(t, 17, p.Counts["followups"], "a kept one is not open")

	var ids []string
	for _, e := range p.Entries["followups"] {
		ids = append(ids, e.ID)
	}
	assert.Equal(t, []string{"F-243", "F-110", "F-109", "F-108", "F-107", "F-106", "F-105", "F-104"}, ids)

	assert.True(t, newerFollowup(recovery.Followup{ID: "F-100", At: at}, recovery.Followup{ID: "F-99", At: at}),
		"recorded together, the higher number is the newer")
}

func TestNativeContextReductionQueuesRecoveryOnce(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	require.NoError(t, f.s.Up("dispatcher"))
	f.status("dispatcher", "idle", *f.now)
	f.tk.list = []task.Task{{ID: "T-1", Role: "designer", State: task.Open, Delivery: &task.Delivery{AcceptedAt: *f.now}}}
	f.rg.context["sid-dispatcher"] = 200000
	f.s.observeRecovery("dispatcher")
	f.rg.context["sid-dispatcher"] = 20000
	f.s.observeRecovery("dispatcher")
	require.Empty(t, f.s.State.Role("dispatcher").Inbox)
	f.s.observeRecovery("dispatcher")
	require.Len(t, f.s.State.Role("dispatcher").Inbox, 1)
	f.s.observeRecovery("dispatcher")
	assert.Len(t, f.s.State.Role("dispatcher").Inbox, 1)
}

func TestRecoveryIgnoresUnknownAndTransientContext(t *testing.T) {
	for _, readings := range [][]int{{340000, 0, 340000}, {340000, 120000, 340000}, {340000, -1, 340000}} {
		t.Run(fmt.Sprint(readings), func(t *testing.T) {
			f := fixtureWith(t, crewYAML)
			require.NoError(t, f.s.Up("dispatcher"))
			f.status("dispatcher", "idle", *f.now)
			f.tk.list = []task.Task{{ID: "T-1", Role: "designer", State: task.Open, Delivery: &task.Delivery{AcceptedAt: *f.now}}}
			for _, context := range readings {
				f.rg.context["sid-dispatcher"] = context
				f.s.observeRecovery("dispatcher")
				require.Empty(t, f.s.State.Role("dispatcher").Inbox)
				require.Equal(t, 340000, f.s.State.Role("dispatcher").RecoveryContext)
			}
			require.Empty(t, f.s.State.Role("dispatcher").Inbox, "unknown or one transient low sample is not compaction")
			require.Equal(t, 340000, f.s.State.Role("dispatcher").RecoveryContext)
		})
	}
}

// A trim zmina made queues its own recovery line; the drop in context it causes is not a native compaction too.
func TestManagedTrimQueuesRecoveryOnce(t *testing.T) {
	f := fixtureWith(t, trimCrew)
	f.tk.list = []task.Task{{ID: "T-1", Role: "designer", State: task.Open, Delivery: &task.Delivery{AcceptedAt: *f.now}}}
	f.s.Tick()

	recoveries := func() int {
		n := 0
		for _, line := range append(append([]string{}, f.tm.typed["dispatcher"]...), f.s.State.Role("dispatcher").Inbox...) {
			if strings.Contains(line, "[zmina recovery]") {
				n++
			}
		}
		return n
	}

	f.rg.context["sid-dispatcher"] = 156_000
	f.status("dispatcher", "idle", f.now.Add(-10*time.Minute))
	*f.now = f.now.Add(6 * time.Minute)
	f.s.Tick()
	f.s.Tick()
	require.Equal(t, 1, compactCount(f.tm.typed["dispatcher"]))
	require.Equal(t, 1, recoveries())

	f.rg.context["sid-dispatcher"] = 0 // compacted: unknown until the next turn
	f.rg.compacted["sid-dispatcher"] = *f.now
	*f.now = f.now.Add(time.Minute)
	f.s.Tick()
	for range 5 {
		f.rg.context["sid-dispatcher"] = 40_000
		*f.now = f.now.Add(time.Minute)
		f.status("dispatcher", "idle", f.now.Add(-10*time.Minute))
		f.s.Tick()
	}
	assert.Equal(t, 1, recoveries(), "the trim's own drop in context is no second compaction")
	assert.Equal(t, 40_000, f.s.State.Role("dispatcher").RecoveryContext)

	f.rg.context["sid-dispatcher"] = 120_000
	f.s.Tick()
	f.rg.context["sid-dispatcher"] = 15_000
	f.s.Tick()
	f.s.Tick()
	require.Equal(t, 1, compactCount(f.tm.typed["dispatcher"]), "no second trim: the next line is observeRecovery's")
	assert.Equal(t, 2, recoveries(), "a native compaction after it still queues its own")
}

// An unread line to another crew is listed with the command that shows it today, not its old name.
func TestRecoveryNamesTheReceiptsCommand(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	r := message.Report{Version: 1, Key: "status", From: "local/default", To: "local/ops", Body: "status", Sequence: 1, At: time.Now()}
	r.ID = message.Identity(r.From, r.To, r.Key)
	r.Revision = message.Content(r)
	_, _, err := (message.Store{Dir: filepath.Join(f.s.Crew.StateDir(), "messages")}).Add(r)
	require.NoError(t, err)

	_, p, err := f.s.RecoveryPack()
	require.NoError(t, err)
	require.Len(t, p.Entries["messages"], 1)
	assert.Equal(t, "zmina lines receipts show "+r.ID+" --revision "+r.Revision, p.Entries["messages"][0].Ref)
}
