package cockpit

import (
	"encoding/json"
	"io"
	"net/http"
	"sync"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cli/ops/bypassing"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/localnode"
)

// uiBypass is one crew of this machine on the settings page: what holds in it, or why that does not read.
type uiBypass struct {
	bypassing.View

	Key   string `json:"key"`
	Error string `json:"error,omitempty"`
}

// uiBypassRoutes shows and switches the permission mode of this machine's crews: GET api/bypass is one row a crew, POST api/bypass {crew,
// to: on|off|clear, now} does what zmina bypass does and answers with the crew's row. The page is the owner's, as for its other actions.
func (a *area) uiBypassRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/bypass", func(w http.ResponseWriter, _ *http.Request) {
		rows := []uiBypass{}
		for _, c := range localnode.LocalCrews(a.ExtraCrew()) {
			rows = append(rows, a.readBypass(c.Key))
		}

		writeJSON(w, rows)
	})
	// One switch at a time: a second press while roles start again would only wait for their locks.
	var one sync.Mutex

	mux.HandleFunc("POST /api/bypass", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Crew, To string
			Now      bool
		}

		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)

			return
		}

		want, ok := map[string]string{"on": crew.BypassOn, "off": crew.BypassOff, "clear": ""}[in.To]
		if !ok {
			http.Error(w, "to: on, off or clear", http.StatusBadRequest)

			return
		}

		if _, _, ok := PeerCrew(in.Crew); ok {
			http.Error(w, board.NotHereYet, http.StatusNotImplemented)

			return
		}

		key := ownCrewKey(in.Crew)

		c, err := a.crewArea(key)
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)

			return
		}

		c.Out = io.Discard

		one.Lock()
		defer one.Unlock()

		if err := bypassing.Switch(c.App, want, "ui", in.Now); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)

			return
		}

		writeJSON(w, a.readBypass(key))
	})
}

func (a *area) readBypass(key string) uiBypass {
	row := uiBypass{Key: key}

	c, err := a.crewArea(key)
	if err == nil {
		row.View, err = bypassing.Read(c.App, io.Discard)
	}

	if err != nil {
		row.Error = err.Error()
	}

	return row
}
