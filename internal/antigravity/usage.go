package antigravity

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/registry"
)

// Tokens are the usage a session/prompt result carries: the turn's own counts, not the session's running total.
// Input leaves the cache reads out and Output holds the thinking: a live turn answered with one word came back with
// outputTokens 862 and thoughtTokens 860, and totalTokens is input + cache reads + output. Cache writes are taken to be
// apart from Input, as the reads are (agy reported none on either Gemini or Claude models).
type Tokens struct {
	Input   int `json:"inputTokens"`
	Output  int `json:"outputTokens"`
	Read    int `json:"cachedReadTokens"`
	Write   int `json:"cachedWriteTokens"`
	Thought int `json:"thoughtTokens"`
	Total   int `json:"totalTokens"`
}

// Usage is one turn's usage as the bridge journals it. Message is the turn's accounting record without its tokens:
// when it ended, the directory it ran in and what started it; UsageSessions fills the tokens in from Tokens.
type Usage struct {
	Session string `json:"session"`
	Turn    string `json:"turn"`
	Role    string `json:"role"`
	Group   string `json:"group"`
	// Model is the id agy ran the turn on (gemini-4-neon-high), thinking level and all.
	Model   string           `json:"model"`
	Tokens  Tokens           `json:"tokens"`
	Message registry.Message `json:"message"`
}

func usageID(session, turn string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(session+"\x00"+turn)))
}

// SaveUsage journals one turn under <dir>/usage/<session hash>/<turn hash>.json. A turn already there is left as it is:
// a turn is written once, and the same answer seen again never counts twice.
func (r Registry) SaveUsage(u Usage) error {
	if u.Session == "" || u.Turn == "" {
		return fmt.Errorf("agy usage has no session or turn")
	}

	t := u.Tokens
	if t.Input < 0 || t.Output < 0 || t.Read < 0 || t.Write < 0 || t.Thought < 0 || t.Total < 0 {
		return fmt.Errorf("agy usage has a negative count: %+v", t)
	}

	dir := filepath.Join(r.Dir, "usage", fmt.Sprintf("%x", sha256.Sum256([]byte(u.Session))))
	if err := fsx.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	path := filepath.Join(dir, usageID(u.Session, u.Turn)+".json")
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}

	u.Message.ID = usageID(u.Session, u.Turn)

	raw, err := json.Marshal(u)
	if err != nil {
		return err
	}

	return fsx.WriteFile(path, raw, 0o600)
}

// UsageSessions reads the journal's turns that ended since a time, oldest first, each Message priced as zmina's
// cost accounting reads a reply: under the model's price id (PriceModel), cache writes of a Gemini model at its write
// rate and of a Claude model as five-minute writes, the Claude API's default.
func (r Registry) UsageSessions(since time.Time) ([]Usage, error) {
	files, err := filepath.Glob(filepath.Join(r.Dir, "usage", "*", "*.json"))
	if err != nil {
		return nil, err
	}

	var out []Usage

	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}

		var u Usage
		if err := json.Unmarshal(raw, &u); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}

		if u.Message.At.Before(since) {
			continue
		}

		m := &u.Message
		m.Model = PriceModel(u.Model)
		m.Input, m.Read, m.Output = u.Tokens.Input, u.Tokens.Read, u.Tokens.Output

		if strings.HasPrefix(m.Model, "claude-") {
			m.Write5m = u.Tokens.Write
		} else {
			m.Write = u.Tokens.Write
		}

		if m.Tokens() > 0 {
			out = append(out, u)
		}
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Message.At.Before(out[j].Message.At) })

	return out, nil
}

// PriceModel is the id an agy model is priced under: its family without the thinking level, which agy joins into one
// id (gemini-4-neon-high is gemini-4-neon, claude-opus-5-5-low is claude-opus-5-5); an orchestrator is priced as the
// model it names (Orchestrator (Carbon) is gemini-pro-orchestrator).
func PriceModel(id string) string {
	switch id {
	case "gemini-pro-orchestrator":
		return "gemini-4-carbon"
	case "gemini-pro-orchestrator-neon":
		return "gemini-4-neon"
	case "gemini-pro-orchestrator-argon":
		return "gemini-4-argon"
	}

	for _, level := range []string{"-low", "-medium", "-high", "-xhigh", "-max", "-none"} {
		if family, ok := strings.CutSuffix(id, level); ok {
			return family
		}
	}

	return id
}
