package shift

import (
	"errors"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/stretchr/testify/require"
)

func stallFixture(t *testing.T) (fix, *fakePeer, *Locked) {
	t.Helper()
	f, p, l := probeSetup(t)
	f.s.Crew.RecoverStalls = true
	f.s.Crew.IdleTaskMinutes = 15
	f.rg.activity = map[string]registry.Activity{probeSession: {Prompt: *f.now}}
	f.tk.list = []task.Task{{ID: "T-1", Role: probeRole, State: task.Open, Updated: *f.now, Delivery: &task.Delivery{
		Gen: 1, ID: "packet", Role: probeRole, Session: probeSession, TaskUpdated: *f.now, AcceptedAt: *f.now,
	}}}
	r, err := f.s.Role(probeRole)
	require.NoError(t, err)
	f.tk.list[0].Delivery.Runtime, f.tk.list[0].Delivery.Home = f.s.runtimeScope(r)
	f.noteBare(t, "T-1", *f.now)
	f.tk.list[0].Checkpoint.Gen = 1
	*f.now = f.now.Add(time.Hour)
	return f, p, l
}

func TestRecoveryResumesFromCheckpointOnceThenEscalates(t *testing.T) {
	f, p, l := stallFixture(t)
	f.s.Tick()
	require.Len(t, p.posted[probeSession], 1)
	require.Contains(t, p.posted[probeSession][0], "Try a different")
	require.Equal(t, 1, f.ev.count(probeRole, "recovery-nudge"))
	require.NoError(t, l.Save())
	l = probeRestart(t, f, p)
	*f.now = f.now.Add(11 * time.Minute)
	p.showAll()
	f.s.followPosted(probeRole, *f.now)
	f.s.Tick()
	require.Len(t, p.posted[probeSession], 2)
	require.Contains(t, p.posted[probeSession][1], f.tk.list[0].Checkpoint.Revision)
	require.Equal(t, 1, f.ev.count(probeRole, "recovery-resume"))
	require.Equal(t, 1, f.tk.list[0].Delivery.Gen)
	p.showAll()
	f.s.followPosted(probeRole, *f.now)
	*f.now = f.now.Add(11 * time.Minute)
	for range 4 {
		f.s.Tick()
	}
	require.Equal(t, 1, f.ev.count(probeRole, "recovery-held"))
	require.Len(t, p.posted[probeSession], 2)
	require.Empty(t, f.s.Restarts)
	require.True(t, l.Role(probeRole).Up)
	f.tk.list[0].State = task.Done
	f.s.pruneStallRecovery()
	require.NotContains(t, l.MessageStages, stallKey(f.tk.list[0]))
}

func TestRecoveryRefusesUnsafeOrUnknownState(t *testing.T) {
	for name, set := range map[string]func(fix){
		"default off":      func(f fix) { f.s.Crew.RecoverStalls = false },
		"no input":         func(f fix) { f.tm.drafts[probeRole] = "draft" },
		"owner attached":   func(f fix) { f.tm.attached[probeRole] = true },
		"unknown activity": func(f fix) { f.rg.activity = nil },
		"background": func(f fix) {
			f.rg.activity[probeSession] = registry.Activity{Prompt: *f.now, Background: []string{"job"}}
		},
		"waiting":         func(f fix) { f.tk.list[0].State = task.Waiting },
		"other session":   func(f fix) { f.tk.list[0].Delivery.Session = "prior" },
		"not accepted":    func(f fix) { f.tk.list[0].Delivery.AcceptedAt = time.Time{} },
		"superseded":      func(f fix) { f.tk.list[0].Updated = *f.now },
		"unknown receipt": func(f fix) { f.s.State.Role(probeRole).Failed = []Failed{{Error: interruptedType}} },
	} {
		t.Run(name, func(t *testing.T) {
			f, p, _ := stallFixture(t)
			set(f)
			f.s.Tick()
			require.Empty(t, p.posted[probeSession])
			require.Zero(t, f.ev.count(probeRole, "recovery-nudge"))
		})
	}
}

func TestRecoveryRequiresReceiptAndUnchangedTask(t *testing.T) {
	for name, set := range map[string]func(fix, *fakePeer){
		"receipt lost":       func(_ fix, p *fakePeer) { p.shown = nil },
		"task changed":       func(f fix, _ *fakePeer) { f.tk.list[0].Updated = *f.now },
		"checkpoint changed": func(f fix, _ *fakePeer) { f.noteBare(t, "T-1", *f.now) },
		"receipt unreadable": func(f fix, p *fakePeer) { f.s.Peer = &receiptPeer{fakePeer: p, readErr: errors.New("offline")} },
	} {
		t.Run(name, func(t *testing.T) {
			f, p, _ := stallFixture(t)
			f.s.Tick()
			require.Len(t, p.posted[probeSession], 1)
			p.showAll()
			f.s.followPosted(probeRole, *f.now)
			*f.now = f.now.Add(11 * time.Minute)
			set(f, p)
			f.s.Tick()
			require.Len(t, p.posted[probeSession], 1)
			require.Zero(t, f.ev.count(probeRole, "recovery-resume"))
		})
	}
}

type loopingRegistry struct {
	*fakeReg
	loop registry.ToolLoop
}

func (r loopingRegistry) Last(id string) (registry.Turn, error) {
	t, err := r.fakeReg.Last(id)
	t.Loop = &r.loop
	return t, err
}

func TestLoopDetectionReportsOnceWithoutOptIn(t *testing.T) {
	f, p, _ := stallFixture(t)
	f.s.Crew.RecoverStalls = false
	f.status(probeRole, "busy", f.now.Add(-time.Minute))
	f.s.Reg = loopingRegistry{fakeReg: f.rg, loop: registry.ToolLoop{Count: 3, Since: f.now.Add(-time.Minute), Last: *f.now}}
	f.s.Tick()
	f.s.Tick()
	require.Equal(t, 1, f.ev.count(probeRole, "tool-loop"))
	require.Zero(t, f.ev.count(probeRole, "recovery-nudge"))
	require.Empty(t, p.posted[probeSession])
}

func TestRecoveryCrashAfterNudgeCannotTriggerAnotherSend(t *testing.T) {
	f, p, l := stallFixture(t)
	f.s.Flush = func() error {
		if len(p.posted[probeSession]) != 0 {
			panic(probeCut)
		}
		return l.Flush()
	}
	require.PanicsWithValue(t, probeCut, func() { f.s.Tick() })
	l.Release()
	l = probeRestart(t, f, p)
	require.Len(t, l.Role(probeRole).Failed, 1)
	*f.now = f.now.Add(time.Hour)
	f.s.Tick()
	require.Len(t, p.posted[probeSession], 1)
	require.Empty(t, f.s.Restarts)
}

func TestRecoveryMissingOrWrongGenerationCheckpointStops(t *testing.T) {
	for _, missing := range []bool{false, true} {
		f, p, _ := stallFixture(t)
		if missing {
			f.tk.list[0].Checkpoint = nil
		} else {
			f.tk.list[0].Checkpoint.Gen++
		}
		f.s.Tick()
		require.Len(t, p.posted[probeSession], 1)
		p.showAll()
		f.s.followPosted(probeRole, *f.now)
		*f.now = f.now.Add(11 * time.Minute)
		f.s.Tick()
		f.s.Tick()
		require.Equal(t, 1, f.ev.count(probeRole, "recovery-held"))
		require.Len(t, p.posted[probeSession], 1)
	}
}
