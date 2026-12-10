package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/txt"
)

// More context: when the owner cannot answer a card from its plain line, he asks for more and a small model says, in
// his language, what it is about, why he is asked now, what each answer leads to and what it would do. Made once for
// each state of the card, kept while the cockpit runs, and counted in the plain text's daily spend.

const (
	contextModel   = "haiku"
	contextBudget  = 0.05
	contextTimeout = 90 * time.Second
	contextSchema  = `{"type":"object","properties":{"what":{"type":"string"},"why":{"type":"string"},` +
		`"answers":{"type":"array","items":{"type":"string"}},"advice":{"type":"string"}},` +
		`"required":["what","why","answers","advice"],"additionalProperties":false}`
)

// uiContext is a card said at more length for the owner.
type uiContext struct {
	What    string   `json:"what"`
	Why     string   `json:"why"`
	Answers []string `json:"answers"`
	Advice  string   `json:"advice"`
}

// contextSeat runs the model; tests replace it.
var contextSeat = func(namespace string) lesson.Seat {
	return lesson.ClaudeSeatWithin(namespace, contextModel, contextTimeout)
}

// contextPrompt is what the model is given: the card as the board has it, and how to say it.
func contextPrompt(d board.CardDetail, lang string) string {
	var b strings.Builder

	fmt.Fprintf(&b, "You help the owner of an AI team answer one thing that waits on him. He is busy, does not read the "+
		"team's internal notes, and the short line he was shown was not enough. Write every field in the language with "+
		"the code %q: everyday words, short sentences, concrete. No task, work or ask ids, commit hashes, file paths, "+
		"commands or role jargon; explain any term he may not know in a few words. Do not invent what the text does not "+
		"say: when something is not known, say so.\n\nFields:\n"+
		"- what: what this is about, 1-3 sentences, with the background he needs.\n"+
		"- why: why he is asked now and what stands until he answers, 1-2 sentences.\n"+
		"- answers: for each answer he can give (the options below, else yes and no), one line: the answer, a dash, what "+
		"follows from it.\n"+
		"- advice: what you would answer and why, one sentence; empty when the text gives no ground for one.\n\n"+
		"The card:\n", lang)
	fmt.Fprintf(&b, "Kind: %s\nTitle: %s\n", d.Kind, d.Title)

	if d.Project != "" {
		fmt.Fprintf(&b, "Project: %s\n", d.Project)
	}

	if d.State != "" {
		fmt.Fprintf(&b, "State: %s\n", d.State)
	}

	if d.On != "" {
		fmt.Fprintf(&b, "Waits on: %s\n", d.On)
	}

	if d.Asked != "" {
		fmt.Fprintf(&b, "As written for the team:\n%s\n", txt.ClipRunes(d.Asked, 6000))
	}

	if d.Note != "" {
		fmt.Fprintf(&b, "Latest note:\n%s\n", txt.ClipRunes(d.Note, 2000))
	}

	if n := d.Needs; n != nil {
		fmt.Fprintf(&b, "Asked of the owner: %s\n", txt.ClipRunes(strings.TrimSpace(n.Title+"\n"+n.Text+"\n"+n.Note), 4000))

		if n.Rec != "" {
			fmt.Fprintf(&b, "The team recommends: %s (%s)\n", n.Rec, n.Reason)
		}

		if len(n.Options) > 0 {
			fmt.Fprintf(&b, "Options: %s\n", strings.Join(n.Options, " | "))
		}
	}

	return b.String()
}

// uiContexter keeps each card's context by its state, and makes one at a time for each.
type uiContexter struct {
	mu   sync.Mutex
	done map[string]uiContext
	busy map[string]chan struct{}
}

func (e *uiContexter) context(ctx context.Context, namespace string, d board.CardDetail, lang string) (uiContext, error) {
	need := ""
	if d.Needs != nil {
		need = d.Needs.ID + d.Needs.Text + d.Needs.Note
	}

	key := strings.Join([]string{lang, d.Kind, d.ID, d.Title, d.State, d.On, d.Note, d.Asked, need}, "\x00")

	for {
		e.mu.Lock()
		if out, ok := e.done[key]; ok {
			e.mu.Unlock()

			return out, nil
		}

		wait, running := e.busy[key]
		if !running {
			e.busy[key] = make(chan struct{})
			e.mu.Unlock()

			break
		}
		e.mu.Unlock()

		select {
		case <-wait:
		case <-ctx.Done():
			return uiContext{}, ctx.Err()
		}
	}

	out, err := contextRun(namespace, contextPrompt(d, lang))

	e.mu.Lock()
	if err == nil {
		e.done[key] = out
	}

	close(e.busy[key])
	delete(e.busy, key)
	e.mu.Unlock()

	return out, err
}

// contextRun asks the model once, in an empty directory of its own, within the day's cap of the plain text.
func contextRun(namespace, prompt string) (uiContext, error) {
	ledger, day := plainLedger(), time.Now().Format("2006-01-02")
	if limit := plainCap(); ledger.Spent(day) >= limit {
		return uiContext{}, fmt.Errorf("the day's cap of $%.2f for plain text is reached (Settings)", limit)
	}

	dir, err := os.MkdirTemp("", "zmina-context-")
	if err != nil {
		return uiContext{}, err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	raw, err := contextSeat(namespace)(context.Background(), dir, prompt, contextSchema, contextBudget)
	if err != nil {
		return uiContext{}, err
	}

	var a lesson.Answer
	if err := json.Unmarshal(raw, &a); err != nil {
		return uiContext{}, fmt.Errorf("the model's answer does not read: %w", err)
	}

	_ = ledger.Spend(day, a.Cost)

	if a.IsError || len(a.Plan) == 0 {
		return uiContext{}, errors.New("the model gave no answer: " + a.Subtype)
	}

	var out uiContext
	if err := json.Unmarshal(a.Plan, &out); err != nil {
		return uiContext{}, fmt.Errorf("the model's answer does not read: %w", err)
	}

	return out, nil
}

// uiContextRoute adds a card's context, read from the shared snapshot.
func (a *app) uiContextRoute(mux *http.ServeMux, shared func() []byte) {
	e := &uiContexter{done: map[string]uiContext{}, busy: map[string]chan struct{}{}}

	mux.HandleFunc("GET /api/board/context", func(w http.ResponseWriter, r *http.Request) {
		var s board.Snapshot
		_ = json.Unmarshal(shared(), &s)

		q := r.URL.Query()

		d, ok := board.CardDetailOf(s, q.Get("at"), q.Get("id"))
		if !ok {
			http.Error(w, "no such card on the board", http.StatusNotFound)

			return
		}

		out, err := e.context(r.Context(), a.explainNamespace(), d, explainLang(d.Lang, r))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)

			return
		}

		writeJSON(w, out)
	})
}
