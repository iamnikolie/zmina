package acceptance

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
)

type Observation struct {
	At         time.Time                `json:"at"`
	Digest     string                   `json:"digest"`
	Files      map[string]string        `json:"files"`
	Criteria   map[string]bool          `json:"criteria"`
	Journeys   map[string][]VisitResult `json:"journeys,omitempty"`
	Indicators map[string]float64       `json:"indicators,omitempty"`
}

type Source struct {
	Task     string `json:"task"`
	Revision string `json:"revision"`
}

type Run struct {
	ID          string             `json:"id"`
	Turn        int                `json:"turn"`
	Source      Source             `json:"source"`
	Proof       string             `json:"proof"`
	After       Observation        `json:"after"`
	Changes     []Change           `json:"changes,omitempty"`
	Regressions map[string]float64 `json:"regressions,omitempty"`
	Failures    []string           `json:"failures,omitempty"`
}

type Verdict struct {
	Pass        *bool  `json:"pass"`
	Observation string `json:"observation"`
}

type Judgment struct {
	Run      string             `json:"run"`
	Criteria map[string]Verdict `json:"criteria"`
}
type Review struct {
	Judgment
	By       string    `json:"by"`
	At       time.Time `json:"at"`
	Accepted bool      `json:"accepted"`
}

// SourceOf resolves an exact local artifact reference in an immutable author
// handoff. A URL, review, task title or latest note cannot satisfy the link.
func SourceOf(dir string, p Plan, steps []task.Task) (Source, error) {
	name := filepath.Join(p.Root, p.Artifact)
	return sourceOf(dir, name, work.Proof(steps))
}

func sourceOf(dir, name string, proof []work.StepProof) (Source, error) {
	for _, t := range proof {
		rev := t.Revision
		if rev == "" || t.ReviewOf != "" {
			continue
		}
		doc, err := record.Load(dir, "result", t.Task, rev)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(doc.Values["artifacts"], "\n") {
			if strings.TrimSpace(line) == name {
				return Source{Task: t.Task, Revision: rev}, nil
			}
		}
	}
	return Source{}, fmt.Errorf("a done author must name %q on its own line in artifacts", name)
}

func proofOf(steps []task.Task) string {
	rows := work.Proof(steps)
	sort.Slice(rows, func(i, j int) bool { return rows[i].Task < rows[j].Task })
	return digest(rows)
}

// Binding is compared again under the crew lock after slower probes outside it.
func Binding(w work.Work, steps []task.Task) string {
	return digest([]any{w.ID, Intent(w), w.Acceptance, w.AcceptanceTurn, w.State, proofOf(steps)})
}

func Observe(ctx context.Context, p Plan, s Snapshot, origin string, now time.Time) (Observation, error) {
	o := Observation{At: now, Digest: s.Digest(), Files: s.Manifest, Criteria: map[string]bool{}, Indicators: map[string]float64{}}
	for _, c := range p.Criteria {
		o.Criteria[c.ID] = bytes.Contains(s.Files[c.File], []byte(c.Contains))
	}
	for _, g := range p.Guardrails {
		var values map[string]json.RawMessage
		var n *float64
		if err := json.Unmarshal(s.Files[g.File], &values); err != nil || json.Unmarshal(values[g.Field], &n) != nil || n == nil {
			return o, fmt.Errorf("%s requires numeric field %s in %s", g.ID, g.Field, g.File)
		}
		o.Indicators[g.ID] = *n
	}
	runs, err := journeys(ctx, p, s, origin)
	o.Journeys = runs
	return o, err
}

// Compare evaluates the identical plan on both sides. A mismatch is retained
// as evidence, never converted into an approval by a reviewer.
func (r Record) Compare(w work.Work, steps []task.Task, source Source, after Observation) Run {
	t := Run{ID: rand.Text(), Turn: w.AcceptanceTurn, Source: source, Proof: proofOf(steps), After: after, Regressions: map[string]float64{}}
	fail := func(reason string) { t.Failures = append(t.Failures, reason) }
	if Intent(w) != r.Brief {
		fail("work requirements changed since approval")
	}
	if after.Files[r.Plan.Artifact] == "" || after.Files[r.Plan.Artifact] == Hash(nil) {
		fail("missing or empty artifact")
	}
	t.Changes = changes(r.Before.Files, after.Files, r.Plan.Areas)
	for _, c := range t.Changes {
		if c.Outside {
			fail("outside scope: " + c.File)
		}
	}
	for _, c := range r.Plan.Criteria {
		if !after.Criteria[c.ID] {
			fail("criterion: " + c.ID)
		}
	}
	for _, j := range r.Plan.Journeys {
		got := after.Journeys[j.ID]
		if len(got) != len(j.Steps) {
			fail("incomplete journey: " + j.ID)
			continue
		}
		for i, s := range got {
			if !s.Matched || s.Path != j.Steps[i].Path {
				fail(fmt.Sprintf("journey %s visit %d", j.ID, i+1))
			}
		}
	}
	for _, g := range r.Plan.Guardrails {
		before, ok := r.Before.Indicators[g.ID]
		val, ok2 := after.Indicators[g.ID]
		if !ok || !ok2 {
			fail("missing indicator: " + g.ID)
			continue
		}
		delta := val - before
		if g.Better == "higher" {
			delta = -delta
		}
		t.Regressions[g.ID] = delta
		if delta > g.MaxWorse {
			fail("regression: " + g.ID)
		}
	}
	return t
}

