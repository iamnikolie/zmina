package cockpit

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/peercli"
	"github.com/iamnikolie/zmina/internal/shift"
)

// localItems resolves ids against one of this node's crews (and a peer cockpit's item/read), as JSON
// {"items": {id: card}}.
func (a *area) localItems(key, list string) ([]byte, error) {
	ids, err := board.ItemIDs(list)
	if err != nil {
		return nil, &itemsError{http.StatusBadRequest, err}
	}

	c, err := a.crewArea(key)
	if err != nil {
		return nil, &itemsError{http.StatusNotFound, err}
	}

	out := map[string]board.ItemCard{}

	err = c.ReadState(func(s *shift.Shift) error {
		var x *board.ItemIndex

		for _, id := range ids {
			if board.PlainID(id) {
				out[id] = plainCard(s, id)

				continue
			}

			if x == nil {
				x = board.ReadItemIndex(s)
			}

			out[id] = x.Card(id)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return json.Marshal(map[string]any{"items": out})
}

// itemsError carries the HTTP status a local lookup's failure answers with.
type itemsError struct {
	code int
	err  error
}

func (e *itemsError) Error() string { return e.err.Error() }
func (e *itemsError) Unwrap() error { return e.err }

func (a *area) uiItems(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/items", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()

		var (
			data []byte
			err  error
		)

		if node := q.Get("node"); node != "" && !a.isSelf(node) {
			// Bad ids are refused here, before a session to the peer.
			if _, err := board.ItemIDs(q.Get("ids")); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)

				return
			}

			ctx, cancel := context.WithTimeout(r.Context(), peercli.PeerActTimeout)
			defer cancel()

			var me *mesh.Node
			if me, err = localnode.Open(); err == nil {
				data, err = me.ItemRead(ctx, mesh.Exec{}, node, q.Get("crew"), q.Get("ids"))
			}
		} else {
			data, err = a.localItems(q.Get("crew"), q.Get("ids"))
		}

		if err != nil {
			// Bad ids 400, a crew this node does not have 404; a peer that failed or refused 502.
			code := http.StatusBadGateway

			var ie *itemsError
			if errors.As(err, &ie) {
				code = ie.code
			}

			http.Error(w, err.Error(), code)

			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(data)
	})
}

// isSelf is true when node names this node: Chat names a local crew with the node's own name too.
func (a *area) isSelf(node string) bool {
	me, err := localnode.Open()

	return err == nil && me.Name == node
}

// ownCrewKey reads a crew key that names this node's own crew as <this node>/<crew> (Chat names a local crew with the
// node's name too) as the crew's key here.
func ownCrewKey(key string) string {
	node, crew, ok := strings.Cut(key, "/")
	if !ok || node == "" || crew == "" {
		return key
	}

	if me, err := localnode.Open(); err == nil && me.Name == node {
		return crew
	}

	return key
}
