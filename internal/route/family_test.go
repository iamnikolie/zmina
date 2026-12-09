package route

import (
	"testing"

	"github.com/iamnikolie/zmina/internal/limits"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFamily(t *testing.T) {
	cases := []struct{ runtime, model, want string }{
		{"", "", FamilyClaude},
		{"claude", "", FamilyClaude},
		{"codex", "", FamilyCodex},
		{"claude", "opus", FamilyClaude},
		{"claude", "sonnet[1m]", FamilyClaude},
		{"claude", "claude-opus-5-5", FamilyClaude},
		{"codex", "gpt-6.1", FamilyCodex},
		{"codex", "o4-mini", FamilyCodex},
		{"codex", "gpt-5-codex", FamilyCodex},
		// The model the crew file names wins over the runtime: a seat behind a proxy runs the other family.
		{"claude", "openai/gpt-6", FamilyCodex},
		{"codex", "anthropic/claude-sonnet-5-5", FamilyClaude},
		// A model of no known family is the runtime's.
		{"codex", "local-model", FamilyCodex},
		{"claude", "default", FamilyClaude},
		// antigravity runs Gemini models and third-party ones: the model says which; with none, or one of no known family, gemini.
		{"antigravity", "", FamilyGemini},
		{"antigravity", "gemini-3-pro", FamilyGemini},
		{"antigravity", "Gemini-3-Flash", FamilyGemini},
		{"antigravity", "claude-sonnet-5-5", FamilyClaude},
		{"antigravity", "gpt-oss-120b", FamilyCodex},
		{"antigravity", "local-model", FamilyGemini},
		{"claude", "google/gemini-3-pro", FamilyGemini},
		{"codex", "o3", FamilyCodex},
		{"codex", "codex-mini", FamilyCodex},
	}

	for _, c := range cases {
		assert.Equal(t, c.want, Family(c.runtime, c.model), "%s %s", c.runtime, c.model)
	}
}

// With no seat of the other family that can take it, the route names nobody: neither the review rule nor the pool falls
// back to the author's family.
func TestNoSeatOfTheOtherFamilyNamesNobody(t *testing.T) {
	in := Input{Kind: ReviewKind, Of: &Task{ID: "T-14", Seat: "dev"}, Rereview: true}
	seats := with(crewSeats(), asleep(codex("codex-dev", StateIdle)), claude("dev2", StateIdle), claude("dev3", StateIdle))

	d := Decide(table, in, env(seats, plans(41, 50)))

	assert.False(t, d.Matched(), d.Headline())
	assert.Empty(t, d.To)
	assert.Contains(t, d.Why, "review of T-14 by dev (claude): no seat of another model family than claude can take it")

	for _, s := range d.Trace {
		if s.Rule == Pool.Number() {
			assert.Equal(t, "a review is the review rule's", s.Why, "the pool takes no review from rule 5")
		}
	}

	// A first review whose first seat is asleep and whose other codex seat is busy queues on that seat, never a claude one.
	first := Input{Kind: ReviewKind, Of: &Task{ID: "T-14", Seat: "dev"}}
	d = Decide(Table{Busy: PoolOnly, Rules: table.Rules}, first,
		env(with(seats, asleep(codex("codex-reviewer", StateIdle)), codex("codex-dev", StateBusy, "T-9")), plans(41, 50)))
	assert.Equal(t, "codex-dev", d.To, d.Why)
	assert.Contains(t, d.Why, "no copy or free seat of its plan: it queues behind its work")
}

// An author that is no seat of this crew has no family the route can read: it names nobody rather than guess.
func TestAnAuthorOfNoKnownFamilyNamesNobody(t *testing.T) {
	d := Decide(table, Input{Kind: ReviewKind, Of: &Task{ID: "T-14", Seat: "gone"}}, env(crewSeats(), plans(41, 50)))

	assert.False(t, d.Matched(), d.Headline())
	assert.Contains(t, d.Why, "the author's model family is not known (gone is not a seat of this crew)")
}

// The flags of the work's project never take a review from the review rule: not the project's owner, not another crew's
// repo, first review or re-review.
func TestReviewIsRuleFiveWhateverTheProjectFlags(t *testing.T) {
	seats := with(crewSeats(), claude("app-dev", StateIdle), codex("codex-dev", StateIdle))

	for _, in := range []Input{
		{Project: "app"},
		{Repo: "/work/app"},
		{Repo: "/work/app", Project: "app"},
		{Repo: "/work/acme-lg/shop"},
	} {
		for _, rereview := range []bool{false, true} {
			in.Kind, in.Of, in.Rereview = ReviewKind, &Task{ID: "T-14", Seat: "app-dev"}, rereview

			d := Decide(table, in, env(seats, plans(41, 50)))

			require.Equal(t, 5, d.Rule, "%+v: %s", in, d.Headline())
			assertOtherFamily(t, in, seats, d)
		}
	}
}

// The kind rule never takes a review from rule 5, even a seat of the other family it names for reviews (zmina's review loop
// takes rule 5's answer only), and a free seat of a busy reviewer's plan of the author's family is passed over: the busy
// policy never brings the family back.
func TestKindAndBusyPolicyKeepTheFamily(t *testing.T) {
	kind := Table{Rules: []Rule{
		{Kind: WorkKind, Owners: map[string]string{"review": "dev2"}},
		{Kind: Review, First: "codex-reviewer"},
	}}

	d := Decide(kind, Input{Kind: ReviewKind, Of: &Task{ID: "T-1", Seat: "dev"}}, env(crewSeats(), plans(41, 50)))
	assert.Equal(t, "codex-reviewer", d.To, d.Why)
	assert.Equal(t, "a review is the review rule's", d.Trace[0].Why)

	d = Decide(Table{Rules: []Rule{
		{Kind: WorkKind, Owners: map[string]string{"review": "codex-dev"}},
		{Kind: Review, First: "codex-reviewer"},
	}}, Input{Kind: ReviewKind, Of: &Task{ID: "T-1", Seat: "dev"}}, env(crewSeats(), plans(41, 50)))
	assert.Equal(t, 5, d.Rule, "a kind's seat of the other family does not answer either: %s", d.Headline())
	assert.Equal(t, "codex-reviewer", d.To)

	// codex-two bills the codex plan but its crew file names a claude model: not a free seat of the plan for a claude author.
	busy := Table{Busy: PoolOnly, Rules: []Rule{
		{Kind: Review, First: "codex-reviewer"},
		{Kind: Pool, Seats: []string{"codex-two", "codex-dev"}},
	}}
	seats := with(crewSeats(), codex("codex-reviewer", StateBusy, "T-9"), familied(codex("codex-two", StateIdle), FamilyClaude),
		codex("codex-dev", StateDown))

	d = Decide(busy, Input{Kind: ReviewKind, Of: &Task{ID: "T-1", Seat: "dev"}}, env(seats, plans(41, 50)))
	assert.Equal(t, "codex-dev", d.To, d.Why)
}

// The cases the dispatcher corrected by hand in one wave (the route named the author's own family, or the project's owner
// for its own re-check), with neutral names: app-dev owns project app, its copies did the work, codex-dev and
// codex-reviewer run the codex family, everyone else claude.
func TestReviewCasesFromTheLedger(t *testing.T) {
	base := with(crewSeats(), claude("app-dev", StateBusy, "T-9"), claude("app-dev#2", StateIdle), claude("app-dev#3", StateIdle),
		claude("dev", StateIdle), claude("dev2", StateIdle), claude("dev3", StateIdle))

	cases := []struct {
		name  string
		in    Input
		seats []Seat
		to    string
	}{
		{name: "the owner's own re-check, with --project: rule 3 named the author",
			in:    Input{Kind: ReviewKind, Of: &Task{ID: "T-1", Seat: "app-dev"}, Rereview: true, Project: "app"},
			seats: base, to: "codex-dev"},
		{name: "a codex copy's work: the first seat, codex, was named",
			in:    Input{Kind: ReviewKind, Of: &Task{ID: "T-2", Seat: "codex-dev#2"}, Project: "docs"},
			seats: with(base, codex("codex-dev#2", StateIdle)), to: "dev"},
		{name: "round 2 of a copy's work: an idle claude seat was named",
			in:    Input{Kind: ReviewKind, Of: &Task{ID: "T-3", Seat: "app-dev#3"}, Rereview: true, Project: "app"},
			seats: base, to: "codex-dev"},
		{name: "round 3 of dev's work, with --project: the owner's copy, then dev2, were named",
			in:    Input{Kind: ReviewKind, Of: &Task{ID: "T-4", Seat: "dev"}, Rereview: true, Project: "app"},
			seats: with(base, codex("codex-reviewer", StateBusy, "T-9")), to: "codex-dev"},
		{name: "dev's work after a cut, codex-dev busy: its copy, never dev2",
			in:    Input{Kind: ReviewKind, Of: &Task{ID: "T-4", Seat: "dev"}, Rereview: true, Repo: "/work/app"},
			seats: with(base, codex("codex-dev", StateBusy, "T-9")), to: "codex-dev#2"},
		{name: "round 3 of a copy's work, with --project",
			in:    Input{Kind: ReviewKind, Of: &Task{ID: "T-5", Seat: "app-dev#3"}, Rereview: true, Project: "app"},
			seats: with(base, codex("codex-reviewer", StateIdle)), to: "codex-dev"},
		{name: "round 3 of another copy's work, a reviewer copy up",
			in:    Input{Kind: ReviewKind, Of: &Task{ID: "T-6", Seat: "app-dev#2"}, Rereview: true, Project: "app"},
			seats: with(base, codex("codex-reviewer#2", StateIdle), codex("codex-dev", StateBusy, "T-9")), to: "codex-dev#2"},
		{name: "a narrow re-check, every codex seat busy but an idle copy",
			in:    Input{Kind: ReviewKind, Of: &Task{ID: "T-4", Seat: "dev"}, Rereview: true, Project: "app"},
			seats: with(base, codex("codex-dev", StateBusy, "T-9"), codex("codex-dev#2", StateIdle), codex("codex-reviewer", StateBusy, "T-12")),
			to:    "codex-dev#2"},
		{name: "the remainder of a copy's work after a cut, first review",
			in:    Input{Kind: ReviewKind, Of: &Task{ID: "T-6", Seat: "app-dev#2"}, Project: "app"},
			seats: base, to: "codex-reviewer"},
		{name: "a copy's work, first review, with --repo",
			in:    Input{Kind: ReviewKind, Of: &Task{ID: "T-7", Seat: "app-dev#3"}, Repo: "/work/app"},
			seats: base, to: "codex-reviewer"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := Decide(table, c.in, env(c.seats, plans(41, 50)))

			assert.Equal(t, c.to, d.To, d.Headline())
			assert.Equal(t, 5, d.Rule)
			assert.NotEqual(t, Base(c.in.Of.Seat), Base(d.To))
			assertOtherFamily(t, c.in, c.seats, d)
		})
	}
}

