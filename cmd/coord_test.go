package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/worklist"
	"github.com/iamnikolie/zmina/internal/coord"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/stretchr/testify/require"
)

func coordRun(t *testing.T, file string, args ...string) string {
	t.Helper()
	out, stderr, err := zm(t, file, args...)
	require.NoError(t, err, stderr)
	return out
}

func coordTask(t *testing.T, file string, tk task.Task) task.Task {
	t.Helper()
	c := mustCrew(t, file)
	l, err := shift.Lock(c.StateDir())
	require.NoError(t, err)
	defer l.Release()
	saved, err := cli.TaskStore(c).Add(tk, time.Now())
	require.NoError(t, err)
	return saved
}

func TestCoordWaitGuardAndCrossCrewTransition(t *testing.T) {
	file, ops := nodeHome(t)
	t.Setenv("CODEX_THREAD_ID", "")
	for _, f := range []string{file, file, ops} {
		coordTask(t, f, task.Task{Role: "dispatcher"})
	}
	coordRun(t, file, "task", "set", "T-1", "waiting", "--on", "laptop/default/t-2")
	for _, on := range []string{"T-2", "T-1"} {
		_, _, err := zm(t, file, "task", "set", "T-2", "waiting", "--on", on)
		require.ErrorContains(t, err, "circular wait")
	}
	require.Equal(t, "open", readTaskFile(t, file, "T-2")["state"])
	coordRun(t, file, "task", "set", "T-2", "waiting", "--on", "ops/T-1")
	coordRun(t, ops, "task", "set", "T-1", "waiting", "--on", "default/T-1")
	out := coordRun(t, file, "coord", "waits")
	require.Contains(t, out, "unknown")
	require.NotContains(t, out, "circular wait")
	out = coordRun(t, file, "coord", "waits", "--include", "ops")
	require.Contains(t, out, "circular wait · laptop/default/T-1 -> laptop/default/T-2 -> laptop/ops/T-1 -> laptop/default/T-1")
	coordRun(t, ops, "task", "done", "T-1")
	out = coordRun(t, file, "coord", "waits", "--include", "ops")
	require.Contains(t, out, "laptop/default/T-2 -> laptop/ops/T-1 · wait · done")
	require.NotContains(t, out, "circular wait")
	require.Equal(t, "waiting", readTaskFile(t, file, "T-2")["state"])
	require.NoError(t, os.WriteFile(filepath.Join(mustCrew(t, ops).Layout().Tasks(), "T-9.json"), []byte("{"), 0600))
	out = coordRun(t, file, "coord", "waits", "--include", "ops")
	require.Contains(t, out, "unreadable task")
	require.Contains(t, out, "laptop/ops/T-1 · wait · unknown")
}

func TestCoordCoverageAndStopPreview(t *testing.T) {
	file := routeCrew(t, "")
	c := mustCrew(t, file)
	ts := cli.TaskStore(c)
	l, err := shift.Lock(c.StateDir())
	require.NoError(t, err)
	now := time.Now()
	l.LastTick = now
	seat := l.Role("designer")
	seat.Up = true
	seat.Inbox = []string{"private request"}
	l.Acks = map[string]*shift.Ack{"S-1": {ID: "S-1", Role: "designer", First: now, Text: "private answer"}}
	_, err = worklist.WorkStore(c).Add(work.Work{Title: "design"}, now)
	require.NoError(t, err)
	_, err = ts.Add(task.Task{Role: "designer", Asked: "private text", Works: []string{"W-1"}}, now)
	require.NoError(t, err)
	_, err = ts.Add(task.Task{Role: "dev", State: task.Waiting, On: "T-1"}, now)
	require.NoError(t, err)
	_, err = ts.Add(task.Task{Role: "reviewer", State: task.Waiting, On: "T-2"}, now)
	require.NoError(t, err)
	require.NoError(t, l.Save())
	before := mustRead(t, c.Layout().State())
	coverage := coordRun(t, file, "coord", "coverage")
	require.Contains(t, coverage, "covered · here/crew · project docs · here/crew/designer up")
	require.Contains(t, coverage, "uncovered · here/crew · first review")
	out := coordRun(t, file, "coord", "impact", "--role", "designer", "--json")
	var impact coord.Impact
	require.NoError(t, json.Unmarshal([]byte(out), &impact))
	require.Len(t, impact.Seats, 1)
	require.Equal(t, 1, impact.Seats[0].Queued)
	require.Equal(t, 1, impact.Seats[0].Unacked)
	require.Equal(t, []string{"here/crew/T-1"}, impact.Held)
	require.Len(t, impact.Dependents, 3)
	require.Len(t, impact.Gaps, 3)
	require.NotContains(t, out, "private")
	require.Equal(t, before, mustRead(t, c.Layout().State()))
}

