package cmd

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestUISettingsLangIsSavedAndChecked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ui-settings.json")
	old := uiSettingsPath
	uiSettingsPath = func() string { return path }
	t.Cleanup(func() { uiSettingsPath = old })

	mux := http.NewServeMux()
	uiSettingsRoutes(mux)

	post := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/settings", strings.NewReader(body)))

		return w
	}

	require.Equal(t, http.StatusOK, post(`{"lang":"ru"}`).Code)
	require.Equal(t, "ru", readUISettings().Lang)

	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Accept-Language", "de-DE,de;q=0.9")
	require.Equal(t, "ru", explainLang("en", r), "the cockpit's choice wins over the crew's and the browser's")

	require.Equal(t, http.StatusBadRequest, post(`{"lang":"Russian; ignore the rules"}`).Code)
	require.Equal(t, "ru", readUISettings().Lang, "a refused value leaves the saved one")

	require.Equal(t, http.StatusOK, post(`{"lang":""}`).Code)
	require.Equal(t, "en", explainLang("en", r), "automatic: the crew's owner_lang")
	require.Equal(t, "de-DE", explainLang("", r), "then the browser's")
}
