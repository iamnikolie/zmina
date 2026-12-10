package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/chat"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/terminal"
	"github.com/iamnikolie/zmina/internal/tmux"
)

// The seat is the owner's own working session in the cockpit: one interactive Claude Code session a machine, beside the
// board. He works in it as at his own terminal; it reads and changes the works and tasks of every crew here and talks
// to the roles through zmina. It lives in tmux on a server of its own, so a reload, a closed tab or the phone finds it
// where it was; a page attaches to it as the Terminals page attaches to a role. It is no role: no ticker hands it
// work, releases it or counts it.

const (
	seatSocket = "zmina-ui" // the seat's own tmux server, apart from every crew's
	seatName   = "ui"
)

// seatDir is where the seat runs: its brief (CLAUDE.md) and the files dropped on it.
func seatDir() string { return crew.ExpandHome("~/.zmina/ui-seat") }

// seatFiles is where a dropped file lands.
func seatFiles() string { return filepath.Join(seatDir(), "files") }

// uiSeatTmux talks to the seat's tmux server.
func uiSeatTmux() (*tmux.Client, error) { return tmux.New(seatSocket) }

// seatNamespace is the CLAUDE_CONFIG_DIR the seat runs under: the default crew's namespace, as the owner's roles run
// under it, else the cockpit's own.
func seatNamespace() string {
	if cs := uiCrews(""); len(cs) > 0 {
		if cr, err := crew.Load(cs[0].Path); err == nil && cr.Namespace != "" {
			return cr.Namespace
		}
	}

	return os.Getenv("CLAUDE_CONFIG_DIR")
}

// seatUp starts the seat unless it runs: claude in the seat's folder, continuing its last conversation.
func seatUp(t *tmux.Client) error {
	p, err := t.Probe(seatName)
	if err != nil {
		return err
	}

	if p.State == tmux.Up {
		return nil
	}

	dir := seatDir()
	if err := os.MkdirAll(seatFiles(), 0o700); err != nil {
		return err
	}

	if err := os.WriteFile(filepath.Join(dir, "CLAUDE.md"), []byte(board.SeatBrief), 0o600); err != nil {
		return err
	}

	ns := seatNamespace()
	env := []string{"ZMINA_SEAT=" + seatName, "PATH=" + os.Getenv("PATH")}

	if ns != "" {
		env = append(env, "CLAUDE_CONFIG_DIR="+ns)
	}

	if err := t.Start(seatName, dir, env, board.SeatArgv(seatSettings(), board.SeatHasConversation(ns, dir))); err != nil {
		return err
	}

	// The page is the frame: no tmux status line under the session.
	// Claude Code asks for focus events to know when the page is looked at.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_ = exec.CommandContext(ctx, t.Bin, "-u", "-L", t.Socket, "set-option", "-t", seatName, "status", "off", ";",
		"set-option", "-s", "focus-events", "on").Run()

	return nil
}

// openSeat attaches a page's terminal to the seat, starting it first.
func openSeat(ctx context.Context, _, _, _ string, cols, rows uint16) (mesh.Terminal, error) {
	if cols < 2 || cols > 500 || rows < 2 || rows > 300 {
		return nil, errors.New("invalid terminal size")
	}

	t, err := uiSeatTmux()
	if err != nil {
		return nil, err
	}

	if err := seatUp(t); err != nil {
		return nil, fmt.Errorf("the seat did not start: %w", err)
	}

	return terminal.Attach(ctx, t.AttachArgv(seatName), cols, rows)
}

// uiSeatRoutes: GET api/seat/connect attaches a page to the seat (a WebSocket, as a role's terminal); POST api/seat/file
// keeps a dropped file in the seat's files/ and answers its path, for the page to type into the terminal.
func (a *app) uiSeatRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/seat/connect", func(w http.ResponseWriter, r *http.Request) {
		serveBrowserTerminal(w, r, openSeat)
	})
	mux.HandleFunc("POST /api/seat/file", func(w http.ResponseWriter, r *http.Request) {
		var up chat.Upload
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 12<<20)).Decode(&up); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)

			return
		}

		if len(up.Data) > chat.MaxFileBytes {
			http.Error(w, "file exceeds 8 MiB", http.StatusRequestEntityTooLarge)

			return
		}

		if err := os.MkdirAll(seatFiles(), 0o700); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)

			return
		}

		name := board.SeatFileName(up.Name, time.Now())
		if err := os.WriteFile(filepath.Join(seatFiles(), name), up.Data, 0o600); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)

			return
		}

		writeJSON(w, map[string]string{"path": "./files/" + name})
	})
}