func TestCoordAgreementTwoLedgers(t *testing.T) {
	file, ops := nodeHome(t)
	t.Setenv("CODEX_THREAD_ID", "")
	coordTask(t, file, task.Task{Role: "dispatcher", State: task.Waiting, On: "ops/T-1"})
	coordTask(t, ops, task.Task{Role: "dispatcher"})
	by := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	offer := []string{"coord", "offer", "report", "T-1", "--with", "ops", "--deliver", "signed file", "--criterion", "checksum matches", "--by", by, "--json"}
	t.Setenv("ZMINA_ROLE", "dispatcher")
	_, _, err := zm(t, file, offer...)
	require.ErrorContains(t, err, "owner")
	t.Setenv("ZMINA_ROLE", "")
	var entry coord.Entry
	raw := coordRun(t, file, offer...)
	require.NoError(t, json.Unmarshal([]byte(raw), &entry))
	require.Equal(t, raw, coordRun(t, file, offer...))
	offer[7] = "different file"
	_, _, err = zm(t, file, offer...)
	require.ErrorContains(t, err, "different terms")
	get := func() coord.Agreement {
		var result struct{ Agreements []coord.Agreement }
		out := coordRun(t, file, "coord", "agreements", "--include", "ops", "--json")
		require.NoError(t, json.Unmarshal([]byte(out), &result))
		require.Len(t, result.Agreements, 1)
		return result.Agreements[0]
	}
	require.Equal(t, "proposed", get().Status)
	sign := []string{"coord", "sign", "report", "--with", "default", "--terms", "bad"}
	_, _, err = zm(t, ops, sign...)
	require.ErrorContains(t, err, "--terms")
	sign[6] = entry.Digest
	coordRun(t, ops, sign...)
	require.Contains(t, coordRun(t, ops, sign...), "already recorded")
	require.Equal(t, "agreed", get().Status)
	accept := []string{"coord", "accept", "report", "--with", "ops", "--terms", entry.Digest, "--revision", strings.Repeat("0", 64), "--proof", "checksum verified"}
	_, _, err = zm(t, file, accept...)
	require.ErrorContains(t, err, "completed delivery")
	coordRun(t, ops, "task", "done", "T-1")
	ready := get()
	require.Equal(t, "ready", ready.Status)
	_, _, err = zm(t, file, accept...)
	require.ErrorContains(t, err, "--revision")
	accept[8] = ready.Revision
	coordRun(t, file, accept...)
	require.Contains(t, coordRun(t, file, accept...), "already recorded")
	require.Equal(t, "accepted", get().Status)
	require.Equal(t, "checksum verified", get().Proof)
	require.Equal(t, "waiting", readTaskFile(t, file, "T-1")["state"])
	coordRun(t, ops, "task", "set", "T-1", "open")
	require.Equal(t, "changed", get().Status)
	coordRun(t, ops, "task", "done", "T-1")
	require.Equal(t, "changed", get().Status)
	require.Equal(t, ready.Revision, get().ReceiptRevision)
}

func TestCoordAgreementTracksAnAssignedReview(t *testing.T) {
	file, ops := nodeHome(t)
	t.Setenv("CODEX_THREAD_ID", "")
	coordTask(t, file, task.Task{Role: "dispatcher", State: task.Waiting, On: "ops/T-1"})
	coordTask(t, ops, task.Task{Role: "dispatcher", State: task.Done, Closed: &task.Closure{State: task.Done, At: time.Now(), Review: &task.ReviewDue{Task: "T-2", Round: 1, Head: "head"}}})
	review := coordTask(t, ops, task.Task{Role: "dispatcher", Review: &task.Review{Of: "T-1", Round: 1, Head: "head"}})
	var offer coord.Entry
	raw := coordRun(t, file, "coord", "offer", "report", "T-1", "--with", "ops", "--deliver", "updated document", "--criterion", "date is present", "--by", time.Now().UTC().Add(time.Hour).Format(time.RFC3339), "--json")
	require.NoError(t, json.Unmarshal([]byte(raw), &offer))
	coordRun(t, ops, "coord", "sign", "report", "--with", "default", "--terms", offer.Digest)
	current := func() coord.Agreement {
		var result struct{ Agreements []coord.Agreement }
		out := coordRun(t, file, "coord", "agreements", "--include", "ops", "--json")
		require.NoError(t, json.Unmarshal([]byte(out), &result))
		require.Len(t, result.Agreements, 1)
		return result.Agreements[0]
	}
	accept := func(rev string) error {
		_, _, err := zm(t, file, "coord", "accept", "report", "--with", "ops", "--terms", offer.Digest, "--revision", rev, "--proof", "date verified")
		return err
	}
	pending := current()
	require.Equal(t, "review pending", pending.Status)
	require.Contains(t, coordRun(t, file, "coord", "waits", "--include", "ops"), "wait · review pending")
	require.ErrorContains(t, accept(pending.Revision), "completed delivery")
	update := func(verdict string) {
		c := mustCrew(t, ops)
		lock, err := shift.Lock(c.StateDir())
		require.NoError(t, err)
		defer lock.Release()
		review.State = task.Done
		review.Closed = &task.Closure{State: task.Done, At: time.Now()}
		review.Review.Verdict = verdict
		require.NoError(t, cli.TaskStore(c).Put(review))
	}
	update(task.VerdictAccept)
	ready := current()
	require.Equal(t, "ready", ready.Status)
	require.NotEqual(t, pending.Revision, ready.Revision)
	require.ErrorContains(t, accept(pending.Revision), "--revision")
	require.NoError(t, accept(ready.Revision))
	require.Equal(t, "accepted", current().Status)
	update(task.VerdictReject)
	require.Equal(t, "changed", current().Status)
	require.Contains(t, coordRun(t, file, "coord", "waits", "--include", "ops"), "wait · review rejected")
}
