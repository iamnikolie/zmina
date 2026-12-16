package cockpit

import (
	"context"
	"errors"
	"fmt"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/terminal"
	"github.com/iamnikolie/zmina/internal/tmux"
)

// services are what this machine's page serves to the mesh: its terminals, chat, status, to-do and alarms, items and
// transcripts, of roles resolved from this node's crew files, including running copies. The mesh adds its own (cmd).
func (a *area) services() *mesh.TerminalServices {
	return &mesh.TerminalServices{List: a.localTerminals, Open: a.localTerminal, History: a.localTerminalHistory,
		ChatRead: a.localChatRead, ChatReadSince: a.localChatReadSince, ChatSend: a.localChatSend,
		ChatSendFiles: a.localChatSendFiles, ChatUpload: a.localChatUpload, ChatFile: a.localChatFile,
		ChatAction: a.localChatAction, ChatPaths: a.localChatPaths, ChatRoleFile: a.localChatRoleFile,
		ChatLooked: a.localChatLooked, Status: a.localStatus, TodoAct: a.localTodoAct, AlarmAct: a.localAlarmAct,
		Items: a.localItems, WorkAct: a.LocalWorkAct, Transcript: a.localTranscript}
}

func (a *area) localTerminalHistory(key, role string, lines int) (string, error) {
	if lines < 1 || lines > 10000 {
		return "", errors.New("history lines: 1–10000")
	}
	c, err := a.crewArea(key)
	if err != nil {
		return "", err
	}
	var text string
	err = c.ReadState(func(s *shift.Shift) error {
		r, err := s.Role(role)
		if err != nil {
			return err
		}
		if r.Runtime != "codex" {
			if session := s.Reg.LiveByName(r.Session); session != nil {
				transcript, err := (&registry.Registry{Namespace: s.Crew.Namespace}).History(session.SessionID, lines)
				if err != nil {
					return err
				}
				if transcript != "" {
					text = "Recent conversation (saved messages)\n\n" + transcript
					return nil
				}
			}
		}
		t, err := s.Tmux.(*cli.LazyTmux).Client()
		if err != nil {
			return err
		}
		text, err = t.Capture(role, lines)
		return err
	})
	// Shown in the browser, here or on another node: any session tag on the screen or in the conversation masked.
	return mesh.HistoryText(shift.MaskTags(text)), err
}

func (a *area) localTerminals() ([]mesh.TerminalTarget, error) {
	out := []mesh.TerminalTarget{}
	for _, c := range cli.LocalCrews(a.ExtraCrew()) {
		err := a.forCrew(c.Path).ReadState(func(s *shift.Shift) error {
			for _, v := range s.Views() {
				out = append(out, mesh.TerminalTarget{Crew: c.Key, Role: v.Role, State: string(v.State), Runtime: v.Runtime})
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("%s: %w", c.Key, err)
		}
	}
	return out, nil
}
func (a *area) localTerminal(ctx context.Context, key, role string, cols, rows uint16) (mesh.Terminal, error) {
	if cols < 2 || cols > 500 || rows < 2 || rows > 300 {
		return nil, errors.New("invalid terminal size")
	}
	c, err := a.crewArea(key)
	if err != nil {
		return nil, err
	}
	var argv []string
	err = c.ReadState(func(s *shift.Shift) error {
		if _, err := s.Role(role); err != nil {
			return err
		}
		t, err := s.Tmux.(*cli.LazyTmux).Client()
		if err != nil {
			return err
		}
		p, err := t.Probe(role)
		if err != nil {
			return err
		}
		if p.State != tmux.Up {
			return fmt.Errorf("%s is not running; start the role before attaching", role)
		}
		argv = t.AttachArgv(role)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return terminal.Attach(ctx, argv, cols, rows)
}
