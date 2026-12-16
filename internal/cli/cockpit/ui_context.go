package cockpit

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
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/lesson"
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

// contextSeat runs the model; tests replace it.
var contextSeat = func(namespace string) lesson.Seat {
	return lesson.ClaudeSeatWithin(namespace, contextModel, contextTimeout)
}

// uiContexter keeps each card's context by its state, and makes one at a time for each.
type uiContexter struct {
	mu   sync.Mutex
	done map[string]board.CardContext
	busy map[string]chan struct{}
}

func (e *uiContexter) context(ctx context.Context, namespace string, d board.CardDetail, lang string) (board.CardContext, error) {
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
			return board.CardContext{}, ctx.Err()
		}
	}

	out, err := contextRun(namespace, board.ContextPrompt(d, lang))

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
func contextRun(namespace, prompt string) (board.CardContext, error) {
	ledger, day := plainLedger(), time.Now().Format("2006-01-02")
	if limit := plainCap(); ledger.Spent(day) >= limit {
		return board.CardContext{}, fmt.Errorf("the day's cap of $%.2f for plain text is reached (Settings)", limit)
	}

	dir, err := os.MkdirTemp("", "zmina-context-")
	if err != nil {
		return board.CardContext{}, err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	raw, err := contextSeat(namespace)(context.Background(), dir, prompt, contextSchema, contextBudget)
	if err != nil {
		return board.CardContext{}, err
	}

	var a lesson.Answer
	if err := json.Unmarshal(raw, &a); err != nil {
		return board.CardContext{}, fmt.Errorf("the model's answer does not read: %w", err)
	}

	_ = ledger.Spend(day, a.Cost)

	if a.IsError || len(a.Plan) == 0 {
		return board.CardContext{}, errors.New("the model gave no answer: " + a.Subtype)
	}

	var out board.CardContext
	if err := json.Unmarshal(a.Plan, &out); err != nil {
		return board.CardContext{}, fmt.Errorf("the model's answer does not read: %w", err)
	}

	return out, nil
}

// uiContextRoute adds a card's context, read from the shared snapshot.
func (a *area) uiContextRoute(mux *http.ServeMux, shared func() []byte) {
	e := &uiContexter{done: map[string]board.CardContext{}, busy: map[string]chan struct{}{}}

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

		cli.WriteJSON(w, out)
	})
}
