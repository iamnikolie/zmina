package cockpit

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/txt"
)

// uiAskRoute explains the same snapshot as the board. Opening or refreshing
// the panel costs no model turn. Only an explicit question can start one.
func (a *area) uiAskRoute(mux *http.ServeMux, shared func() []byte) {
	turn := make(chan struct{}, 1)
	mux.HandleFunc("POST /api/ask", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var in board.AskIn
		body := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		body.DisallowUnknownFields()
		if body.Decode(&in) != nil || body.Decode(new(any)) != io.EOF || utf8.RuneCountInString(in.Text) > talkLine {
			http.Error(w, "invalid question", http.StatusBadRequest)
			return
		}
		in.Text = strings.TrimSpace(in.Text)
		if len(in.History) > talkHistory {
			in.History = in.History[len(in.History)-talkHistory:]
		}
		for i, line := range in.History {
			if line.Who != "owner" && line.Who != "zmina" {
				http.Error(w, "invalid chat history", http.StatusBadRequest)
				return
			}
			in.History[i].Text = txt.ClipRunes(line.Text, talkLine)
		}
		var s board.Snapshot
		if json.Unmarshal(shared(), &s) != nil || s.Now.IsZero() {
			http.Error(w, "board unavailable", http.StatusServiceUnavailable)
			return
		}
		d := board.Diagnose(s, uiOrgs(), in.Org, in.Card, in.Text)
		if in.Text == "" || len(d.Facts) == 0 {
			cli.WriteJSON(w, d.Answer(nil))
			return
		}
		select {
		case turn <- struct{}{}:
			defer func() { <-turn }()
		default:
			cli.WriteJSON(w, d.Answer(&board.AskAnswer{}))
			return
		}

		var answer board.AskAnswer
		dir, err := os.MkdirTemp("", "zmina-ask-")
		if err == nil {
			defer func() { _ = os.RemoveAll(dir) }()
			ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
			defer cancel()
			prompt := d.Prompt(in, explainLang(d.OwnerLang, r))
			_, err = lesson.Ask(ctx, talkSeat(a.explainNamespace()), dir, prompt, board.AskSchema, talkBudget, &answer)
			if err != nil {
				answer = board.AskAnswer{}
			}
		}
		cli.WriteJSON(w, d.Answer(&answer))
	})
}
