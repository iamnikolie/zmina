package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/plain"
	"github.com/iamnikolie/zmina/internal/txt"
)

// The dispatcher's rules in the owner's language: the texts its page shows straight from the crew file (each standing
// order's line and why, the notes, the routes' rows) are said by a small model once for each version of the crew file and
// each language, kept in the crew's plain/ (internal/plain Rules), and counted in the plain text's daily spend and cap.
// The page asks for them every 30 seconds; a request that finds none starts the run in the background and answers in
// English at once, and the next look finds it made.

const (
	// dispatchSayVersion is the prompt's version: a change to it that should remake what was made raises it.
	dispatchSayVersion = "1:"
	dispatchSaySchema  = `{"type":"object","properties":{"texts":{"type":"array","items":{"type":"string"}}},"required":["texts"],"additionalProperties":false}`
	// dispatchSayRetry is how long a run that gave no answer (the model down, the plan held) waits before the next try.
	dispatchSayRetry = 10 * time.Minute
	// dispatchArrow splits an order's line into when and do; a translation keeps it.
	dispatchArrow = " → "
)

const dispatchSayHead = "You translate the rules of an AI team's dispatcher for its owner, who reads the language with the code %q. " +
	"Below is a JSON list of short texts: the lines of its standing orders (\"when → do\"), why each was given, the owner's own " +
	"notes to it, and the rows of where work goes. Answer \"texts\": every text said in that language, the same number, in the " +
	"same order, one for one. Everyday words, short, close to the original; add nothing, leave nothing out, explain nothing.\n" +
	"- Keep as written the names the crew file uses: teams, roles, watches, notices and fields (idle-holding, url, subject), " +
	"products, ids, paths, URLs, commands, and anything inside «», quotes, backticks or braces.\n" +
	"- A text that has the arrow keeps it: exactly one \" → \" (a space, the arrow, a space) in the same place, each side said in " +
	"the language.\n" +
	"- A text that is empty stays empty.\n\nThe texts:\n"

// dispatchSayer starts the runs and remembers which are going and which failed lately.
type dispatchSayer struct {
	mu     sync.Mutex
	busy   map[string]bool
	failed map[string]time.Time
	// wg counts the runs going; tests wait on it.
	wg sync.WaitGroup
}

// isEnglish says whether lang is English (en, en-GB, ...): its rules are already in the crew file's words.
func isEnglish(lang string) bool {
	base, _, _ := strings.Cut(lang, "-")

	return strings.EqualFold(base, "en")
}

// dispatchTexts are the texts of a dispatch view that are said in the owner's language, each once, in the page's order.
func dispatchTexts(d *uiDispatch) []string {
	var out []string

	seen := map[string]bool{}
	add := func(s string) {
		if strings.TrimSpace(s) != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}

	for _, r := range d.Routes {
		add(r.What)
	}

	for _, o := range d.Orders {
		add(o.Says)
		add(o.Why)
	}

	for _, n := range d.Notes {
		add(n)
	}

	return out
}

// say gives the view the owner's language when the rules are said already: each text is replaced, the English kept
// beside it. Otherwise it starts the run, once, and leaves the view in English.
func (y *dispatchSayer) say(c *crew.Crew, d *uiDispatch) {
	lang := plainLang(c)
	if isEnglish(lang) {
		return
	}

	texts := dispatchTexts(d)
	if len(texts) == 0 {
		return
	}

	sum := c.Sum()
	if sum == "" {
		sum = plain.Print("texts", texts...)
	}

	print := plain.Print(dispatchSayVersion+lang, sum)
	ps := plainStore(c)

	if r, ok := ps.FreshRules(lang, print); ok {
		if r.OK() {
			d.useSaid(lang, r.Said)
		}

		return
	}

	y.start(ps, crew.ExpandHome(c.Namespace), lang, print, texts)
}

// start runs the model in the background unless the cap is spent, a run for this version is going, or one failed lately.
func (y *dispatchSayer) start(ps *plain.Store, namespace, lang, print string, texts []string) {
	if dayCapReached() {
		return
	}

	key := ps.Dir + "\x00" + print

	y.mu.Lock()
	if y.busy[key] || time.Since(y.failed[key]) < dispatchSayRetry {
		y.mu.Unlock()

		return
	}

	if y.busy == nil {
		y.busy, y.failed = map[string]bool{}, map[string]time.Time{}
	}

	y.busy[key] = true
	y.wg.Add(1)
	y.mu.Unlock()

	go func() {
		defer y.wg.Done()

		r, err := dispatchSayMake(namespace, lang, texts)
		if err == nil {
			r.Print, r.At = print, time.Now().UTC()
			err = ps.PutRules(r)
		}

		y.mu.Lock()
		delete(y.busy, key)

		if err != nil {
			y.failed[key] = time.Now()
		}
		y.mu.Unlock()
	}()
}

