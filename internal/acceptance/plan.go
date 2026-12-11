// Package acceptance compares an approved work brief to a staged delivery,
// keeping independent observations and follow-up measurements per opening.
package acceptance

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/work"
)

// Plan is set by the owner before delivery. Paths other than Root are relative
// to the dedicated staging directory, never interpreted as shell commands.
type Plan struct {
	Root       string      `json:"root"`
	Artifact   string      `json:"artifact"`
	Reviewer   string      `json:"reviewer"`
	Requested  time.Time   `json:"requested_at,omitzero"`
	Areas      []string    `json:"areas"`
	Criteria   []Criterion `json:"criteria"`
	Journeys   []Journey   `json:"journeys,omitempty"`
	Guardrails []Guardrail `json:"guardrails,omitempty"`
	Goal       *Goal       `json:"goal,omitempty"`
}

type Criterion struct {
	ID          string `json:"id"`
	Requirement string `json:"requirement"`
	File        string `json:"file"`
	Contains    string `json:"contains"`
}

// Each journey gets its own cookie jar. A scenario starts fresh on each run.
type Journey struct {
	ID    string  `json:"id"`
	Steps []Visit `json:"steps"`
}

type Visit struct {
	Path     string `json:"path"`
	Status   int    `json:"status"`
	Contains string `json:"contains"`
}

// Guardrail checks a measured numeric value in a JSON fixture. MaxWorse is
// the permitted absolute regression relative to the pre-delivery value.
type Guardrail struct {
	ID       string  `json:"id"`
	File     string  `json:"file"`
	Field    string  `json:"field"`
	Better   string  `json:"better"`
	MaxWorse float64 `json:"max_worse"`
}

type Goal struct {
	Metric   string    `json:"metric"`
	Unit     string    `json:"unit"`
	Owner    string    `json:"owner"`
	Baseline *float64  `json:"baseline"`
	Target   *float64  `json:"target"`
	Due      time.Time `json:"due"`
}

type Brief struct {
	Title    string `json:"title"`
	Why      string `json:"why"`
	DoneWhen string `json:"done_when"`
	Delivery string `json:"delivery,omitempty"`
}

func Intent(w work.Work) Brief { return Brief{w.Title, w.Why, w.DoneWhen, w.Delivery} }

// Record is immutable on disk. A successful write of the work file publishes
// a new reference. Until then an interrupted command has had no effect.
type Record struct {
	Work     string      `json:"work"`
	Previous string      `json:"previous,omitempty"`
	Planned  time.Time   `json:"planned_at"`
	Brief    Brief       `json:"brief"`
	Plan     Plan        `json:"plan"`
	Before   Observation `json:"before"`
	// Attempt is set before probes begin. An interrupted or failed probe can never inherit a prior verdict.
	Attempt   string            `json:"incomplete_trial,omitempty"`
	Run       *Run              `json:"run,omitempty"`
	Review    *Review           `json:"review,omitempty"`
	Measures  []Measurement     `json:"measurements,omitempty"`
	Reminders map[string]string `json:"reminders,omitempty"`
}

func Hash(data []byte) string { d := sha256.Sum256(data); return hex.EncodeToString(d[:]) }

func digest(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return Hash(data)
}

var refRE = regexp.MustCompile("^[0-9a-f]{64}$")
var idRE = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$")

func Load(dir, id, ref string) (Record, error) {
	var r Record
	if !work.ValidID(id) || !refRE.MatchString(ref) {
		return r, fmt.Errorf("%s has no valid acceptance record", id)
	}
	data, err := os.ReadFile(filepath.Join(dir, "acceptance", id, ref+".json"))
	if err != nil {
		return r, err
	}
	if Hash(data) != ref {
		return r, errors.New("acceptance record changed")
	}
	if err = json.Unmarshal(data, &r); err != nil {
		return r, err
	}
	if r.Work != id {
		return r, errors.New("acceptance belongs to a different work")
	}
	return r, nil
}

// Save runs under the crew lock. The caller publishes the reference by saving w.
func Save(dir string, w *work.Work, r Record) error {
	if r.Work != w.ID || !work.ValidID(w.ID) {
		return errors.New("invalid acceptance work")
	}
	r.Previous = w.Acceptance
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	ref := Hash(data)
	base := filepath.Join(dir, "acceptance", w.ID)
	if err = fsx.MkdirAll(base, 0o700); err != nil {
		return err
	}
	if err = fsx.CreateFile(filepath.Join(base, ref+".json"), data, 0o600); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		if _, err = Load(dir, w.ID, ref); err != nil {
			return err
		}
	}
	w.Acceptance = ref
	return nil
}

// Input reads a caller-selected JSON document with strict field names.
func Input(file string, v any) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	const maxInput = 128 * 1024
	raw, err := io.ReadAll(io.LimitReader(f, maxInput+1))
	if err != nil {
		return err
	}
	if len(raw) > maxInput {
		return errors.New("acceptance file exceeds 128 KiB")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err = d.Decode(v); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("expected one JSON document")
	}
	return nil
}

func (p Plan) Check(w work.Work, now time.Time) error {
	if !w.State.Open() || strings.TrimSpace(w.DoneWhen) == "" {
		return errors.New("plan needs an open work with a done check")
	}
	if !p.Requested.IsZero() && p.Requested.After(w.Created) {
		return errors.New("requested_at must be at or before work creation")
	}
	if !local(p.Root) || !local(p.Artifact) {
		return errors.New("root and artifact must be relative local paths")
	}
	if strings.TrimSpace(p.Reviewer) == "" || len(p.Areas) == 0 || len(p.Criteria) == 0 {
		return errors.New("name a reviewer, allowed areas and criteria")
	}
	for _, area := range p.Areas {
		if !local(area) {
			return fmt.Errorf("invalid area %q", area)
		}
	}
	ids := map[string]bool{}
	take := func(id string) bool {
		if ids[id] || !idRE.MatchString(id) {
			return false
		}
		ids[id] = true
		return true
	}
	for _, c := range p.Criteria {
		if !take(c.ID) || !local(c.File) || strings.TrimSpace(c.Requirement) == "" || strings.TrimSpace(c.Contains) == "" {
			return fmt.Errorf("invalid or duplicate criterion %q", c.ID)
		}
	}
	n := 0
	for _, j := range p.Journeys {
		if !take(j.ID) || len(j.Steps) == 0 {
			return fmt.Errorf("invalid or duplicate journey %q", j.ID)
		}
		for _, v := range j.Steps {
			n++
			if n > 24 || !visitPath(v.Path) || v.Status < 200 || v.Status > 599 || strings.TrimSpace(v.Contains) == "" {
				return fmt.Errorf("invalid visit in %s (at most 24 visits)", j.ID)
			}
		}
	}
	for _, g := range p.Guardrails {
		if !take(g.ID) || !local(g.File) || strings.TrimSpace(g.Field) == "" || g.MaxWorse < 0 || (g.Better != "higher" && g.Better != "lower") {
			return fmt.Errorf("invalid or duplicate guardrail %q", g.ID)
		}
	}
	if g := p.Goal; g != nil {
		if strings.TrimSpace(g.Metric) == "" || strings.TrimSpace(g.Unit) == "" || strings.TrimSpace(g.Owner) == "" || g.Baseline == nil || g.Target == nil || *g.Baseline == *g.Target || !g.Due.After(now) {
			return errors.New("goal needs metric, unit, owner, distinct baseline and target, and a future due time")
		}
	}
	return nil
}
