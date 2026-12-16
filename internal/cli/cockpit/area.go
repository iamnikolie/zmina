// Package cockpit is the area of zmina ui, the owner's page: its server and sign-in, the board, seats, terminals and
// chat, the dispatcher's plain words, connect, and the login beat.
package cockpit

import (
	"net/http"
	"time"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/roleterm"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/spf13/cobra"
)

// area is the run as this area's commands see it, with what zmina ui keeps while it serves.
type area struct {
	*cli.App
	// cockpitPeers reads the mesh's other nodes for zmina ui (nil: the mesh's own; tests set a fake).
	cockpitPeers *board.PeerCache
	// uiLogins hands out one-time login codes for zmina ui (nil: none).
	uiLogins *uiLogins
	// uiSignin sends one-time sign-in codes through the owner's notifier for zmina ui (nil: none).
	uiSignin *uiSignin
	// uiSessions keeps the browsers signed in to zmina ui (nil: the file under ~/.zmina; tests set their own).
	uiSessions *uiSessions
	// uiDev is the folder zmina ui --dev serves the page's files from ("": the ones built in).
	uiDev string
	// uiVite is the Vite dev server zmina ui --vite takes the board page from ("": the page built in).
	uiVite string
}

// commands are the area's commands and its work for the beat, each added by its own file.
var commands cli.Registry

// Area is what the area adds to the run, for cmd to compose.
func Area() *cli.Registry { return &commands }

// build is a constructor over the area as one over the run: the same run, wrapped.
func build(f func(*area) *cobra.Command) func(*cli.App) *cobra.Command {
	return func(a *cli.App) *cobra.Command { return f(&area{App: a}) }
}

// beat is work for the beat over the area as over the run.
func beat(f func(*area, time.Time)) func(*cli.App, time.Time) {
	return func(a *cli.App, now time.Time) { f(&area{App: a}, now) }
}

func init() {
	commands.AddBeat("login", beat((*area).loginBeat))
	commands.AddBeat("plain", beat((*area).plainBeat))
	commands.AddServices(func(a *cli.App, svc *mesh.TerminalServices) { (&area{App: a}).addServices(svc) })
}

// Services are what this machine's page serves to the mesh for the owner's page on another node: terminals, chat, status,
// to-do and alarms, items and transcripts (the mesh adds its own).
func Services(run *cli.App) *mesh.TerminalServices {
	svc := &mesh.TerminalServices{}
	(&area{App: run}).addServices(svc)

	return svc
}

func (a *area) addServices(svc *mesh.TerminalServices) {
	roleterm.For(a.App).Bind(svc)
	svc.ChatRead, svc.ChatReadSince, svc.ChatSend = a.localChatRead, a.localChatReadSince, a.localChatSend
	svc.ChatSendFiles, svc.ChatUpload, svc.ChatFile = a.localChatSendFiles, a.localChatUpload, a.localChatFile
	svc.ChatAction, svc.ChatPaths, svc.ChatRoleFile = a.localChatAction, a.localChatPaths, a.localChatRoleFile
	svc.ChatLooked, svc.Status, svc.TodoAct, svc.AlarmAct = a.localChatLooked, a.localStatus, a.localTodoAct, a.localAlarmAct
	svc.Items, svc.WorkAct, svc.Transcript = a.localItems, a.localWorkAct, a.localTranscript
}

// forCrew is the area over the crew at path, as the run's Aimed.
func (a *area) forCrew(path string) *area { return &area{App: a.Aimed(path)} }

// crewArea resolves a page call's crew key to one of the crews found (cli.App.CrewRun).
func (a *area) crewArea(key string) (*area, error) {
	run, err := a.CrewRun(key)
	if err != nil {
		return nil, err
	}

	return &area{App: run}, nil
}

// Handler is zmina ui's page over run, as it serves at bound (loopback: only this machine may call; token: the one a
// browser signs in with), its signed-in browsers kept in the file sessions, the mesh's other nodes read through peers
// (nil: the mesh's own).
func Handler(run *cli.App, bound string, loopback bool, token, sessions string, peers *board.PeerCache) http.Handler {
	a := &area{App: run, uiSessions: newUISessions(sessions, time.Now), cockpitPeers: peers}

	return a.uiHandler(bound, loopback, token)
}

// Snapshot is what the page shows of the crews this machine finds, as its board reads it now.
func Snapshot(run *cli.App) board.Snapshot { return (&area{App: run}).uiSnapshot() }

// WorkPage is the page of work id in the crew key, with what far nodes told of it.
func WorkPage(run *cli.App, key, id string, far []board.WorkItem) (board.WorkPage, error) {
	return (&area{App: run}).workPage(key, id, far)
}