// dayCapReached says whether the day's cap of the plain text is spent (0 is always spent: the layer is off).
func dayCapReached() bool {
	return plainLedger().Spent(time.Now().Format("2006-01-02")) >= plainCap()
}

func dispatchSayPrompt(lang string, texts []string) string {
	list, _ := json.Marshal(texts)

	return fmt.Sprintf(dispatchSayHead, lang) + string(list) + "\n"
}

// dispatchSayAsk runs the model once, in an empty directory of its own: it is given everything it reads.
func dispatchSayAsk(namespace, prompt string) ([]string, float64, error) {
	dir, err := os.MkdirTemp("", "zmina-plain-")
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	raw, err := plainSeat(namespace)(context.Background(), dir, prompt, dispatchSaySchema, plainBudget)
	if err != nil {
		return nil, 0, err
	}

	var a lesson.Answer
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, 0, fmt.Errorf("the model's answer does not read: %w", err)
	}

	if a.IsError || len(a.Plan) == 0 {
		return nil, a.Cost, errors.New("the model gave no answer: " + a.Subtype)
	}

	var out struct {
		Texts []string `json:"texts"`
	}

	if err := json.Unmarshal(a.Plan, &out); err != nil {
		return nil, a.Cost, fmt.Errorf("the model's answer does not read: %w", err)
	}

	return out.Texts, a.Cost, nil
}

// dispatchSayProblem is what is wrong with a text said for the owner, "" when it passes: empty, or its arrow lost or
// added, which the page splits the line by.
func dispatchSayProblem(src, got string) string {
	switch {
	case strings.TrimSpace(got) == "":
		return "it is empty"
	case strings.Count(src, dispatchArrow) != strings.Count(got, dispatchArrow):
		return fmt.Sprintf("it has %d of %q, the original %d", strings.Count(got, dispatchArrow), dispatchArrow, strings.Count(src, dispatchArrow))
	}

	return ""
}

// dispatchSayMake says the texts: the model once, and once more told what was wrong. The texts that pass are kept and
// those that do not stay English; when none passes the rules are kept as failed (not tried again until the crew file
// changes). The model's cost is spent in the day's ledger as it is incurred. A run that gives no answer is an error.
func dispatchSayMake(namespace, lang string, texts []string) (plain.Rules, error) {
	ledger, prompt := plainLedger(), dispatchSayPrompt(lang, texts)

	var (
		got      []string
		problems []string
		cost     float64
	)

	for try := 0; try < 2; try++ {
		ask := prompt
		if try > 0 {
			if dayCapReached() {
				break
			}

			ask += "\nYour last answer was refused: " + strings.Join(problems, "; ") + ". Write it again without these.\n"
		}

		out, c, err := dispatchSayAsk(namespace, ask)
		cost += c
		_ = ledger.Spend(time.Now().Format("2006-01-02"), c)

		if err != nil {
			if try == 0 {
				return plain.Rules{}, err
			}

			break
		}

		got, problems = out, nil

		if len(got) != len(texts) {
			problems = []string{fmt.Sprintf("%d texts, not %d", len(got), len(texts))}

			continue
		}

		for i, src := range texts {
			if p := dispatchSayProblem(src, got[i]); p != "" {
				problems = append(problems, fmt.Sprintf("text %d: %s", i+1, p))
			}
		}

		if len(problems) == 0 {
			break
		}
	}

	r := plain.Rules{Lang: lang, Cost: cost, Said: map[string]string{}}

	if len(got) == len(texts) {
		for i, src := range texts {
			if dispatchSayProblem(src, got[i]) == "" {
				r.Said[src] = strings.TrimSpace(got[i])
			}
		}
	}

	if len(r.Said) == 0 {
		r.Said, r.Failed = nil, txt.ClipRunes(cmpOr(strings.Join(problems, "; "), "no text was said"), 300)
	}

	return r, nil
}

// useSaid shows the view in lang: every text the model said replaces its English one, which stays beside it.
func (d *uiDispatch) useSaid(lang string, said map[string]string) {
	pick := func(s string) (shown, english string) {
		if t := said[s]; t != "" && t != s {
			return t, s
		}

		return s, ""
	}

	shown := false

	for i := range d.Routes {
		r := &d.Routes[i]
		if r.What, r.WhatSaid = pick(r.What); r.WhatSaid != "" {
			shown = true
		}
	}

	for i := range d.Orders {
		o := &d.Orders[i]
		if o.Says, o.Said = pick(o.Says); o.Said != "" {
			shown = true
		}

		if o.Why, o.WhySaid = pick(o.Why); o.WhySaid != "" {
			shown = true
		}
	}

	notes, anyNote := make([]string, len(d.Notes)), false

	for i, n := range d.Notes {
		if d.Notes[i], notes[i] = pick(n); notes[i] != "" {
			anyNote = true
		}
	}

	if anyNote {
		d.NotesSaid, shown = notes, true
	}

	if shown {
		d.Lang = lang
	}
}
