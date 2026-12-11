package benchmark

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/execution"
)

type Variant struct {
	Name     string   `json:"name"`
	Role     string   `json:"role"`
	Model    string   `json:"model"`
	Strategy string   `json:"strategy"`
	Team     []string `json:"team"`
}
type Case struct {
	ID       string `json:"id"`
	Workload string `json:"workload"`
	Input    string `json:"input"`
	Expected string `json:"expected"`
}
type Suite struct {
	Variants []Variant `json:"variants"`
	Cases    []Case    `json:"cases"`
}
type Request struct {
	Variant Variant `json:"variant"`
	Input   string  `json:"input"`
	Repeat  int     `json:"repeat"`
}
type Response struct {
	Answer *string `json:"answer"`
	Cost   *int64  `json:"cost_micros,omitempty"`
}
type Trial struct {
	Case       string `json:"case"`
	Variant    string `json:"variant"`
	Repeat     int    `json:"repeat"`
	InputHash  string `json:"input_hash"`
	AnswerHash string `json:"answer_hash,omitempty"`
	Pass       bool   `json:"pass"`
	Error      string `json:"error,omitempty"`
	Millis     int64  `json:"millis"`
	Cost       *int64 `json:"cost_micros,omitempty"`
}
type Score struct {
	Variant  Variant `json:"variant"`
	Trials   int     `json:"trials"`
	Passed   int     `json:"passed"`
	Errors   int     `json:"errors"`
	Millis   int64   `json:"millis"`
	Cost     int64   `json:"known_cost_micros"`
	Unpriced int     `json:"unpriced"`
}
type Workload struct {
	Name      string  `json:"name"`
	Cases     int     `json:"cases"`
	Scores    []Score `json:"scores"`
	Preferred string  `json:"preferred,omitempty"`
	Reason    string  `json:"reason"`
}
type Report struct {
	SuiteHash string     `json:"suite_hash"`
	Workloads []Workload `json:"workloads"`
	Trials    []Trial    `json:"trials"`
}

func decode(raw []byte, into any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("expected a single JSON object")
	}
	return nil
}

func Parse(raw []byte) (Suite, error) {
	var s Suite
	if err := decode(raw, &s); err != nil {
		return Suite{}, err
	}
	if len(s.Variants) < 2 || len(s.Cases) < 1 {
		return Suite{}, errors.New("need at least two variants and one case")
	}
	seen := map[string]bool{}
	for _, v := range s.Variants {
		if v.Name == "" || v.Model == "" || v.Strategy == "" || v.Role == "" || len(v.Team) == 0 || seen[v.Name] {
			return Suite{}, fmt.Errorf("incomplete or duplicate variant %q", v.Name)
		}
		for _, member := range v.Team {
			if strings.TrimSpace(member) == "" {
				return Suite{}, errors.New("empty team member")
			}
		}
		seen[v.Name] = true
	}
	seen = map[string]bool{}
	inputs := make(map[[2]string]bool)
	for _, c := range s.Cases {
		k := [2]string{c.Workload, c.Input}
		if inputs[k] {
			return Suite{}, fmt.Errorf("duplicate input for workload %s", c.Workload)
		}
		inputs[k] = true
		if c.ID == "" || seen[c.ID] || c.Workload == "" || c.Input == "" || c.Expected == "" {
			return Suite{}, fmt.Errorf("incomplete or duplicate case %q", c.ID)
		}
		seen[c.ID] = true
	}
	return s, nil
}

type Adapter func(context.Context, Request) (Response, error)

// Run rotates the starting variant so that a cold first trial is not
// always charged to the same candidate. Every failure stays in the denominator.
func Run(ctx context.Context, s Suite, repeat int, timeout time.Duration, call Adapter) (Report, error) {
	if repeat < 1 || repeat > 100 || len(s.Cases)*len(s.Variants)*repeat > 10000 || timeout <= 0 {
		return Report{}, errors.New("use a positive timeout, 1..100 repeats and at most 10000 calls")
	}
	out := Report{SuiteHash: execution.Digest(s)}
	by := map[string]*Workload{}
	for i, c := range s.Cases {
		w := by[c.Workload]
		if w == nil {
			w = &Workload{Name: c.Workload}
			for _, v := range s.Variants {
				w.Scores = append(w.Scores, Score{Variant: v})
			}
			by[c.Workload] = w
		}
		w.Cases++
		for n := range repeat {
			for j := range s.Variants {
				if err := ctx.Err(); err != nil {
					return Report{}, err
				}
				idx := (i + n + j) % len(s.Variants)
				v := s.Variants[idx]
				tr := Trial{Case: c.ID, Variant: v.Name, Repeat: n + 1, InputHash: execution.Sum([]byte(c.Input))}
				score := &w.Scores[idx]
				start := time.Now()
				trial, cancel := context.WithTimeout(ctx, timeout)
				r, err := call(trial, Request{Variant: v, Input: c.Input, Repeat: n + 1})
				if trial.Err() != nil {
					err = trial.Err()
				}
				cancel()
				tr.Millis = time.Since(start).Milliseconds()
				score.Millis += tr.Millis
				score.Trials++
				if r.Cost != nil && (*r.Cost < 0 || *r.Cost > 1e12) {
					err = errors.New("invalid cost")
				}
				if err != nil || r.Answer == nil {
					tr.Error = "adapter failed or returned invalid JSON"
					if errors.Is(err, context.DeadlineExceeded) {
						tr.Error = "timed out"
					}
					score.Errors++
				} else {
					tr.AnswerHash = execution.Sum([]byte(*r.Answer))
					tr.Pass = *r.Answer == c.Expected
					if tr.Pass {
						score.Passed++
					}
					tr.Cost = r.Cost
				}
				if tr.Cost == nil {
					score.Unpriced++
				} else {
					score.Cost += *tr.Cost
				}
				out.Trials = append(out.Trials, tr)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(by)) {
		w := by[name]
		w.selectVariant()
		out.Workloads = append(out.Workloads, *w)
	}
	return out, ctx.Err()
}

// Recommend only within a workload, only on at least two different cases,
// and only a fully passing configuration. Time is reported, not a tie break.
func (w *Workload) selectVariant() {
	if w.Cases < 2 {
		w.Reason = "need at least two cases"
		return
	}
	var best []Score
	for _, s := range w.Scores {
		if s.Errors > 0 {
			w.Reason = "adapter failures, rerun before comparing"
			return
		}
		if s.Passed == s.Trials {
			best = append(best, s)
		}
	}
	if len(best) == 0 {
		w.Reason = "no variant passed all trials"
		return
	}
	if len(best) == 1 {
		w.Preferred = best[0].Variant.Name
		w.Reason = "only fully passing variant"
		return
	}
	for _, s := range best {
		if s.Unpriced != 0 {
			w.Reason = "multiple passing variants with incomplete pricing"
			return
		}
	}
	slices.SortFunc(best, func(a, b Score) int {
		if a.Cost < b.Cost {
			return -1
		}
		if a.Cost > b.Cost {
			return 1
		}
		return 0
	})
	if best[0].Cost == best[1].Cost {
		w.Reason = "equal measured cost among passing variants"
		return
	}
	w.Preferred = best[0].Variant.Name
	w.Reason = "lowest reported cost among fully passing variants"
}
