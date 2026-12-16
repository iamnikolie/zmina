package cockpit

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/hookinput"
	"github.com/spf13/cobra"
)

// uiSeatViewRoute: POST api/seat/view takes what a page shows.
func (a *area) uiSeatViewRoute(mux *http.ServeMux) {
	sc := board.NewScreens(seatDir())

	mux.HandleFunc("POST /api/seat/view", func(w http.ResponseWriter, r *http.Request) {
		var v board.ScreenView
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&v); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)

			return
		}

		if v.Tab == "" {
			http.Error(w, "a page names itself (tab)", http.StatusBadRequest)

			return
		}

		v.Tidy()

		if err := sc.Put(v, time.Now()); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)

			return
		}

		writeJSON(w, map[string]bool{"ok": true})
	})
}

func init() { commands.Add(cli.GroupSetup, build((*area).seatScreenCommand)) }

// seatScreenCommand is the seat's UserPromptSubmit hook: it prints what the owner's page shows, which Claude Code puts
// before his message. It never refuses a message: it exits 0 whatever goes wrong, printing nothing then. Its name is an
// API: a running seat keeps the command it started with.
func (a *area) seatScreenCommand() *cobra.Command {
	return &cobra.Command{
		Use:           "_seat-screen",
		Hidden:        true,
		Args:          cobra.ArbitraryArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			defer a.SwallowPanic()

			var in struct {
				Session string `json:"session_id"`
			}

			_ = json.Unmarshal(hookinput.ReadBounded(cmd.InOrStdin()), &in)

			dir := seatDir()

			raw, err := os.ReadFile(board.ScreenFile(dir))
			if err != nil {
				return nil
			}

			var tabs map[string]board.ScreenEntry
			if json.Unmarshal(raw, &tabs) != nil {
				return nil
			}

			var last board.ScreenSent
			if b, err := os.ReadFile(board.ScreenSentFile(dir)); err == nil {
				_ = json.Unmarshal(b, &last)
			}

			text, sent := board.SeatScreenPrompt(tabs, last, in.Session, time.Now(), time.Local)
			if text == "" {
				return nil
			}

			fmt.Fprint(a.Out, text)

			if b, err := json.Marshal(sent); err == nil {
				_ = os.WriteFile(board.ScreenSentFile(dir), b, 0o600)
			}

			return nil
		},
	}
}

// seatSettings is the seat's --settings: the hook that tells it what the owner's page shows.
func seatSettings() string {
	exe, err := os.Executable()
	if err != nil {
		exe = "zmina"
	}

	set := map[string]any{"hooks": map[string]any{"UserPromptSubmit": []any{map[string]any{"hooks": []any{
		map[string]any{"type": "command", "timeout": 5, "command": cli.ShellWord(exe) + " _seat-screen"},
	}}}}}
	raw, _ := json.Marshal(set)

	return string(raw)
}
