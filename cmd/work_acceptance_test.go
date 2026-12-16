package cmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/acceptance"
	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/worklist"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/stretchr/testify/require"
)

func TestAcceptanceChecksTheActualDelivery(t *testing.T) {
	file := testCrew(t, "  dev: {}\n  auditor: {}\n")
	t.Setenv("CODEX_THREAD_ID", "")
	c := mustCrew(t, file)
	newWork(t, file)
	stage := filepath.Join(c.Dir, "release")
	require.NoError(t, os.Mkdir(stage, 0o700))
	write := func(path, text string) { t.Helper(); require.NoError(t, os.WriteFile(path, []byte(text), 0o600)) }
	input := func(name, body string) string { p := filepath.Join(c.Dir, name); write(p, body); return p }
	set := func(file, text string) { write(filepath.Join(stage, file), text) }
	set("index.html", "Coming soon")
	set("latency.json", `{"ms":40}`)
	// The second page needs a cookie from the first. A different journey
	// must start with an empty jar, even against the same server.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/start":
			http.SetCookie(w, &http.Cookie{Name: "cart", Value: "book"})
			_, _ = fmt.Fprint(w, "cart created")
		case "/cart":
			if _, err := r.Cookie("cart"); err != nil {
				_, _ = fmt.Fprint(w, "empty")
				return
			}
			fallthrough
		case "/index.html":
			data, err := os.ReadFile(filepath.Join(stage, "index.html"))
			if err != nil {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(data)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	run := func(args ...string) string {
		t.Helper()
		out, e, err := zm(t, file, append([]string{"acceptance"}, args...)...)
		require.NoError(t, err, "%q %s", args, e)
		return out
	}
	fail := func(want string, args ...string) {
		t.Helper()
		_, _, err := zm(t, file, append([]string{"acceptance"}, args...)...)
		require.ErrorContains(t, err, want)
	}
	now := time.Now().UTC()
	requested := now.Add(-30 * 24 * time.Hour).Truncate(time.Second)
	plan := input("plan.json", fmt.Sprintf(`{
	"root":"release","artifact":"index.html","reviewer":"auditor",
	"requested_at":%q,"areas":["index.html","latency.json"],
	"criteria":[{"id":"buy","requirement":"A reader can buy the release","file":"index.html","contains":"Buy now"}],
	"journeys":[{"id":"shop","steps":[{"path":"/start","status":200,"contains":"cart created"},{"path":"/cart","status":200,"contains":"Buy now"}]},
	{"id":"guest","steps":[{"path":"/cart","status":200,"contains":"empty"}]}],
	"guardrails":[{"id":"latency","file":"latency.json","field":"ms","better":"lower","max_worse":5}],
	"goal":{"metric":"orders","unit":"copies","owner":"alex","baseline":4,"target":12,"due":%q}
	}`, requested.Format(time.RFC3339), now.Add(30*24*time.Hour).Format(time.RFC3339)))
	t.Setenv("ZMINA_ROLE", "dev")
	fail("owner", "plan", "W-1", "--file", plan, "--origin", srv.URL)
	t.Setenv("ZMINA_ROLE", "")
	out := run("plan", "W-1", "--file", plan, "--origin", srv.URL)
	var before acceptance.Observation
	require.NoError(t, json.Unmarshal([]byte(out), &before))
	require.False(t, before.Criteria["buy"])
	require.False(t, before.Journeys["shop"][1].Matched)
	require.True(t, before.Journeys["guest"][0].Matched)
	fail("already planned", "plan", "W-1", "--file", plan)
	deliveryRun(t, file, "task", "new", "dev", "--work", "W-1", "private implementation discussion")
	result := input("result.json", `{"summary":"private reasoning","done":"published","remaining":"none","open_questions":"none","artifacts":"release/index.html","next_step":"none"}`)
	deliveryRun(t, file, "task", "done", "T-1", "--result", result)
	workBeatRun(t, file, now)
	require.Equal(t, work.Waiting, getWork(t, file, "W-1").State)
	fail("acceptance failed", "run", "W-1", "--origin", srv.URL)
	require.Contains(t, run("show", "W-1"), "journey shop visit 2")
	set("index.html", "Buy now")
	set("latency.json", `{"ms":70}`)
	set("billing.txt", "unexpected scope")
	fail("material scope", "scope", "W-1")
	fail("acceptance failed", "run", "W-1", "--origin", srv.URL)
	out = run("show", "W-1")
	require.Contains(t, out, "outside scope: billing.txt")
	require.Contains(t, out, "regression: latency")
	require.NoError(t, os.Remove(filepath.Join(stage, "billing.txt")))
	set("latency.json", `{"ms":45}`)
	var trial acceptance.Run
	require.NoError(t, json.Unmarshal([]byte(run("run", "W-1", "--origin", srv.URL)), &trial))
	require.True(t, trial.After.Journeys["shop"][1].Matched)
	require.Empty(t, trial.Failures)
	require.NotEmpty(t, trial.Source.Revision)
	require.Contains(t, run("verify", "W-1"), acceptance.Hash([]byte("Buy now")))
	packet := strings.TrimSpace(run("packet", "W-1"))
	t.Cleanup(func() { _ = os.RemoveAll(packet) })
	info, err := os.ReadFile(filepath.Join(packet, "brief.json"))
	require.NoError(t, err)
	require.Contains(t, string(info), trial.ID)
	require.NotContains(t, string(info), "private")
	require.NotContains(t, string(info), "T-1")
	require.FileExists(t, filepath.Join(packet, "delivery", "index.html"))
	review := input("review.json", fmt.Sprintf(`{"run":%q,"criteria":{"buy":{"pass":true,"observation":"Fresh guest sees Buy now and can open a cart"}}}`, trial.ID))
	t.Setenv("ZMINA_ROLE", "dev")
	fail("review reserved", "review", "W-1", "--file", review)
	t.Setenv("ZMINA_ROLE", "auditor")
	run("review", "W-1", "--file", review)
	approved := getWork(t, file, "W-1").Acceptance
	run("review", "W-1", "--file", review)
	require.Equal(t, approved, getWork(t, file, "W-1").Acceptance)
	t.Setenv("ZMINA_ROLE", "")
	set("index.html", "changed after review")
	fail("bytes differ", "verify", "W-1")
	workBeatRun(t, file, time.Now())
	require.NotEqual(t, work.Done, getWork(t, file, "W-1").State)
	set("index.html", "Buy now")
	workBeatRun(t, file, time.Now())
	w := getWork(t, file, "W-1")
	require.Equal(t, work.Done, w.State)
	require.Equal(t, approved, w.Closed.Acceptance)
	var rows []acceptance.Report
	require.NoError(t, json.Unmarshal([]byte(run("report")), &rows))
	require.Len(t, rows, 1)
	require.NotNil(t, rows[0].LeadSeconds)
	require.Equal(t, w.Closed.At.Sub(requested).Seconds(), *rows[0].LeadSeconds)
	require.JSONEq(t, "[]", run("report", "--due"))
	// Move the fixture's delivery date, keeping the real command's clock.
	w.Closed.At = time.Now().Add(-8 * 24 * time.Hour)
	require.NoError(t, worklist.WorkStore(c).Put(w))
	workBeatRun(t, file, time.Now())
	workBeatRun(t, file, time.Now())
	checks := func() []asks.Ask {
		items, _, err := cli.AskStore(c).Scan()
		require.NoError(t, err)
		var checks []asks.Ask
		for _, q := range items {
			if q.By == "zmina acceptance" {
				checks = append(checks, q)
			}
		}
		return checks
	}
	require.Len(t, checks(), 1)
	require.True(t, checks()[0].Open())
	require.Contains(t, run("report", "--due"), "orders")
	reading := input("reading.json", fmt.Sprintf(`{"metric":"orders","unit":"copies","value":13,"source":"shop report","observed_at":%q}`, time.Now().UTC().Format(time.RFC3339)))
	require.Contains(t, run("measure", "W-1", "--file", reading), `"target_met": true`)
	run("measure", "W-1", "--file", reading)
	require.Len(t, checks(), 1)
	require.Equal(t, asks.Done, checks()[0].State)
	require.JSONEq(t, "[]", run("report", "--due"))
	deliveryRun(t, file, "work", "reopen", "W-1")
	workBeatRun(t, file, time.Now())
	require.NotEqual(t, work.Done, getWork(t, file, "W-1").State)
	fail("this opening", "packet", "W-1")
}