func (r Record) Current(w work.Work, steps []task.Task) error {
	if r.Attempt != "" {
		return errors.New("incomplete acceptance trial, run acceptance again")
	}
	if r.Run == nil || r.Run.Turn != w.AcceptanceTurn {
		return errors.New("need a run for this opening")
	}
	if Intent(w) != r.Brief {
		return errors.New("scope changed since the approved plan")
	}
	if r.Run.Proof != proofOf(steps) {
		return errors.New("delivery revisions changed")
	}
	if len(r.Run.Failures) > 0 {
		return errors.New(strings.Join(r.Run.Failures, ", "))
	}
	return nil
}

// Judge requires observations for all approved requirements, including failed
// ones. A rejection is final for this run. A new run needs a fresh review.
func (r *Record) Judge(w work.Work, steps []task.Task, by string, v Judgment, now time.Time) error {
	if err := r.Current(w, steps); err != nil {
		return err
	}
	if by != r.Plan.Reviewer || by == "" {
		return fmt.Errorf("review reserved for %s", r.Plan.Reviewer)
	}
	for _, t := range steps {
		if route.Base(t.Role) == route.Base(by) && t.Review == nil && t.Verify == nil {
			return errors.New("an author cannot accept their own work")
		}
	}
	if v.Run != r.Run.ID {
		return errors.New("review names a stale run")
	}
	if r.Review != nil {
		if digest(r.Review.Judgment) == digest(v) {
			return nil
		}
		return errors.New("already reviewed, run a new trial")
	}
	if len(v.Criteria) != len(r.Plan.Criteria) {
		return errors.New("address every criterion exactly once")
	}
	accepted := true
	for _, c := range r.Plan.Criteria {
		result := v.Criteria[c.ID]
		if result.Pass == nil || strings.TrimSpace(result.Observation) == "" {
			return fmt.Errorf("supply pass and observation for %s", c.ID)
		}
		accepted = accepted && *result.Pass
	}
	r.Review = &Review{Judgment: v, By: by, At: now, Accepted: accepted}
	return nil
}

func (r Record) Approved(w work.Work, steps []task.Task) error {
	if err := r.Current(w, steps); err != nil {
		return err
	}
	if r.Review == nil || r.Review.Run != r.Run.ID || r.Review.By != r.Plan.Reviewer || !r.Review.Accepted {
		return fmt.Errorf("needs independent acceptance by %s", r.Plan.Reviewer)
	}
	for _, t := range steps {
		if route.Base(t.Role) == route.Base(r.Review.By) && t.Review == nil && t.Verify == nil {
			return errors.New("reviewer is also an author")
		}
	}
	return nil
}

// CheckAuthors reads immutable handoffs outside the crew lock. A later
// reassignment cannot turn an original author into an independent judge.
// The caller must also compare Binding under the lock before publishing.
func (r Record) CheckAuthors(c *crew.Crew, steps []task.Task) error {
	if r.Run == nil {
		return errors.New("need a trial before checking authors")
	}
	found := false
	reviewer := route.Base(c.Canonical(r.Plan.Reviewer))
	for _, p := range work.Proof(steps) {
		if p.Revision == "" || p.ReviewOf != "" {
			continue
		}
		doc, err := record.Load(c.StateDir(), "result", p.Task, p.Revision)
		if err != nil || doc.Task != p.Task || doc.Role == "" || doc.By == "" {
			return fmt.Errorf("pinned author handoff unavailable for %s", p.Task)
		}
		if route.Base(c.Canonical(doc.Role)) == reviewer || route.Base(c.Canonical(doc.By)) == reviewer {
			return fmt.Errorf("an author of %s cannot accept their own work", p.Task)
		}
		if p.Task == r.Run.Source.Task && p.Revision == r.Run.Source.Revision {
			found = true
		}
	}
	if !found {
		return errors.New("pinned author handoff unavailable")
	}
	return nil
}

// CheckDelivery also verifies the reviewed bytes are still available at
// delivery. Never execute the staged code or make network requests on a beat.
func CheckDelivery(c *crew.Crew, w work.Work, steps []task.Task) error {
	r, err := Load(c.StateDir(), w.ID, w.Acceptance)
	if err != nil {
		return err
	}
	if err = r.Approved(w, steps); err != nil {
		return err
	}
	if err = r.CheckAuthors(c, steps); err != nil {
		return err
	}
	return r.CheckStage(c.Dir)
}

// CheckStage reads only the bounded local tree. Repeat at the point of
// automatic closure because the staged files can change outside the lock.
func (r Record) CheckStage(stage string) error {
	if r.Run == nil {
		return errors.New("missing acceptance trial")
	}
	s, err := Capture(stage, r.Plan)
	if err != nil {
		return err
	}
	if s.Digest() != r.Run.After.Digest {
		return errors.New("staged files changed since acceptance")
	}
	return nil
}
