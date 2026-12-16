package cockpit

import (
	"encoding/json"
	"net/http"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cli"
)

// uiBoardJSON turns the cockpit snapshot's JSON into the board's; a snapshot that does not read gives an empty board.
func uiBoardJSON(raw []byte) []byte {
	var s board.Snapshot
	_ = json.Unmarshal(raw, &s)

	b := board.BoardOf(s, uiOrgs())
	board.WithFaces(&b)

	out, _ := json.Marshal(b)

	return out
}

// uiBoardRoutes adds the board's stream, cut from the shared snapshot, and a card's details.
func (a *area) uiBoardRoutes(mux *http.ServeMux, shared func() []byte) {
	mux.HandleFunc("GET /api/board/stream", func(w http.ResponseWriter, r *http.Request) {
		a.uiStream(w, r, func() []byte { return uiBoardJSON(shared()) })
	})
	mux.HandleFunc("GET /api/board/card", func(w http.ResponseWriter, r *http.Request) {
		var s board.Snapshot
		_ = json.Unmarshal(shared(), &s)

		d, ok := board.CardDetailOf(s, r.URL.Query().Get("at"), r.URL.Query().Get("id"))
		if !ok {
			http.Error(w, "no such card on the board", http.StatusNotFound)

			return
		}

		cli.WriteJSON(w, d)
	})
}