func gemini(name string, st State, tasks ...string) Seat {
	return seat(name, RuntimeAntigravity, st, tasks...)
}

// agyClaude is an antigravity seat whose crew file names a claude-* model: the claude family, billed on agy's third-party pool.
func agyClaude(name string, st State, tasks ...string) Seat {
	return familied(seat(name, RuntimeAntigravity, st, tasks...), FamilyClaude)
}

// agy are the readings with agy's two pools: the Gemini one's week and the third-party one's, in percent; a negative one is
// unknown.
func agy(r limits.Report, geminiUsed, thirdPartyUsed float64) limits.Report {
	if geminiUsed >= 0 {
		r.AntigravityGemini = &limits.Antigravity{Week: &limits.Window{Used: geminiUsed}}
	}

	if thirdPartyUsed >= 0 {
		r.Antigravity3P = &limits.Antigravity{Week: &limits.Window{Used: thirdPartyUsed}}
	}

	return r
}

// An antigravity seat bills the agy pool of the model it runs: a Gemini model the Gemini pool, a claude-* model the
// third-party one. The other plans read as before.
func TestUsedReadsThePoolOfTheSeatsModel(t *testing.T) {
	e := env(nil, agy(plans(41, 50), 20, 90))

	cases := []struct {
		seat Seat
		want float64
	}{
		{claude("dev", StateIdle), 41},
		{codex("codex-dev", StateIdle), 50},
		{gemini("gem", StateIdle), 20},
		{familied(gemini("gem", StateIdle), FamilyGemini), 20},
		{agyClaude("agy-claude", StateIdle), 90},
	}

	for _, c := range cases {
		got, ok := e.used(c.seat)
		assert.True(t, ok, c.seat.Name)
		assert.InDelta(t, c.want, got, 0.001, c.seat.Name)
	}

	// A pool agy did not name, or a stale one, is unknown: nothing is guessed, and the other pool is not read instead.
	e = env(nil, agy(plans(41, 50), 20, -1))
	_, ok := e.used(agyClaude("agy-claude", StateIdle))
	assert.False(t, ok, "the third-party pool is not read")

	stale := agy(plans(41, 50), 20, 90)
	stale.AntigravityGemini.Week.Stale = true
	_, ok = env(nil, stale).used(gemini("gem", StateIdle))
	assert.False(t, ok, "a stale pool is unknown")
}

