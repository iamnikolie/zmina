package cockpit

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
)

// uiSettings are the owner's choices for the cockpit, kept across its restarts. Lang is the language work is said to him
// in (a code such as ru or en); empty: each crew's owner_lang, else the browser's. PlainCap is what the plain text of the
// records (zmina plain) may cost a day on this machine, in dollars; absent: the default, 0: none is made.
type uiSettings struct {
	Lang     string   `json:"lang"`
	PlainCap *float64 `json:"plain_cap,omitempty"`
}

var (
	uiSettingsMu   sync.Mutex
	uiLangRe       = regexp.MustCompile(`^[a-z]{2,3}(-[A-Za-z0-9]{2,8})?$`)
	errUILangShape = errors.New("lang: a language code such as ru or en, or empty for automatic")
	errUICapShape  = errors.New("plain_cap: dollars a day, from 0 to 50")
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

	if s.PlainCap != nil && (*s.PlainCap < 0 || *s.PlainCap > 50) {
		return errUICapShape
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

// uiSettingsView is the settings as the page reads them: as saved, with the plain text's default cap and what it cost today.
type uiSettingsView struct {
	uiSettings

	PlainCapDefault float64 `json:"plain_cap_default"`
	PlainSpent      float64 `json:"plain_spent"`
}

func settingsView() uiSettingsView {
	return uiSettingsView{uiSettings: readUISettings(), PlainCapDefault: plainCapDefault,
		PlainSpent: plainLedger().Spent(time.Now().Format("2006-01-02"))}
}

// uiSettingsRoutes reads and saves the settings.
func uiSettingsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/settings", func(w http.ResponseWriter, _ *http.Request) { cli.WriteJSON(w, settingsView()) })
	mux.HandleFunc("POST /api/settings", func(w http.ResponseWriter, r *http.Request) {
		// A field the request leaves out keeps its value.
		in := readUISettings()
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)

			return
		}

		if err := writeUISettings(in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)

			return
		}

		cli.WriteJSON(w, settingsView())
	})
}
