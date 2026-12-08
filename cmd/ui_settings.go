package cmd

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sync"

	"github.com/iamnikolie/zmina/internal/crew"
)

// uiSettings are the owner's choices for the cockpit, kept across its restarts. Lang is the language work is explained
// to him in (a code such as ru or en); empty: each crew's owner_lang, else the browser's.
type uiSettings struct {
	Lang string `json:"lang"`
}

var (
	uiSettingsMu   sync.Mutex
	uiLangRe       = regexp.MustCompile(`^[a-z]{2,3}(-[A-Za-z0-9]{2,8})?$`)
	errUILangShape = errors.New("lang: a language code such as ru or en, or empty for automatic")
)

// uiSettingsPath is where they are kept; a variable so tests can move it.
var uiSettingsPath = func() string { return crew.ExpandHome("~/.zmina/ui-settings.json") }

// readUISettings is the settings as saved; none saved reads as the defaults.
func readUISettings() uiSettings {
	uiSettingsMu.Lock()
	defer uiSettingsMu.Unlock()

	var s uiSettings

	if b, err := os.ReadFile(uiSettingsPath()); err == nil {
		_ = json.Unmarshal(b, &s)
	}

	return s
}

// writeUISettings saves them whole, through a file beside so a crash leaves the old ones.
func writeUISettings(s uiSettings) error {
	if s.Lang != "" && !uiLangRe.MatchString(s.Lang) {
		return errUILangShape
	}

	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}

	uiSettingsMu.Lock()
	defer uiSettingsMu.Unlock()

	path := uiSettingsPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}

	return os.Rename(tmp, path)
}

// uiSettingsRoutes reads and saves the settings.
func uiSettingsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/settings", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, readUISettings()) })
	mux.HandleFunc("POST /api/settings", func(w http.ResponseWriter, r *http.Request) {
		var in uiSettings
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)

			return
		}

		if err := writeUISettings(in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)

			return
		}

		writeJSON(w, readUISettings())
	})
}
