package acceptance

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

	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
)

func number(v float64) *float64 { return &v }
func yes(v bool) *bool          { return &v }
func testPlan() Plan {
	return Plan{
		Root: "stage", Artifact: "page", Reviewer: "audit", Areas: []string{"page", "assets"},
		Criteria: []Criterion{{ID: "purchase", Requirement: "Visitors can buy", File: "page", Contains: "Buy"}},
	}
}
func testWork() work.Work {
	return work.Work{ID: "W-1", State: work.Going, Title: "A release", Why: "requested", DoneWhen: "buy available", Created: time.Date(2030, 1, 1, 1, 0, 0, 0, time.UTC)}
}

func TestAcceptanceInputAndStageBoundaries(t *testing.T) {
	w, p := testWork(), testPlan()
	require.NoError(t, p.Check(w, w.Created))
	for _, path := range []string{"", "..", "/tmp", "../private", "dist/../private", "a//b", "./dist", "dist/.env", "C:\\creds", "file:artifact", "x\ny"} {
		bad := p
		bad.Root = path
		require.Error(t, bad.Check(w, w.Created), path)
	}
	dir := t.TempDir()
	stage := filepath.Join(dir, p.Root)
	require.NoError(t, os.Mkdir(stage, 0o700))
	input := filepath.Join(dir, "input")
	require.NoError(t, os.WriteFile(input, []byte(`{"extra":123}`), 0o600))
	require.ErrorContains(t, Input(input, &p), "unknown field")
	require.NoError(t, os.WriteFile(input, []byte(`{}{}`), 0o600))
	require.ErrorContains(t, Input(input, &p), "one JSON")
	require.NoError(t, os.Symlink(input, filepath.Join(stage, "page")))
	_, err := Capture(dir, p)
	require.ErrorContains(t, err, "regular")
	link := filepath.Join(dir, "link")
	require.NoError(t, os.Symlink(stage, link))
	p.Root = "link"
	_, err = Capture(dir, p)
	require.ErrorContains(t, err, "real directory")
	p.Root = "stage"
	require.NoError(t, os.Remove(filepath.Join(stage, "page")))
	f, err := os.Create(filepath.Join(stage, "big"))
	require.NoError(t, err)
	require.NoError(t, f.Truncate(maxBytes+1))
	require.NoError(t, f.Close())
	_, err = Capture(dir, p)
	require.ErrorContains(t, err, "8 MiB")
}

func TestAcceptanceNoRemoteProbeOrRedirect(t *testing.T) {
	p := testPlan()
	p.Journeys = []Journey{{ID: "visit", Steps: []Visit{{Path: "/visit", Status: 200, Contains: "Buy"}}}}
	stage := Snapshot{Files: map[string][]byte{"page": []byte("Buy")}, Manifest: map[string]string{"page": Hash([]byte("Buy"))}}
	for _, origin := range []string{"", "https://example.org", "http://127.0.0.1:99", "http://user@127.0.0.1:1234", "http://127.0.0.1:1234/path", "http://localhost:9000"} {
		_, err := Observe(t.Context(), p, stage, origin, time.Now())
		require.Error(t, err)
	}
	for _, path := range []string{"//host", "https://host/", "/x#fragment", "/..", "/foo/../x", "/%2e%2e"} {
		require.False(t, visitPath(path), path)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/page":
			_, _ = fmt.Fprint(w, "Buy")
		case "/visit":
			http.Redirect(w, r, "/other", http.StatusFound)
		default:
			t.Error("unexpected request")
		}
	}))
	defer srv.Close()
	obs, err := Observe(t.Context(), p, stage, srv.URL, time.Now())
	require.NoError(t, err)
	require.False(t, obs.Journeys["visit"][0].Matched)
	require.Equal(t, 302, obs.Journeys["visit"][0].Status)
	stage.Manifest["page"] = Hash([]byte("another version"))
	_, err = Observe(t.Context(), p, stage, srv.URL, time.Now())
	require.ErrorContains(t, err, "does not serve")
}

func TestAcceptanceScopeAndGuardrail(t *testing.T) {
	p, w := testPlan(), testWork()
	p.Guardrails = []Guardrail{{ID: "quality", File: "assets/checks", Field: "saved", Better: "higher", MaxWorse: 2}}
	s := Snapshot{Files: map[string][]byte{"page": []byte("Buy"), "assets/checks": []byte(`{"saved":4,"test":"quality"}`)}, Manifest: map[string]string{"page": "new", "assets/checks": "new", "assets2/other": "new"}}
	o, err := Observe(t.Context(), p, s, "", w.Created)
	require.NoError(t, err)
	r := Record{Work: w.ID, Brief: Intent(w), Plan: p, Before: Observation{Files: map[string]string{"old": "prior", "page": "prior"}, Indicators: map[string]float64{"quality": 7}}}
	got := r.Compare(w, nil, Source{}, o)
	require.Equal(t, []string{"outside scope: assets2/other", "outside scope: old", "regression: quality"}, got.Failures)
	require.Equal(t, 3.0, got.Regressions["quality"])
	require.True(t, ScopeOf(w, r, s).Material)
	delete(s.Manifest, "assets2/other")
	s.Manifest["old"] = "prior"
	require.False(t, ScopeOf(w, r, s).Material)
	w.DoneWhen += " and refund requests are automated"
	require.True(t, ScopeOf(w, r, s).Material)
	got = r.Compare(w, nil, Source{}, o)
	require.Contains(t, got.Failures, "work requirements changed since approval")
	s.Files["assets/checks"] = []byte(`{"saved":null}`)
	_, err = Observe(t.Context(), p, s, "", w.Created)
	require.ErrorContains(t, err, "numeric field")
}

