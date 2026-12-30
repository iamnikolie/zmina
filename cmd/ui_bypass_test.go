package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/cockpit"
)

// The settings page shows and switches the mode of a crew of this machine, as zmina bypass does.
func TestTheCockpitSwitchesBypass(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	h := cockpit.Handler(&cli.App{CrewFile: file}, "127.0.0.1:4646", true, "", "", nil)

	call := func(method, body string) (int, string) {
		r := httptest.NewRequest(method, "http://127.0.0.1:4646/api/bypass", strings.NewReader(body))
		r.Header.Set("X-Zmina", "1")

		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)

		return w.Code, w.Body.String()
	}

	type row struct {
		Key, Machine, By, Error string
		Roles                   []struct{ Role, Mode string }
	}

	code, body := call(http.MethodGet, "")
	require.Equal(t, http.StatusOK, code, body)

	var rows []row
	require.NoError(t, json.Unmarshal([]byte(body), &rows))
	require.Len(t, rows, 1)
	assert.Empty(t, rows[0].Error)
	assert.Empty(t, rows[0].Machine)

	key := rows[0].Key
	code, body = call(http.MethodPost, `{"crew":"`+key+`","to":"off"}`)
	require.Equal(t, http.StatusOK, code, body)

	var got row
	require.NoError(t, json.Unmarshal([]byte(body), &got))
	assert.Equal(t, "off", got.Machine)
	assert.Equal(t, "ui", got.By)

	for _, r := range got.Roles {
		assert.Equal(t, "off", r.Mode, r.Role)
	}

	code, _ = call(http.MethodPost, `{"crew":"`+key+`","to":"maybe"}`)
	assert.Equal(t, http.StatusBadRequest, code)
	code, _ = call(http.MethodPost, `{"crew":"nobody","to":"on"}`)
	assert.Equal(t, http.StatusNotFound, code)

	out, _, err := zm(t, file, "bypass")
	require.NoError(t, err)
	assert.Contains(t, out, "this machine: off (ui")

	code, _ = call(http.MethodPost, `{"crew":"`+key+`","to":"clear"}`)
	assert.Equal(t, http.StatusOK, code)
}
