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

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/lesson"
)

// A card's plain explanation: a small model reads the task as it was written for a role and says it again for the owner,
// in five short lines in his language. Written once for each state of the card and kept while the cockpit runs.
const (
	explainModel   = "haiku"
	explainBudget  = 0.05
	explainTimeout = 90 * time.Second
	explainSchema  = `{"type":"object","properties":{"title":{"type":"string"},"gist":{"type":"string"},` +
		`"now":{"type":"string"},"you":{"type":"string"},"needs_you":{"type":"boolean"},"next":{"type":"string"}},` +
		`"required":["title","gist","now","you","needs_you","next"],"additionalProperties":false}`
)

// uiExplained is the card said plainly: a title, what it is about, where it stands, what it needs of the owner and
// what comes next.
type uiExplained struct {
	Title string `json:"title"`
	Gist  string `json:"gist"`
	Now   string `json:"now"`
	You   string `json:"you"`
	// NeedsYou is false when the owner has nothing to do for it (You then says so).
	NeedsYou bool   `json:"needs_you"`
	Next     string `json:"next"`
}

// explainSeat runs the model; tests replace it.
var explainSeat = func(namespace string) lesson.Seat {
	return lesson.ClaudeSeatWithin(namespace, explainModel, explainTimeout)
}

// uiExplainer keeps each card's explanation by the card's state, and makes one at a time for each.
type uiExplainer struct {
	mu   sync.Mutex
	done map[string]uiExplained
	busy map[string]chan struct{}
}

func newUIExplainer() *uiExplainer {
	return &uiExplainer{done: map[string]uiExplained{}, busy: map[string]chan struct{}{}}
}

// explainPrompt is what the model is given: the card as the board has it, and how to say it.
// lang is the language it is written in: a code (ru, en, pt-BR) or a browser's tag.
func explainPrompt(d uiCardDetail, column, role, lang string) string {
	var b strings.Builder

	fmt.Fprintf(&b, "You explain one piece of an AI team's work to its owner, who is busy and does not read the team's "+
		"internal notes. Write every field in the language with the code %q, plain everyday words, short sentences. "+
		"No file paths, commands, task ids or role jargon; terms of another language only when they are names. If "+
		"something is not known, say so briefly.\n\n"+
		"Fields:\n- title: the work in at most 7 words.\n- gist: what it is and why, 1-2 sentences.\n"+
		"- now: where it stands now and who is at it, 1 sentence.\n"+
		"- you: what exactly the owner must do or decide, or that nothing is needed of him.\n"+
		"- needs_you: true when he must do or decide something.\n- next: what happens next, 1 sentence.\n\n"+
		"The work:\n", lang)

	fmt.Fprintf(&b, "Kind: %s\nColumn on the board: %s\nRole holding it: %s\n", d.Kind, column, role)
	fmt.Fprintf(&b, "Title: %s\n", d.Title)

	if d.State != "" {
		fmt.Fprintf(&b, "State: %s\n", d.State)
	}

	if d.On != "" {
		fmt.Fprintf(&b, "Waits on: %s\n", d.On)
	}

	if !d.Updated.IsZero() {
		fmt.Fprintf(&b, "Last change: %s\n", d.Updated.Format(time.RFC3339))
	}

	switch {
	case d.Kind == "work" && d.Asked != "":
		fmt.Fprintf(&b, "It is a work: an outcome the owner receives, done in steps by the team's roles.\n%s\n", d.Asked)
	case d.Asked != "":
		fmt.Fprintf(&b, "What was asked (written for the role):\n%s\n", d.Asked)
	}

	if d.Note != "" && d.Kind == "work" {
		fmt.Fprintf(&b, "What is happening now:\n%s\n", d.Note)
	} else if d.Note != "" {
		fmt.Fprintf(&b, "Latest note:\n%s\n", d.Note)
	}

	if n := d.Needs; n != nil {
		fmt.Fprintf(&b, "Asked of the owner: %s\n", strings.TrimSpace(n.Text+"\n"+n.Note))

		if n.Rec != "" {
			fmt.Fprintf(&b, "The role recommends: %s (%s)\n", n.Rec, n.Reason)
		}

		if len(n.Options) > 0 {
			fmt.Fprintf(&b, "Options: %s\n", strings.Join(n.Options, " | "))
		}
	}

	return b.String()
}