// The pool compares agy's pools with the other plans as plans of their own: two antigravity seats on different pools are two plans.
func TestPoolComparesAgysPools(t *testing.T) {
	pool := Table{Rules: []Rule{{Kind: Pool, Seats: []string{"dev", "codex-dev", "gem", "agy-claude"}}}}
	seats := []Seat{claude("dispatcher", StateIdle), claude("dev", StateIdle), codex("codex-dev", StateIdle), gemini("gem", StateIdle),
		agyClaude("agy-claude", StateIdle)}
	in := Input{Kind: "code", Repo: "/work/site"}

	d := Decide(pool, in, env(seats, agy(plans(41, 50), 20, 90)))
	assert.Equal(t, "gem", d.To, d.Why)
	assert.Contains(t, d.Why, "antigravity-gemini week 20% < claude 7d 41%")

	d = Decide(pool, in, env(seats, agy(plans(41, 50), 95, 10)))
	assert.Equal(t, "agy-claude", d.To, d.Why)
	assert.Contains(t, d.Why, "antigravity-3p week 10% < claude 7d 41%")

	// With agy's reading unknown the plans are not compared, as with any plan unknown.
	d = Decide(pool, in, env(seats, plans(41, 50)))
	assert.Contains(t, d.Why, "limits unknown")
}

