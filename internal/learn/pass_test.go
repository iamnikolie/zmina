package learn

import (
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVetKeepsThreeWholeCandidatesOfRisenSignals(t *testing.T) {
	whole := func(signal, title string) Candidate {
		return Candidate{Signal: signal, Title: title, Evidence: "e", Cause: "c", Change: "x.go: f", Forecast: "f", Risk: "r"}
	}

	risen := []Rise{{Signal: "stuck"}, {Signal: "renoted"}}
	got, err := Vet(Answer{Candidates: []Candidate{
		whole("panic", "not risen"), whole("stuck", "a"), {Signal: "stuck", Title: "half"}, whole("renoted", "b"),
		whole("stuck", "c"), whole("stuck", "d"),
	}}, risen)
	require.NoError(t, err)
	require.Len(t, got, 3)
	assert.Equal(t, []string{"C-1", "C-2", "C-3"}, []string{got[0].ID, got[1].ID, got[2].ID})
	assert.Equal(t, []string{"a", "b", "c"}, []string{got[0].Title, got[1].Title, got[2].Title})

	none, err := Vet(Answer{}, risen)
	require.NoError(t, err)
	assert.Empty(t, none, "no candidate is an answer")

	_, err = Vet(Answer{Candidates: []Candidate{whole("panic", "x")}}, risen)
	assert.Error(t, err, "only unusable candidates is a failed pass")
}

func TestPicked(t *testing.T) {
	cands := []Candidate{{ID: "C-1"}, {ID: "C-2"}}

	for answer, want := range map[string]string{"C-2": "C-2", "c-1": "C-1", "c2": "C-2", "C 2": "C-2",
		"C-1: shorter stuck limit": "C-1", "nothing": "", "C-3": "", "": "", "yes": "", "C-12": ""} {
		assert.Equal(t, want, Picked(answer, cands), answer)
	}
}

func TestReportAndOption(t *testing.T) {
	c := Candidate{ID: "C-1", Signal: "stuck", Title: "Wake a role that sat busy past its own limit, a long title it is",
		Evidence: "12 in a week", Cause: "c", Change: "internal/shift/tick.go: stuckCheck", Forecast: "at most 4", Risk: "r"}
	assert.LessOrEqual(t, len([]rune(Option(c))), 45)
	assert.True(t, strings.HasPrefix(Option(c), "C-1: Wake"))

	body := Report("2026-11-29", []string{"acme", "box/acme"}, []Rise{{Signal: "stuck", Weeks: []int{-1, 4, 12}, X: 12, M: 4,
		Crews: map[string]int{"acme": 9, "box/acme": 3}}}, []Candidate{c}, "a quiet week otherwise",
		[]string{"C-2 (renoted): helped"}, []string{"box: no answer"}, 1.234)

	for _, want := range []string{"title: zmina learns from its shifts: the week to 2026-11-29", "| stuck | - · 4 · 12 | 12 | 4.0 | acme 9, box/acme 3 |",
		"## C-1 · Wake", "- **Change:** internal/shift/tick.go: stuckCheck", "## Note", "## Checked", "- C-2 (renoted): helped",
		"Not counted: box: no answer.", "$1.23", "with C-1 or nothing"} {
		assert.Contains(t, body, want)
	}

	assert.Contains(t, Report("2026-11-29", nil, nil, nil, "", nil, nil, 0), "No candidate this week")
}

func TestVerdict(t *testing.T) {
	const from = "2026-11-02"

	rows := func(perWeek, weeks int) []Row {
		var out []Row
		for d := range weeks * 7 {
			r := Row{Day: AddDays(from, d), Crew: "acme"}
			if d%7 < perWeek {
				r.Counts = map[string]map[string]int{"stuck": {"dev": 1}}
			}

			out = append(out, r)
		}

		return out
	}

	assert.Equal(t, 2, Window(4))
	assert.Equal(t, 8, Window(0.5))
	assert.Equal(t, 4, Window(2))

	v, _, weeks := Verdict(rows(0, 1), "stuck", 4, from, AddDays(from, 6))
	assert.Equal(t, Waiting, v)
	assert.Equal(t, 2, weeks)

	v, k, _ := Verdict(rows(0, 2), "stuck", 4, from, AddDays(from, 13))
	assert.Equal(t, Helped, v, "none in two weeks where eight were the rate")
	assert.Equal(t, 0, k)

	v, _, _ = Verdict(rows(4, 2), "stuck", 4, from, AddDays(from, 13))
	assert.Equal(t, NotHelped, v)

	v, _, _ = Verdict(rows(3, 2), "stuck", 4, from, AddDays(from, 13))
	assert.Equal(t, Unclear, v, "six where eight were expected says nothing")

	assert.Contains(t, VerdictLine("C-1", "stuck", Helped, 0, 2, 4), "C-1 (stuck): helped — 0 in 2 weeks after it shipped, the old rate would give 8.0")
}

func TestVerdictWantsEveryDayCounted(t *testing.T) {
	v, k, _ := Verdict(nil, "stuck", 4, "2026-11-01", "2026-11-30")
	assert.Equal(t, Unclear, v, "no day counted is no fall: count=%d", k)

	var rows []Row
	for d := range 14 {
		rows = append(rows, Row{Day: AddDays("2026-11-02", d), Crew: "acme"})
	}

	v, _, _ = Verdict(rows, "stuck", 4, "2026-11-02", "2026-11-30", "acme")
	assert.Equal(t, Helped, v)

	v, _, _ = Verdict(rows, "stuck", 4, "2026-11-02", "2026-11-30", "acme", "default")
	assert.Equal(t, Unclear, v, "a crew of the base with no row in the window")
	assert.Equal(t, 14, Missing(rows, "2026-11-02", "2026-11-15", "acme", "default"))

	v, _, _ = Verdict(rows[1:], "stuck", 4, "2026-11-02", "2026-11-30")
	assert.Equal(t, Unclear, v, "a day of the window not counted")
}

func TestVerdictOnALargeRate(t *testing.T) {
	rows := []Row{{Day: "2026-11-01", Crew: "acme", Counts: map[string]map[string]int{"stuck": {"dev": 1000}}}}
	for i := 1; i < 14; i++ {
		rows = append(rows, Row{Day: AddDays("2026-11-01", i), Crew: "acme"})
	}

	v, k, _ := Verdict(rows, "stuck", 500, "2026-11-01", "2026-11-30")
	assert.Equal(t, NotHelped, v, "count=%d is what the old rate gives", k)

	rows[0].Counts["stuck"]["dev"] = 900
	v, _, _ = Verdict(rows, "stuck", 500, "2026-11-01", "2026-11-30")
	assert.Equal(t, Helped, v, "900 where 1000 were the rate is a fall at this size")

	assert.InDelta(t, 0.5, poissonCDF(1000, 1000), 0.02)
	assert.Less(t, poissonCDF(900, 1000), 0.001)
	assert.InDelta(t, math.Exp(-8), poissonCDF(0, 8), 1e-12)
}