// explain is the card's explanation, made by the model the first time this state of it is asked for.
// fresh drops the kept one first: the owner asked for it again.
func (e *uiExplainer) explain(ctx context.Context, namespace string, d uiCardDetail, column, role, lang string, fresh bool) (uiExplained, error) {
	key := strings.Join([]string{lang, d.Kind, d.ID, d.Title, column, d.State, d.On, d.Updated.String(), d.Note}, "\x00")

	if fresh {
		e.mu.Lock()
		delete(e.done, key)
		e.mu.Unlock()
	}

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
			return uiExplained{}, ctx.Err()
		}
	}

	out, err := e.run(namespace, explainPrompt(d, column, role, lang))

	e.mu.Lock()
	if err == nil {
		e.done[key] = out
	}

	close(e.busy[key])
	delete(e.busy, key)
	e.mu.Unlock()

	return out, err
}

// run asks the model once, in an empty directory of its own: it is given everything it reads.
func (e *uiExplainer) run(namespace, prompt string) (uiExplained, error) {
	dir, err := os.MkdirTemp("", "zmina-explain-")
	if err != nil {
		return uiExplained{}, err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	raw, err := explainSeat(namespace)(context.Background(), dir, prompt, explainSchema, explainBudget)
	if err != nil {
		return uiExplained{}, err
	}

	var a lesson.Answer
	if err := json.Unmarshal(raw, &a); err != nil {
		return uiExplained{}, fmt.Errorf("the model's answer does not read: %w", err)
	}

	if a.IsError || len(a.Plan) == 0 {
		return uiExplained{}, errors.New("the model gave no answer: " + a.Subtype)
	}

	var out uiExplained
	if err := json.Unmarshal(a.Plan, &out); err != nil {
		return uiExplained{}, fmt.Errorf("the model's answer does not read: %w", err)
	}

	return out, nil
}

// explainNamespace is the Claude namespace the explanation runs under: the first crew here that names one, as its roles
// are logged in; "" is the default one.
func (a *app) explainNamespace() string {
	for _, c := range uiCrews(a.extraCrew()) {
		if cf, err := crew.Load(c.Path); err == nil && cf.Namespace != "" {
			return crew.ExpandHome(cf.Namespace)
		}
	}

	return ""
}

// explainLang is the language a card is explained in: the one chosen in the cockpit's settings, else its crew's
// owner_lang, else the first language the browser asks for, else English.
func explainLang(owner string, r *http.Request) string {
	if chosen := readUISettings().Lang; chosen != "" {
		return chosen
	}

	if owner = strings.TrimSpace(owner); owner != "" {
		return owner
	}

	first, _, _ := strings.Cut(r.Header.Get("Accept-Language"), ",")
	if first, _, _ = strings.Cut(first, ";"); strings.TrimSpace(first) != "" && first != "*" {
		return strings.TrimSpace(first)
	}

	return "en"
}

// uiExplainRoute adds a card's explanation, read from the shared snapshot.
func (a *app) uiExplainRoute(mux *http.ServeMux, shared func() []byte) {
	e := newUIExplainer()

	mux.HandleFunc("GET /api/board/explain", func(w http.ResponseWriter, r *http.Request) {
		var s uiSnapshot
		_ = json.Unmarshal(shared(), &s)

		q := r.URL.Query()

		d, ok := cardDetail(s, q.Get("at"), q.Get("id"))
		if !ok {
			http.Error(w, "no such card on the board", http.StatusNotFound)

			return
		}

		out, err := e.explain(r.Context(), a.explainNamespace(), d, q.Get("column"), d.Talk.Role, explainLang(d.Lang, r), q.Get("fresh") == "1")
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)

			return
		}

		writeJSON(w, out)
	})
}