// The triangle: a review goes to a seat of another family than the author's, any of the other two; a seat's family is its
// model's, so an antigravity seat on a claude-* model is barred from a claude author's work.
func TestReviewTriangle(t *testing.T) {
	tri := Table{Rules: []Rule{{Kind: Review, First: "codex-reviewer", Again: []string{"codex-reviewer", "agy-claude", "gem", "dev2"}}}}
	seats := []Seat{claude("dispatcher", StateIdle), claude("dev", StateIdle), claude("dev2", StateIdle), codex("codex-reviewer", StateIdle),
		gemini("gem", StateIdle), gemini("gem2", StateIdle), agyClaude("agy-claude", StateIdle)}
	l := agy(plans(41, 50), 20, 10)

	cases := []struct {
		name   string
		in     Input
		seats  []Seat
		to     string
		why    string
		barred map[string]string
	}{
		{name: "claude's work: the first seat, codex",
			in: Input{Kind: ReviewKind, Of: &Task{ID: "T-1", Seat: "dev"}}, seats: seats,
			to: "codex-reviewer", why: "T-1 by dev (claude), first review by codex-reviewer (codex)"},
		{name: "claude's work, codex busy: gemini, never the claude model on agy",
			in:    Input{Kind: ReviewKind, Of: &Task{ID: "T-1", Seat: "dev"}, Rereview: true},
			seats: with(seats, codex("codex-reviewer", StateBusy, "T-9")), to: "gem",
			why:    "gem (gemini) idle, not the author's model family",
			barred: map[string]string{"agy-claude": "the author's model family (claude)", "dev2": "the author's model family (claude)"}},
		{name: "gemini's work: the first seat, codex",
			in: Input{Kind: ReviewKind, Of: &Task{ID: "T-2", Seat: "gem"}}, seats: seats,
			to: "codex-reviewer", why: "T-2 by gem (gemini), first review by codex-reviewer (codex)"},
		{name: "gemini's work, codex busy: claude, on agy's third-party pool or its own",
			in:    Input{Kind: ReviewKind, Of: &Task{ID: "T-2", Seat: "gem2"}, Rereview: true},
			seats: with(seats, codex("codex-reviewer", StateBusy, "T-9")), to: "agy-claude",
			why:    "agy-claude (claude) idle, not the author's model family",
			barred: map[string]string{"gem": "the author's model family (gemini)"}},
		{name: "codex's work, the claude seat on agy busy: an idle gemini one before it",
			in:    Input{Kind: ReviewKind, Of: &Task{ID: "T-3", Seat: "codex-reviewer"}, Rereview: true},
			seats: with(seats, agyClaude("agy-claude", StateBusy, "T-9")), to: "gem",
			why: "gem (gemini) idle, not the author's model family"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := Decide(tri, c.in, env(c.seats, l))

			assert.Equal(t, c.to, d.To, d.Headline())
			assert.Contains(t, d.Why, c.why)
			assertOtherFamily(t, c.in, c.seats, d)

			for name, why := range c.barred {
				found := false

				for _, a := range d.Alternatives {
					if a.To == name {
						found = true

						assert.Equal(t, why, a.Why, name)
					}
				}

				assert.True(t, found, "%s is named among the alternatives", name)
			}
		})
	}
}
