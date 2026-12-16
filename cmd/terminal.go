package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"golang.org/x/term"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/terminal"
	"github.com/iamnikolie/zmina/internal/tmux"
)

// terminalServices only exposes roles resolved from this node's crew files, including running copies.
func (a *app) terminalServices() *mesh.TerminalServices {
	return &mesh.TerminalServices{List: a.localTerminals, Open: a.localTerminal, History: a.localTerminalHistory, ChatRead: a.localChatRead, ChatReadSince: a.localChatReadSince, ChatSend: a.localChatSend, ChatSendFiles: a.localChatSendFiles, ChatUpload: a.localChatUpload, ChatFile: a.localChatFile, ChatAction: a.localChatAction, ChatPaths: a.localChatPaths, ChatRoleFile: a.localChatRoleFile, ChatLooked: a.localChatLooked, Status: a.localStatus, TodoAct: a.localTodoAct, AlarmAct: a.localAlarmAct, Items: a.localItems, CrewPut: a.localCrewPut, RoleMove: a.localRoleMove, RoleTake: a.localRoleTake, OrgPut: a.localOrgPut, WorkAct: a.localWorkAct, Space: spaceHome{}, Transcript: a.localTranscript, RoleHop: a.localRoleHop, Twin: a.localTwin, CallsFor: a.callsFor}
}

// answerServices are what this node answers on the live calls a peer keeps for it, while it calls in for its sync (mesh.Node.Answer):
// what zmina node serve answers, for a node that no peer can dial (no address).
func (a *app) answerServices() *mesh.TerminalServices {
	return (&app{App: &cli.App{Out: io.Discard, Err: io.Discard}}).terminalServices()
}

func (a *app) localTerminalHistory(key, role string, lines int) (string, error) {
	if lines < 1 || lines > 10000 {
		return "", errors.New("history lines: 1–10000")
	}
	c, err := a.CrewApp(key)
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

func (a *app) terminalHistory(ctx context.Context, node, key, role string, lines int) (string, error) {
	if node == "" {
		return a.localTerminalHistory(key, role, lines)
	}
	n, err := cli.OpenNode()
	if err != nil {
		return "", err
	}
	if node == n.Name {
		return a.localTerminalHistory(key, role, lines)
	}
	return n.TerminalHistory(ctx, mesh.Exec{}, node, key, role, lines)
}
func (a *app) localTerminals() ([]mesh.TerminalTarget, error) {
	out := []mesh.TerminalTarget{}
	for _, c := range cli.LocalCrews(a.ExtraCrew()) {
		err := a.ForCrew(c.Path).ReadState(func(s *shift.Shift) error {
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
func (a *app) localTerminal(ctx context.Context, key, role string, cols, rows uint16) (mesh.Terminal, error) {
	if cols < 2 || cols > 500 || rows < 2 || rows > 300 {
		return nil, errors.New("invalid terminal size")
	}
	c, err := a.CrewApp(key)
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
func (a *app) terminalList(ctx context.Context, node string) ([]mesh.TerminalTarget, error) {
	if node == "" {
		return a.localTerminals()
	}
	n, err := cli.OpenNode()
	if err != nil {
		return nil, err
	}
	if node == n.Name {
		return a.localTerminals()
	}
	return n.TerminalList(ctx, mesh.Exec{}, node)
}
func (a *app) openTerminal(ctx context.Context, node, crew, role string, cols, rows uint16) (mesh.Terminal, error) {
	if node == "" {
		return a.localTerminal(ctx, crew, role, cols, rows)
	}
	n, err := cli.OpenNode()
	if err != nil {
		return nil, err
	}
	if node == n.Name {
		return a.localTerminal(ctx, crew, role, cols, rows)
	}
	return n.OpenTerminal(ctx, mesh.Exec{}, node, crew, role, cols, rows)
}

// printTerminals prints the role terminals of this node, or of a mesh peer (node), one crew/role · state a line or as JSON:
// zmina attach with no role.
func (a *app) printTerminals(ctx context.Context, node string, asJSON bool) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	targets, err := a.terminalList(ctx, node)
	if err != nil {
		return err
	}
	if asJSON {
		return json.NewEncoder(a.Out).Encode(targets)
	}
	for _, t := range targets {
		fmt.Fprintf(a.Out, "%s/%s · %s\n", t.Crew, t.Role, t.State)
	}
	return nil
}

// meshAttach attaches this terminal to a role's tmux client over the mesh (zmina attach <role> --node): the way to a
// node reached only through a relay, or one that calls in. Detach with Ctrl-B then D.
func (a *app) meshAttach(ctx context.Context, node, crew, role string) error {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return errors.New("attach --node needs a terminal")
	}
	cols, rows, err := term.GetSize(fd)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	tty, err := a.openTerminal(ctx, node, crew, role, uint16(cols), uint16(rows))
	if err != nil {
		return err
	}
	defer func() { _ = tty.Close() }()
	old, err := term.MakeRaw(fd)
	if err != nil {
		return err
	}
	defer func() { _ = term.Restore(fd, old) }()
	sizes := make(chan os.Signal, 1)
	signal.Notify(sizes, syscall.SIGWINCH)
	defer signal.Stop(sizes)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-sizes:
				if x, y, e := term.GetSize(fd); e == nil {
					_ = tty.Resize(uint16(x), uint16(y))
				}
			}
		}
	}()
	go func() { _, _ = io.Copy(tty, os.Stdin) }()
	_, err = io.Copy(a.Out, tty)
	return err
}

// terminalAliases keeps the old names: terminal ls [node] is attach [--node node], terminal attach is attach.
func (a *app) terminalAliases() *cobra.Command {
	c := &cobra.Command{Use: "terminal", Short: "Old name of zmina attach", Hidden: true}
	list := a.aliasCommand("ls", "attach")
	run := list.RunE
	list.RunE = func(cmd *cobra.Command, args []string) error {
		words, err := terminalListWords(cmd.Root().PersistentFlags(), args)
		if err != nil {
			cmd.SilenceErrors = false
			return err
		}
		return run(cmd, words)
	}
	c.AddCommand(list, a.aliasCommand("attach", "attach"))
	return c
}

// terminalListWords turns terminal ls's words into attach's: its one node goes as --node. The words come unparsed, so a
// persistent flag's value (--crew <file>) stays with its flag.
func terminalListWords(flags *pflag.FlagSet, args []string) ([]string, error) {
	words, nodes := []string{}, 0
	for i := 0; i < len(args); i++ {
		w := args[i]
		if strings.HasPrefix(w, "-") {
			words = append(words, w)
			name := strings.TrimLeft(w, "-")
			f := flags.Lookup(name)
			if f == nil && len(name) == 1 {
				f = flags.ShorthandLookup(name)
			}
			if f != nil && f.NoOptDefVal == "" && !strings.Contains(w, "=") && i+1 < len(args) {
				i++
				words = append(words, args[i])
			}
			continue
		}
		nodes++
		words = append(words, "--node="+w)
	}
	if nodes > 1 {
		return nil, fmt.Errorf("accepts at most 1 arg(s), received %d", nodes)
	}
	return words, nil
}