func TestAcceptanceIndependentReviewAndBinding(t *testing.T) {
	w, p := testWork(), testPlan()
	steps := []task.Task{{ID: "T-1", Role: "dev", State: task.Done, Closed: &task.Closure{State: task.Done}, Result: &record.Ref{Revision: "revision-a"}}}
	r := Record{Work: w.ID, Brief: Intent(w), Plan: p}
	trial := r.Compare(w, steps, Source{}, Observation{Files: map[string]string{"page": "new"}, Criteria: map[string]bool{"purchase": true}})
	r.Run = &trial
	v := Judgment{Run: "stale", Criteria: map[string]Verdict{"purchase": {Pass: yes(true), Observation: "saw Buy"}}}
	require.ErrorContains(t, r.Judge(w, steps, "audit", v, w.Created), "stale")
	v.Run = trial.ID
	require.ErrorContains(t, r.Judge(w, steps, "dev", v, w.Created), "reserved")
	r.Plan.Reviewer = "dev"
	require.ErrorContains(t, r.Judge(w, steps, "dev", v, w.Created), "own work")
	steps[0].Role = "dev#2"
	require.ErrorContains(t, r.Judge(w, steps, "dev", v, w.Created), "own work")
	steps[0].Role = "dev"
	r.Plan.Reviewer = "audit"
	require.ErrorContains(t, r.Judge(w, steps, "audit", Judgment{Run: trial.ID}, w.Created), "every criterion")
	v.Criteria["purchase"] = Verdict{Pass: yes(false), Observation: "checkout is broken"}
	require.NoError(t, r.Judge(w, steps, "audit", v, w.Created))
	require.Error(t, r.Approved(w, steps))
	require.ErrorContains(t, r.Judge(w, steps, "audit", Judgment{Run: trial.ID}, w.Created), "already reviewed")
	steps[0].Result.Revision = "revision-b"
	require.ErrorContains(t, r.Current(w, steps), "revisions changed")
	w.AcceptanceTurn++
	require.ErrorContains(t, r.Current(w, steps), "opening")
}

func TestAcceptanceOutcomeDatesAndReadings(t *testing.T) {
	w, p := testWork(), testPlan()
	start := w.Created
	p.Goal = &Goal{Metric: "returns", Unit: "items", Owner: "alex", Target: number(5), Baseline: number(10), Due: start.Add(15 * 24 * time.Hour)}
	require.NoError(t, p.Check(w, start))
	r := Record{Plan: p}
	w.State = work.Done
	w.Closed = &work.Closure{At: start.Add(time.Hour), By: "hand", State: work.Done}
	report := ReportFor(w, r, start)
	require.Nil(t, report.LeadSeconds)
	w.Closed.Acceptance = "review"
	when := w.Closed.At.Add(7 * 24 * time.Hour)
	require.False(t, ReportFor(w, r, when.Add(-time.Nanosecond)).Checks[0].Pending)
	report = ReportFor(w, r, when)
	require.True(t, report.Checks[0].Pending)
	require.False(t, report.Checks[1].Pending)
	require.Equal(t, 3600.0, *report.LeadSeconds)
	v := Reading{Metric: "returns", Unit: "items", Value: number(4), Source: "warehouse", Observed: when}
	require.Error(t, r.Measure(w, v, start))
	require.NoError(t, r.Measure(w, v, when))
	require.NoError(t, r.Measure(w, v, when))
	require.Len(t, r.Measures, 1)
	require.True(t, r.Measures[0].Met)
	require.Equal(t, -6.0, r.Measures[0].Delta)
	v.Value = number(8)
	require.ErrorContains(t, r.Measure(w, v, when), "another reading")
	report = ReportFor(w, r, p.Goal.Due)
	require.False(t, report.Checks[0].Pending)
	require.True(t, report.Checks[1].Pending)
	v.Observed = p.Goal.Due
	require.NoError(t, r.Measure(w, v, v.Observed))
	require.False(t, ReportFor(w, r, v.Observed).Latest.Met)
	w.Closed.Acceptance = "new-delivery"
	require.Nil(t, ReportFor(w, r, v.Observed).Latest)
}

func TestAcceptanceImmutableRecordRetryAndCorruption(t *testing.T) {
	dir := t.TempDir()
	w := testWork()
	r := Record{Work: w.ID, Plan: testPlan(), Brief: Intent(w)}
	copy := w
	require.NoError(t, Save(dir, &w, r))
	require.NoError(t, Save(dir, &copy, r))
	require.Equal(t, w.Acceptance, copy.Acceptance)
	require.Len(t, w.Acceptance, 64)
	first := w.Acceptance
	r.Before.At = w.Created
	require.NoError(t, Save(dir, &w, r))
	require.NotEqual(t, first, w.Acceptance)
	got, err := Load(dir, w.ID, w.Acceptance)
	require.NoError(t, err)
	require.Equal(t, first, got.Previous)
	raw, err := json.Marshal(got)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "acceptance", w.ID, first+".json"), raw, 0o600))
	_, err = Load(dir, w.ID, first)
	require.ErrorContains(t, err, "changed")
	_, err = Load(dir, w.ID, strings.Repeat("../", 16))
	require.Error(t, err)
}
