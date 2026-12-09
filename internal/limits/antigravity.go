package limits

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// Antigravity (agy) bills two pools apart, each with a 5-hour and a weekly window: its Gemini models, and the third-party
// models it also runs (Claude, GPT). They are two plans here.
const (
	PlanAntigravityGemini Plan = "antigravity-gemini"
	PlanAntigravity3P     Plan = "antigravity-3p"
)

// The bucket ids of `agy usage --json`, by pool and window.
const (
	agyGemini5h   = "gemini-5h"
	agyGeminiWeek = "gemini-weekly"
	agy3P5h       = "3p-5h"
	agy3PWeek     = "3p-weekly"
)

// AntigravityCacheFile is the beat's cache of the last `agy usage --json` reading, in the limits directory.
const AntigravityCacheFile = "antigravity-cache.json"

// agyTimeout is how long `agy usage --json` may take; agyReread how long a cached reading of it is trusted.
const (
	agyTimeout = 10 * time.Second
	agyReread  = 5 * time.Minute
)

// Antigravity is one of agy's two pools as `agy usage --json` last told it.
type Antigravity struct {
	FiveHour *Window `json:"five_hour,omitempty"`
	Week     *Window `json:"week,omitempty"`
	// At is when agy was asked.
	At time.Time `json:"at"`
	// Source is "agy usage".
	Source string `json:"source"`
}

// Judge marks the windows stale or not as of now.
func (a *Antigravity) Judge(now time.Time) {
	a.FiveHour.bound(WindowFiveHour, a.At)
	a.Week.bound(WindowWeek, a.At)

	for _, w := range []*Window{a.FiveHour, a.Week} {
		if w != nil {
			w.judge(a.At, now)
		}
	}
}

// agyUsage is the part of `agy usage --json` read here.
type agyUsage struct {
	Status  string `json:"status"`
	Command struct {
		Data struct {
			Groups []struct {
				Buckets []struct {
					ID        string   `json:"id"`
					Remaining *float64 `json:"remaining_fraction"`
					Reset     string   `json:"reset_time"`
				} `json:"buckets"`
			} `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

// ParseAntigravityUsage reads the output of `agy usage --json` taken at: the Gemini pool and the third-party one, each nil when
// agy named neither of its windows. Used is the share spent, (1 - remaining_fraction) * 100; Resets is reset_time, which agy
// leaves out for a window nothing was spent of.
func ParseAntigravityUsage(raw []byte, at time.Time) (gemini, thirdParty *Antigravity, err error) {
	var u agyUsage
	if err := json.Unmarshal(raw, &u); err != nil {
		return nil, nil, fmt.Errorf("agy usage: %w", err)
	}

	if u.Status != "" && u.Status != "SUCCESS" {
		return nil, nil, fmt.Errorf("agy usage: status %s", u.Status)
	}

	windows := map[string]*Window{}

	for _, g := range u.Command.Data.Groups {
		for _, b := range g.Buckets {
			if b.Remaining == nil {
				continue
			}

			w := &Window{Used: max(0, min(100, (1-*b.Remaining)*100))}
			if t, err := time.Parse(time.RFC3339, b.Reset); err == nil {
				w.Resets = &t
			}

			windows[b.ID] = w
		}
	}

	pool := func(five, week string) *Antigravity {
		if windows[five] == nil && windows[week] == nil {
			return nil
		}

		return &Antigravity{FiveHour: windows[five], Week: windows[week], At: at, Source: "agy usage"}
	}

	gemini, thirdParty = pool(agyGemini5h, agyGeminiWeek), pool(agy3P5h, agy3PWeek)
	if gemini == nil && thirdParty == nil {
		return nil, nil, errors.New("agy usage: no window of either pool")
	}

	return gemini, thirdParty, nil
}

// runAgy runs `<bin> usage --json`; a variable so that tests stand in for agy.
var runAgy = func(ctx context.Context, bin string) ([]byte, error) {
	return exec.CommandContext(ctx, bin, "usage", "--json").Output()
}

// ReadAntigravity asks agy (bin) for both pools as of now, waiting at most agyTimeout. An empty bin asks nothing.
func ReadAntigravity(bin string, now time.Time) (gemini, thirdParty *Antigravity, err error) {
	if bin == "" {
		return nil, nil, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), agyTimeout)
	defer cancel()

	raw, err := runAgy(ctx, bin)
	if err != nil {
		return nil, nil, fmt.Errorf("agy usage: %w", err)
	}

	return ParseAntigravityUsage(raw, now)
}

// agyCache is the cache file: the last reading, and when agy was last asked (a failed ask is not asked again sooner either).
type agyCache struct {
	Asked      time.Time    `json:"asked"`
	Gemini     *Antigravity `json:"gemini,omitempty"`
	ThirdParty *Antigravity `json:"third_party,omitempty"`
}

// ReadAntigravityCached is ReadAntigravity for the beat: agy is asked at most once every agyReread, and in between the reading kept
// in dir (AntigravityCacheFile) stands. An empty bin asks nothing.
func ReadAntigravityCached(dir, bin string, now time.Time) (gemini, thirdParty *Antigravity, err error) {
	return readAntigravity(dir, bin, false, now)
}

// readAntigravity asks agy (bin) unless fresh is false and the reading kept in dir is younger than agyReread, and keeps what it got.
// A failed ask keeps the last reading, which stands until it is stale on its own (Judge), and is not made again sooner either.
func readAntigravity(dir, bin string, fresh bool, now time.Time) (gemini, thirdParty *Antigravity, err error) {
	if bin == "" {
		return nil, nil, nil
	}

	path := filepath.Join(dir, AntigravityCacheFile)

	var c agyCache
	if raw, rerr := os.ReadFile(path); rerr == nil && json.Unmarshal(raw, &c) == nil && !fresh &&
		now.Sub(c.Asked) >= 0 && now.Sub(c.Asked) < agyReread {
		return c.Gemini, c.ThirdParty, nil
	}

	gemini, thirdParty, err = ReadAntigravity(bin, now)
	if err != nil {
		gemini, thirdParty = c.Gemini, c.ThirdParty
	}

	if raw, merr := json.Marshal(agyCache{Asked: now, Gemini: gemini, ThirdParty: thirdParty}); merr == nil {
		_ = fsx.MkdirAll(dir, 0o700)
		_ = fsx.WriteFile(path, raw, 0o600)
	}

	return gemini, thirdParty, err
}

// AddAntigravity puts agy's two pools in the report, judged as of now, and reads the pace again with them. bin is the agy binary,
// empty when the crew has no antigravity role and agy is not to be asked; fresh asks it now (zmina limits), else the reading kept in
// dir stands for agyReread (the beat, routing). The cache is written either way. A failed ask leaves the last reading, and says why.
func (r *Report) AddAntigravity(dir, bin string, fresh bool, now time.Time) error {
	gemini, thirdParty, err := readAntigravity(dir, bin, fresh, now)

	for _, a := range []*Antigravity{gemini, thirdParty} {
		if a != nil {
			a.Judge(now)
		}
	}

	r.AntigravityGemini, r.Antigravity3P = gemini, thirdParty
	r.Pace = r.Paces(now)

	return err
}

// AntigravityPlan is the pool an antigravity seat on model bills: Gemini for a gemini model and for none given (agy's default is
// Gemini), the third-party pool for any other (claude-*, gpt-*).
func AntigravityPlan(model string) Plan {
	m := strings.ToLower(strings.TrimSpace(model))
	if m == "" || strings.HasPrefix(m, "gemini") {
		return PlanAntigravityGemini
	}

	return PlanAntigravity3P
}
