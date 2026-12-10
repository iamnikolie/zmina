package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/alarm"
	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/plain"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/ui"
	"github.com/iamnikolie/zmina/internal/usage"
)

const (
	// uiPoll is how often the page's stream looks at the shift; a snapshot goes out only when it changed.
	uiPoll = 2 * time.Second
	// uiPing keeps an idle stream open through proxies and tells the page it is still connected.
	uiPing = 15 * time.Second
	// uiCookie carries a session's id once a browser signed in; never the token.
	uiCookie = "zmina_ui"
	// uiTokenMin is the shortest token an owner may give: a guessable secret is no use behind a login.
	uiTokenMin = 16
)

func (a *app) uiCommand() *cobra.Command {
	var (
		addr, token string
		codeCommand string
		noOpen      bool
		allowHosts  []string
	)

	c := &cobra.Command{
		Use:   "ui",
		Short: "Serve a live status page of every crew under ~/.zmina on 127.0.0.1 and open it in the browser",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if token == "" {
				token = os.Getenv("ZMINA_UI_TOKEN")
			}
			if token != "" && utf8.RuneCountInString(token) < uiTokenMin {
				return fmt.Errorf("the token is %d characters: use at least %d (for example $(openssl rand -hex 24) in "+
					"$ZMINA_UI_TOKEN); with none given zmina ui makes a long one for the run", utf8.RuneCountInString(token), uiTokenMin)
			}
			if len(allowHosts) > 0 && token == "" {
				return errors.New("--allow-host needs --token (or $ZMINA_UI_TOKEN)")
			}
			if codeCommand == "" {
				codeCommand = os.Getenv("ZMINA_UI_CODE_COMMAND")
			}
			if codeCommand != "" && token == "" {
				return errors.New("--code-command needs --token (or $ZMINA_UI_TOKEN): a code signs a device in to it")
			}

			if a.uiVite != "" {
				if a.uiDev != "" {
					return errors.New("--vite and --dev do not go together: --vite serves the built-in pages beside Vite's")
				}

				if _, err := uiViteTarget(a.uiVite); err != nil {
					return err
				}
			}

			// A page under work has a port of its own, beside the cockpit that runs.
			if a.uiDev != "" && !cmd.Flags().Changed("addr") {
				addr = uiDevAddr
			}

			host, _, err := net.SplitHostPort(addr)
			if err != nil {
				return fmt.Errorf("--addr %s: %w", addr, err)
			}

			loopback := isLoopback(host)
			if !loopback && token == "" {
				return fmt.Errorf("--addr %s is not a loopback address: the page writes notes to the dispatcher, so "+
					"it needs --token (or $ZMINA_UI_TOKEN) there", addr)
			}

			// One cockpit per machine: plain zmina ui opens the one that runs, wherever it listens.
			if !cmd.Flags().Changed("addr") && a.uiDev == "" {
				if url, ok := runningCockpit(); ok {
					fmt.Fprintln(a.out, "zmina ui already runs on", strings.SplitN(url, "?", 2)[0])
					a.noteCockpitSkew()

					if !noOpen {
						openBrowser(url)
					}

					return nil
				}
			}

			ln, err := net.Listen("tcp", addr)
			if err != nil {
				// One page for every crew: a second zmina ui opens the one that runs, signed in.
				if url, ok := runningCockpitAt(addr, token); ok {
					fmt.Fprintln(a.out, "zmina ui already runs on", strings.SplitN(url, "?", 2)[0])
					a.noteCockpitSkew()

					if !noOpen {
						openBrowser(url)
					}

					return nil
				}

				if url := runningUI(addr, token); url != "" {
					fmt.Fprintln(a.out, "zmina ui already runs on", url)
					if token != "" {
						fmt.Fprintln(a.err, "zmina: it is an older zmina ui with no login codes: a browser not signed in "+
							"there opens it with ?token= once")
					}

					if !noOpen {
						openBrowser(url)
					}

					return nil
				}

				return err
			}

			// The page always needs a token. Loopback keeps out other machines, not another account or process of
			// this one, and the page types into every role. With none given, one made for this run that nobody types:
			// the browser opened here signs in with a one-time code, as does a second zmina ui, another browser with a
			// code from zmina connect.
			made := token == ""
			if made {
				token = randomHex(32)
			}

			a.uiLogins = newUILogins()
			// A device signs in with a code: from zmina connect, and from the notifier when there is one.
			a.uiSignin = newUISignin(codeCommand, func(line string) { fmt.Fprintln(a.err, "zmina ui:", line) })
			srv := &http.Server{Handler: a.uiHandler(ln.Addr().String(), loopback, token, allowHosts...),
				ReadHeaderTimeout: 10 * time.Second}

			url := "http://" + ln.Addr().String() + "/"

			// A page under work stays out of the way of the cockpit that runs: zmina ui keeps opening that one.
			if a.uiDev == "" {
				if err := writeUIState(url, a.uiLogins); err != nil {
					fmt.Fprintln(a.err, "zmina: warning: a second zmina ui will not find this one:", err)
				}
				defer dropUIState()
			}

			fmt.Fprintln(a.out, "zmina ui on", url, "(Ctrl-C stops it)")
			switch {
			case a.uiDev != "":
				fmt.Fprintln(a.out, "  the page reloads itself on every change under", a.uiDev)
			case a.uiVite != "":
				fmt.Fprintln(a.out, "  the board page comes from Vite at", a.uiVite, "while it runs (make ui-vite), else the built one")
			case made:
				fmt.Fprintln(a.out, "  sign in: zmina ui again opens it signed in; another browser takes a code from zmina ui connect")
			}

			if !noOpen {
				openBrowser(url + "?login=" + a.uiLogins.code())
			}

			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			go func() {
				<-ctx.Done()

				shut, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()

				_ = srv.Shutdown(shut)
			}()

			if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
				return err
			}

			return nil
		},
	}

	c.Flags().StringVar(&addr, "addr", "127.0.0.1:7517", "address to listen on; a non-loopback one needs --token")
	c.Flags().StringVar(&token, "token", "", "secret the page needs (at least 16 characters; ?token= on a page signs a "+
		"browser in once, then it holds a session); default $ZMINA_UI_TOKEN, else one made for this run (signed in by a "+
		"one-time code)")
	c.Flags().StringVar(&a.uiDev, "dev", "", "serve the page's files from this folder (internal/ui/static of a checkout) "+
		"and reload an open page when one changes; it listens on "+uiDevAddr+" unless --addr says otherwise")
	c.Flags().StringVar(&a.uiVite, "vite", "", "take the board page from the Vite dev server at this loopback address "+
		"(http://127.0.0.1:5173, make ui-vite), so a change to it shows at once; the built page while Vite is not running")
	c.Flags().BoolVar(&noOpen, "no-open", false, "print the address, do not open a browser")
	c.Flags().StringSliceVar(&allowHosts, "allow-host", nil, "additional exact Host for a private reverse proxy; requires a token")
	c.Flags().StringVar(&codeCommand, "code-command", "", "shell command that sends a sign-in code to the owner (the "+
		"message on its stdin), so a new device signs in with a code; requires a token; default $ZMINA_UI_CODE_COMMAND")

	c.AddCommand(a.uiSessionsCommand(), a.connectCommand())

	return c
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}

	ip := net.ParseIP(host)

	return ip != nil && ip.IsLoopback()
}

// runningUI is the page's address when a zmina ui already answers on addr, else empty: an older one, which hands out
// no login codes.
func runningUI(addr, token string) string {
	// The token goes in no address, this ping's or the one opened, and in no cookie: it is the Bearer header of this
	// one call. A browser signed in has its session, another signs in once.
	url := "http://" + addr + "/"

	req, err := http.NewRequest(http.MethodGet, url+"api/ping", nil)
	if err != nil {
		return ""
	}

	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := uiProbe().Do(req)
	if err != nil {
		return ""
	}

	defer func() { _ = resp.Body.Close() }()

	var body [16]byte

	n, _ := resp.Body.Read(body[:])
	if resp.StatusCode != http.StatusOK || string(body[:n]) != "zmina" {
		return ""
	}

	return url
}

// uiCrew is one crew the page shows: Key names it in the page's calls (default, or its ~/.zmina/<key>/ config).
type uiCrew = usage.Crew

// uiCrews finds the crews: ~/.zmina/crew.yaml and every ~/.zmina/<name>/crew.yaml, looked up again on each call
// so a new crew shows without a restart; extra is a crew file given with --crew or $ZMINA_CREW.
func uiCrews(extra string) []uiCrew {
	var out []uiCrew

	seen := map[string]bool{}
	add := func(key, path string) {
		if _, err := os.Stat(path); err == nil && !seen[path] {
			seen[path] = true
			out = append(out, uiCrew{Key: key, Path: path})
		}
	}

	add("default", crew.ExpandHome("~/.zmina/crew.yaml"))

	files, _ := filepath.Glob(crew.ExpandHome("~/.zmina/*/crew.yaml"))
	sort.Strings(files)

	for _, f := range files {
		add(filepath.Base(filepath.Dir(f)), f)
	}

	if extra != "" {
		add(strings.TrimSuffix(filepath.Base(extra), filepath.Ext(extra)), extra)
	}

	return out
}

// forCrew is this run of the command line aimed at one crew file.
func (a *app) forCrew(path string) *app {
	return &app{out: a.out, err: io.Discard, crew: path, verb: a.verb, shiftSeams: a.shiftSeams}
}

// crewApp resolves a page call's crew key to one of the crews found, never to a path the page names.
func (a *app) crewApp(key string) (*app, error) {
	for _, c := range uiCrews(a.extraCrew()) {
		if c.Key == key {
			return a.forCrew(c.Path), nil
		}
	}

	return nil, fmt.Errorf("no crew %q", key)
}

// extraCrew is a crew file named on the command line or in $ZMINA_CREW, besides the ones under ~/.zmina.
func (a *app) extraCrew() string {
	if a.crew != "" {
		return crew.ExpandHome(a.crew)
	}

	if a.config != "" {
		return crew.ConfigPath(a.config)
	}

	return os.Getenv("ZMINA_CREW")
}

// openBrowser opens url in the browser; a test replaces it to see what would be opened.
var openBrowser = func(url string) {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}

	_ = exec.Command(name, url).Start()
}

// uiHandler serves the page, its stream and its few calls. bound is the listener's host:port.
func (a *app) uiHandler(bound string, loopback bool, token string, allowHosts ...string) http.Handler {
	mux := http.NewServeMux()

	switch {
	case a.uiDev != "":
		uiDevRoutes(mux, a.uiDev)
	default:
		static, _ := fs.Sub(ui.Files, "static")
		// The page's files carry no date (they are embedded): without no-cache a browser may keep an old app.css next
		// to a new chat.js — the home-screen app did. They are small and local; each load asks again.
		files := http.FileServerFS(static)
		var page http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-cache")
			files.ServeHTTP(w, r)
		})

		if target, err := uiViteTarget(a.uiVite); a.uiVite != "" && err == nil {
			page = uiVite(target, page)
		}

		mux.Handle("GET /", page)
	}
	mux.HandleFunc("GET /api/ping", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "zmina") })
	peers := a.cockpitPeers
	if peers == nil {
		peers = newUIPeerCache()
	}

	snapshot := func() uiSnapshot { return a.cockpitSnapshot(peers) }
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, snapshot()) })
	hub := newUIHub(snapshot)
	mux.HandleFunc("GET /api/stream", func(w http.ResponseWriter, r *http.Request) { a.uiStream(w, r, hub.get) })
	a.uiMapRoutes(mux, hub.get)
	a.uiBoardRoutes(mux, hub.get)
	a.uiTalkRoute(mux, hub.get)
	a.uiContextRoute(mux, hub.get)
	uiSettingsRoutes(mux)
	a.uiWorkRoute(mux, hub.get)
	a.uiTerminals(mux)
	a.uiSeatRoutes(mux)
	a.uiSeatViewRoute(mux)
	a.uiChat(mux)
	a.uiItems(mux)
	a.uiDocs(mux)

	costs := &uiCostCache{read: a.readUICost}
	mux.HandleFunc("GET /api/cost", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, a.cockpitCost(costs.get(), peers))
	})
	people := &uiPeopleCache{read: a.readUIPeople}
	mux.HandleFunc("GET /api/people", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, people.get())
	})
	mux.HandleFunc("GET /api/peek", func(w http.ResponseWriter, r *http.Request) {
		var text string

		c, err := a.crewApp(r.URL.Query().Get("crew"))
		if err == nil {
			err = c.readState(func(s *shift.Shift) error {
				var err error
				text, err = s.Peek(r.URL.Query().Get("role"), 30)

				return err
			})
		}

		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)

			return
		}

		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprint(w, text)
	})
	mux.HandleFunc("GET /api/task", func(w http.ResponseWriter, r *http.Request) {
		var out struct {
			Task        task.Task        `json:"task"`
			Result      *record.Document `json:"result,omitempty"`
			ResultError string           `json:"result_error,omitempty"`
			Log         []events.Event   `json:"log"`
			// Cost is the task's cost line (task show's, without its word), empty when no turn is found.
			Cost string `json:"cost"`
		}

		c, err := a.crewApp(r.URL.Query().Get("crew"))
		if err == nil {
			err = c.readState(func(s *shift.Shift) error {
				t, err := taskStore(s.Crew).Get(r.URL.Query().Get("id"))
				if err != nil {
					return err
				}

				out.Task = t
				if t.Result != nil {
					d, err := record.Load(s.Crew.StateDir(), "result", t.ID, t.Result.Revision)
					if err != nil {
						out.ResultError = "Result unavailable: " + err.Error()
					} else {
						out.Result = &d
					}
				}
				out.Log, _ = eventLog(s.Crew).Read(events.Filter{Task: t.ID, Last: 50})

				if line := c.taskCost(t, s); !strings.HasSuffix(line, noTurns) {
					out.Cost = strings.TrimPrefix(line, "cost: ")
				}

				return nil
			})
		}

		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)

			return
		}

		writeJSON(w, out)
	})
	mux.HandleFunc("POST /api/todo", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Crew, ID, Action, Text string
		}

		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)

			return
		}

		if !todoActions[in.Action] {
			http.Error(w, "action: yes, done, answer, park, ignore, back, drop or mine", http.StatusBadRequest)

			return
		}

		var line string

		var err error
		if node, crew, ok := peerCrew(in.Crew); ok {
			line, err = a.peerAct(r.Context(), node, "todo/act", mesh.TerminalRequest{Crew: crew, Action: in.Action, ID: in.ID, Text: in.Text})
		} else {
			line, err = a.localTodoAct(ownCrewKey(in.Crew), in.Action, in.ID, in.Text)
		}

		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)

			return
		}

		writeJSON(w, map[string]string{"done": line})
	})

	mux.HandleFunc("POST /api/alarm", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Crew, ID, Action, When, Text, Role string
		}

		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)

			return
		}

		var line string

		var err error
		if node, crew, ok := peerCrew(in.Crew); ok {
			line, err = a.peerAct(r.Context(), node, "alarm/act", mesh.TerminalRequest{Crew: crew, Action: in.Action, ID: in.ID,
				When: in.When, Text: in.Text, Role: in.Role})
		} else {
			line, err = a.localAlarmAct(in.Crew, in.Action, in.ID, in.When, in.Text, in.Role)
		}

		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)

			return
		}

		writeJSON(w, map[string]string{"done": line})
	})

	auth := newUIAuth(token, a.uiLogins, a.uiSignin, a.uiSessions)
	// Sign-out: this browser's session ends, and its cookie with it. A call signed in by the token alone has no session.
	mux.HandleFunc("POST /api/signout", func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(uiCookie); err == nil && c.Value != "" {
			if err := auth.sessions.end(c.Value); err != nil {
				http.Error(w, "the session could not be ended", http.StatusInternalServerError)

				return
			}
		}

		dropStaleCookie(w, r, allowHosts)
		writeJSON(w, map[string]bool{"ok": true})
	})

	return guardLogins(hub.dropAfterChanges(mux), bound, loopback, auth, allowHosts...)
}

// alarmAction is the page's set, move and off; the caller holds the lock. set is a reminder for the owner, or for a
// role when one is named.
func alarmAction(s *shift.Shift, action, id, when, text, role string) (string, error) {
	switch action {
	case "move":
		return moveAlarm(s, id, when)
	case "off":
		return alarmOff(s, id)
	case "set":
	default:
		return "", errors.New("action: set, move or off")
	}

	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return "", errors.New("a reminder needs words")
	}

	if role != "" {
		if err := alarmRole(s, role); err != nil {
			return "", err
		}
	}

	at, err := alarm.When(when, s.Now(), s.Clock())
	if err != nil {
		return "", err
	}

	al, err := s.Alarms.Add(alarm.Alarm{Kind: alarm.Remind, At: at, When: when, Text: text, Role: role, By: s.By}, s.Now())
	if err != nil {
		return "", err
	}

	s.Log(role, "alarm", "", al.ID+" set for "+al.For()+": "+text)

	return al.ID + " · " + al.For(), nil
}

// takeBack is `task set <id> waiting --on -` from the page: a task waiting on a person, or set aside, waits on the
// owner again and comes back to the todo.
func (a *app) takeBack(s *shift.Shift, id string) (string, error) {
	t, err := taskStore(s.Crew).Get(asks.Normalize(id))
	if err != nil {
		return "", err
	}

	if t.State != task.Waiting {
		return "", fmt.Errorf("%s is %s, not waiting", t.ID, t.State)
	}

	if t, err = a.ledger(s).Set(t.ID, ledger.Change{State: task.Waiting, On: "-"}); err != nil {
		return "", err
	}

	return t.ID + " · mine · waits on you", nil
}

// guardLogins keeps the page to its owner. On loopback: the Host header must name this server (a DNS-rebinding page
// cannot read or write through the owner's browser). With a token, every request must be signed in (auth.gate): a
// session cookie, or the token as a Bearer header; ?token= on a page signs a browser in once, and a one-time login
// code (?login=, and POST /api/handoff that hands them out to a second zmina ui showing the handoff secret) or a
// six-digit sign-in code does the same, the browser landing on the sign-in page when it has none. A write must carry
// X-Zmina, which a cross-site form or fetch cannot send without a preflight this server never answers.
func guardLogins(next http.Handler, bound string, loopback bool, auth *uiAuth, allowHosts ...string) http.Handler {
	_, port, _ := net.SplitHostPort(bound)
	hosts := map[string]bool{bound: true, "localhost:" + port: true, "127.0.0.1:" + port: true, "[::1]:" + port: true}
	if auth.token != "" {
		for _, host := range allowHosts {
			hosts[host] = true
		}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if loopback && !hosts[r.Host] {
			http.Error(w, "unknown host", http.StatusForbidden)

			return
		}

		if serveLogin(w, r, auth, allowHosts) || serveConnect(w, r, auth.logins, auth.signin, bound, allowHosts) {
			return
		}

		if auth.token != "" {
			sid, ok, answered := auth.gate(w, r, allowHosts)
			if answered {
				return
			}

			if !ok {
				dropStaleCookie(w, r, allowHosts)

				if auth.signin != nil {
					if serveSignin(w, r, auth, allowHosts) {
						return
					}
					if r.Method == http.MethodGet && signinAsset(r.URL.Path) {
						w.Header().Set("X-Content-Type-Options", "nosniff")
						next.ServeHTTP(w, r)

						return
					}
					if isPage(r) {
						signinPage(w)

						return
					}
					http.Error(w, "sign in first", http.StatusUnauthorized)

					return
				}

				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				w.WriteHeader(http.StatusUnauthorized)
				fmt.Fprint(w, `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Token needed · zmina</title><h1>Token needed</h1><p>Open your private link with <code>?token=…</code> once to sign in on this device.</p></html>`)

				return
			}

			var done context.CancelFunc

			r, done = auth.watched(r, sid)
			defer done()
		}

		if r.Method != http.MethodGet && r.Header.Get("X-Zmina") != "1" {
			http.Error(w, "missing X-Zmina header", http.StatusForbidden)

			return
		}

		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		// Only Chat may be framed, and only by the cockpit itself (its talk panel); every other page by nobody.
		ancestors := "'none'"
		if r.URL.Path == "/chat.html" {
			ancestors = "'self'"
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; "+
			"img-src 'self' data:; frame-ancestors "+ancestors)
		next.ServeHTTP(w, r)
	})
}

// setUICookie signs the browser in: the cookie holds a session's id, never the token. It outlives every session (90
// days, the longest one lasts); the server decides when a session ends.
func setUICookie(w http.ResponseWriter, r *http.Request, sessionID string, allowHosts []string) {
	http.SetCookie(w, &http.Cookie{Name: uiCookie, Value: sessionID, Path: "/", HttpOnly: true,
		MaxAge: int(uiSessionMax / time.Second), Expires: time.Now().Add(uiSessionMax).UTC(),
		Secure: secureUIRequest(r, allowHosts), SameSite: http.SameSiteStrictMode})
}

// Forwarded TLS is trusted only from a local proxy using an explicitly allowed
// hostname. Ordinary clients cannot make plain HTTP cookies Secure by spoofing a header.
func secureUIRequest(r *http.Request, proxyHosts []string) bool {
	if r.TLS != nil {
		return true
	}
	if r.Header.Get("X-Forwarded-Proto") != "https" {
		return false
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return false
	}
	for _, allowed := range proxyHosts {
		if r.Host == allowed {
			return true
		}
	}
	return false
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// uiStream sends the snapshot as server-sent events: at once, then whenever it changes. snapshot is its JSON, shared
// by every stream open (uiHub).
func (a *app) uiStream(w http.ResponseWriter, r *http.Request, snapshot func() []byte) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)

		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")

	poll, ping := time.NewTicker(uiPoll), time.NewTicker(uiPing)
	defer poll.Stop()
	defer ping.Stop()

	var last []byte

	send := func() {
		raw := snapshot()
		// The clock moves every poll; compare without it.
		if body := withoutNow(raw); !bytes.Equal(body, last) {
			last = body
			fmt.Fprintf(w, "event: state\ndata: %s\n\n", raw)
			flusher.Flush()
		}
	}

	send()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-poll.C:
			send()
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

func withoutNow(raw []byte) []byte {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return raw
	}

	delete(m, "now")
	out, _ := json.Marshal(m)

	return out
}

// uiRole is a role as the page shows it.
type uiRole struct {
	shift.View
	// Stuck is a busy role past stuck_minutes; Milestone the latest note on the first task it holds.
	Stuck     bool       `json:"stuck,omitempty"`
	Milestone *milestone `json:"milestone,omitempty"`
	Icon      string     `json:"icon"`
	// Booting is set while the turn the role is in began with its own boot line: it is starting up, not on a talk.
	Booting bool `json:"booting,omitempty"`
}

type milestone struct {
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}

// uiDone is a task closed as done today, as the Done today list shows it.
type uiDone struct {
	ID    string    `json:"id"`
	Title string    `json:"title"`
	Role  string    `json:"role,omitempty"`
	At    time.Time `json:"at"`
	// Project is where the task was done.
	Project string `json:"project,omitempty"`
	// Review is a review or a verify: a check of a step, not a step of its own.
	Review bool `json:"review,omitempty"`
}

// uiCrewView is one crew's header and roles.
type uiCrewView struct {
	Key      string    `json:"key"`
	Name     string    `json:"name"`
	LastTick time.Time `json:"last_tick,omitzero"`
	Stopped  time.Time `json:"stopped,omitzero"`
	Stuck    int       `json:"stuck_minutes"`
	Roles    []uiRole  `json:"roles"`
	// Waiting is how many todo items wait on the owner (not the decided ones); DoneToday how many tasks it closed as done today; Error why it
	// could not be read.
	Waiting   int `json:"waiting"`
	DoneToday int `json:"done_today"`
	// OwnerLang is the crew file's owner_lang: the language its work is explained to the owner in.
	OwnerLang string `json:"owner_lang,omitempty"`
	// Done are the tasks it closed as done today, newest first: what the Done today readout counts and opens.
	Done  []uiDone `json:"done,omitempty"`
	Error string   `json:"error,omitempty"`
	// Node is the mesh node the crew runs on (empty without a mesh); Remote a peer's crew, read over the mesh and
	// shown read-only; Stale when that read is older than it should be; Dormant a crew stopped on purpose with
	// nothing waiting on the owner, folded away on the page.
	Node    string `json:"node,omitempty"`
	Remote  bool   `json:"remote,omitempty"`
	Stale   bool   `json:"stale,omitempty"`
	Dormant bool   `json:"dormant,omitempty"`
	// Silent is a crew not stopped whose ticker has not beaten for an hour: it stays on the page, marked.
	Silent bool `json:"silent,omitempty"`
	// Spare is the owner's standby crew (spare: true): no ticker by design, never red. Retired is a crew the owner
	// retired (zmina retire), MovedTo the crew it went on as: it leaves the page.
	Spare bool `json:"spare,omitempty"`
	// Dispatcher is the crew's dispatcher role: where the page's Talk goes for the crew.
	Dispatcher string `json:"dispatcher,omitempty"`
	// Org is the organization the crew file names (org:), as written there: the page groups its map by it. It is
	// what the file says, not whether the owner's declaration admits the crew.
	Org     string `json:"org,omitempty"`
	Retired bool   `json:"retired,omitempty"`
	MovedTo string `json:"moved_to,omitempty"`
}

// Each list across crews carries the crew's key.
type (
	uiLater struct {
		Crew string `json:"crew"`
		later.Item
	}
	uiTask struct {
		Crew string `json:"crew"`
		task.Task
	}
	uiAlarm struct {
		Crew string `json:"crew"`
		alarm.Alarm
		// For is whom it rings for in words: you, a role, another crew.
		For string `json:"for"`
		// Undelivered says, in the words of zmina remind ls, that it went off and its notify or tell is not out yet,
		// or never went out.
		Undelivered string `json:"undelivered,omitempty"`
	}
	uiEvent struct {
		Crew string `json:"crew"`
		events.Event
		// Project and Title are the event's task's, when it has one.
		Project string `json:"project,omitempty"`
		Title   string `json:"title,omitempty"`
	}
)

// Where the page shows a piece of work: it waits on the owner (its todo item stands for it), it goes (in work, or
// waiting on a role of the crew), or it waits on someone outside the crew (or the owner set it aside).
const (
	laneYou    = "you"
	laneGo     = "go"
	laneOthers = "others"
)

// feedEvents are the events the page's feed tells; the rest (beats, keys, roles going up and down, a watch's notes
// to the dispatcher) stay in zmina log.
var feedEvents = map[string]bool{"task": true, "asked": true, "answered": true, "later": true, "blocked": true,
	"watch-failed": true, "start": true, "stop": true, "alarm": true, "sleep": true}

// feedMax is how many events the feed gets across crews.
const feedMax = 80

// uiWork is one active piece of work as the page leads with it: what, now, where, why, and what it needs from the
// owner.
type uiWork struct {
	Crew    string `json:"crew"`
	ID      string `json:"id"`
	Title   string `json:"title"`
	Project string `json:"project,omitempty"`
	URL     string `json:"url,omitempty"`
	// Why is what was asked, in the owner's words; Note the task's latest note (where it stands, what it waits on).
	Why   string     `json:"why"`
	Note  string     `json:"note,omitempty"`
	State task.State `json:"state"`
	Role  string     `json:"role"`
	// RoleState, Status and Since are the role's (up/down/…, busy/idle); Now and NowAt what it last said it does.
	RoleState shift.Presence `json:"role_state"`
	Status    string         `json:"status,omitempty"`
	Since     time.Time      `json:"since,omitzero"`
	Now       string         `json:"now,omitempty"`
	NowAt     time.Time      `json:"now_at,omitzero"`
	Prompt    bool           `json:"prompt,omitempty"`
	Milestone *milestone     `json:"milestone,omitempty"`
	// Needs is the todo item about this work, when it waits on the owner.
	Needs    *todoItem `json:"needs,omitempty"`
	Worktree string    `json:"worktree,omitempty"`
	Created  time.Time `json:"created"`
	Updated  time.Time `json:"updated"`
	// Answered and Ignored are when the owner last answered the task or set it aside on the todo.
	Answered time.Time `json:"answered,omitzero"`
	Ignored  time.Time `json:"ignored,omitzero"`
	// Lane is where the page shows it: you, go or others; On who it waits on (a role, a person, or empty).
	Lane string `json:"lane"`
	On   string `json:"on,omitempty"`
}

type uiSnapshot struct {
	Version string       `json:"version"`
	Now     time.Time    `json:"now"`
	Work    []uiWork     `json:"work"`
	Works   []uiWorkItem `json:"works"`
	Crews   []uiCrewView `json:"crews"`
	Todo    []todoItem   `json:"todo"`
	Later   []uiLater    `json:"later"`
	Alarms  []uiAlarm    `json:"alarms"`
	Tasks   []uiTask     `json:"tasks"`
	Log     []uiEvent    `json:"log"`
	// Tints is every project the page names, with its tint (p1 … p5).
	Tints map[string]string `json:"tints"`
	// Self is this node's mesh name (empty without a mesh); Nodes this node and every peer, with when each was read.
	Self  string   `json:"self,omitempty"`
	Nodes []uiNode `json:"nodes,omitempty"`
}

// tickerDead is how long a crew's ticker may be silent before the page shows it stopped.
const tickerDead = 2 * time.Minute

// uiSnapshot reads every crew as `zmina ls`, `todo ls`, `task ls` and `log` would, without the lock. The todo is
// one list across crews in the todo order; tasks, the parked list and the log are merged, newest first.
func (a *app) uiSnapshot() uiSnapshot {
	snap := uiSnapshot{Version: version, Now: time.Now(), Work: []uiWork{}, Works: []uiWorkItem{}, Crews: []uiCrewView{}, Todo: []todoItem{},
		Later: []uiLater{}, Alarms: []uiAlarm{}, Tasks: []uiTask{}, Log: []uiEvent{}, Tints: map[string]string{}}
	pinned := map[string]string{}

	for _, uc := range uiCrews(a.extraCrew()) {
		cv := uiCrewView{Key: uc.Key, Name: uc.Key, Roles: []uiRole{}}

		err := a.forCrew(uc.Path).readState(func(s *shift.Shift) error {
			if s.Crew.Name != "" {
				cv.Name = s.Crew.Name
			}

			cv.LastTick, cv.Stopped, cv.Stuck = s.State.LastTick, s.State.Stopped, s.Crew.StuckMinutes
			cv.Spare, cv.Retired, cv.MovedTo, cv.Dispatcher = s.Crew.Spare, s.Crew.IsRetired(), s.Crew.MovedTo, s.Crew.Dispatcher
			cv.Org = s.Crew.Org

			// The first crew to pin a project's tint has it.
			for p, tint := range s.Crew.Tints() {
				if _, ok := pinned[p]; !ok {
					pinned[p] = tint
				}
			}

			a.readCrew(s, uc.Key, &cv, &snap)

			return nil
		})
		if err != nil {
			cv.Error = err.Error()
		}

		snap.Crews = append(snap.Crews, cv)
	}

	snap.sortAll()

	for _, p := range snap.projects() {
		snap.Tints[p] = ui.Tint(p, pinned)
	}

	return snap
}

// sortAll puts every list in the page's order: the todo in its order, work by what it needs, the rest by time,
// crews whose ticker stopped first.
func (snap *uiSnapshot) sortAll() {
	sortTodo(snap.Todo)
	// Work that needs the owner first, then what moves (busy), then the rest; newest change first.
	rank := func(w uiWork) int {
		switch {
		case w.Needs != nil:
			return 0
		case w.Status == "busy":
			return 1
		}

		return 2
	}
	sort.SliceStable(snap.Work, func(i, j int) bool {
		if ri, rj := rank(snap.Work[i]), rank(snap.Work[j]); ri != rj {
			return ri < rj
		}

		return snap.Work[i].Updated.After(snap.Work[j].Updated)
	})
	sort.SliceStable(snap.Tasks, func(i, j int) bool { return snap.Tasks[i].Created.After(snap.Tasks[j].Created) })
	sort.SliceStable(snap.Later, func(i, j int) bool { return snap.Later[i].Created.Before(snap.Later[j].Created) })
	sort.SliceStable(snap.Alarms, func(i, j int) bool { return snap.Alarms[i].At.Before(snap.Alarms[j].At) })
	sort.SliceStable(snap.Log, func(i, j int) bool { return snap.Log[i].TS.After(snap.Log[j].TS) })

	if len(snap.Log) > feedMax {
		snap.Log = snap.Log[:feedMax]
	}

	// A crew whose ticker stopped first, then the one with the most waiting on the owner, then by name.
	dead := func(c uiCrewView) bool { return c.LastTick.IsZero() || snap.Now.Sub(c.LastTick) > tickerDead }
	sort.SliceStable(snap.Crews, func(i, j int) bool {
		ci, cj := snap.Crews[i], snap.Crews[j]
		if dead(ci) != dead(cj) {
			return dead(ci)
		}

		if ci.Waiting != cj.Waiting {
			return ci.Waiting > cj.Waiting
		}

		return ci.Name < cj.Name
	})
}

// readCrew adds one crew's roles to cv and its todo, tasks, parked list and log to snap.
func (a *app) readCrew(s *shift.Shift, key string, cv *uiCrewView, snap *uiSnapshot) {
	now := s.Now()
	cv.OwnerLang = s.Crew.OwnerLang

	tasks, _, _ := taskStore(s.Crew).Scan()
	byID := map[string]task.Task{}
	byAny := map[string]task.Task{}

	snap.Works = append(snap.Works, worksOf(s, key, tasks, now)...)

	for _, t := range tasks {
		byAny[t.ID] = t

		if t.State.Active() {
			snap.Tasks = append(snap.Tasks, uiTask{Crew: key, Task: t})
			byID[t.ID] = t
		}
	}

	// Workers come right after their lead: the page lists them under it.
	views := shift.FoldUnderLeads(s.Views())

	for _, v := range views {
		r := uiRole{View: v, Icon: roleIcon(v.Role), Booting: booting(s, v)}
		r.Stuck = v.Status == "busy" && !v.Since.IsZero() && s.Crew.StuckMinutes > 0 &&
			now.Sub(v.Since) >= time.Duration(s.Crew.StuckMinutes)*time.Minute

		for _, id := range v.Tasks {
			if t, ok := byID[id]; ok && t.Note != "" {
				r.Milestone = &milestone{Text: t.Note, At: t.Updated}

				break
			}
		}

		cv.Roles = append(cv.Roles, r)
	}

	items, _ := todo(s.Crew, now, views)
	withPushed(items, s.State)
	needs := map[string]todoItem{}
	ps := plainStore(s.Crew)

	for _, it := range items {
		it.Crew, it.Plain = key, plainOf(ps, plain.Ask, it.ID)
		snap.Todo = append(snap.Todo, it)

		// A decided item waits on nobody: it is not counted as waiting, and is no work's need.
		if it.decided() {
			continue
		}

		cv.Waiting++

		if it.Task != "" {
			needs[it.Task] = it
		}
	}

	byRole := map[string]shift.View{}
	for _, v := range views {
		byRole[v.Role] = v
	}

	y, m, d := now.Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, now.Location())

	for _, t := range tasks {
		// Closed today, by when it closed: a later touch (a move into works, a note) does not make it today's.
		if end := endOf(t); t.State == task.Done && !end.Before(today) {
			cv.DoneToday++
			cv.Done = append(cv.Done, uiDone{ID: t.ID, Title: t.Headline(), Role: t.Role, At: end, Project: t.Where(),
				Review: t.Review != nil || t.Verify != nil})
		}

		if !t.State.Active() {
			continue
		}

		v := byRole[t.Role]
		w := uiWork{Crew: key, ID: t.ID, Title: t.Headline(), Project: t.Where(), URL: t.URL, Why: t.Asked, Note: t.Note,
			State: t.State, Role: t.Role, RoleState: v.State, Status: v.Status, Since: v.Since, Now: v.Now,
			NowAt: v.NowAt, Prompt: v.Prompt, Worktree: t.Worktree, Created: t.Created, Updated: t.Updated,
			Answered: t.Answered, Ignored: t.Ignored}
		if t.Note != "" {
			w.Milestone = &milestone{Text: t.Note, At: t.Updated}
		}

		if it, ok := needs[t.ID]; ok {
			w.Needs = &it
		}

		w.Lane, w.On = lane(t, w.Needs != nil, s.Crew)
		snap.Work = append(snap.Work, w)
	}

	// The owner holds what a waiting task stands on, and an ask that holds up a role; never a decided item.
	for i := range snap.Todo {
		if it := &snap.Todo[i]; it.Crew == key && !it.decided() {
			it.Holds = it.Blocks != "" || (it.Task != "" && byID[it.Task].State == task.Waiting && !s.Crew.OnOthers(byID[it.Task].On))
		}
	}

	evs, _ := eventLog(s.Crew).Read(events.Filter{})

	open := map[string]bool{}

	for _, it := range laterStore(s.Crew).Parked() {
		snap.Later = append(snap.Later, uiLater{Crew: key, Item: it})
		open[it.ID] = true
	}

	// An alarm for a parked item that was dealt with meanwhile rings for nothing: it is not shown.
	for _, al := range alarmStore(s.Crew).Pending() {
		if al.Kind != alarm.Later || open[al.Later] {
			ua := uiAlarm{Crew: key, Alarm: al, For: al.For()}
			if al.Owed != "" {
				ua.Undelivered = alarmState(al)
			}

			snap.Alarms = append(snap.Alarms, ua)
		}
	}

	// One that went off and was never delivered stays in sight until it is taken off.
	for _, al := range alarmStore(s.Crew).Failed() {
		snap.Alarms = append(snap.Alarms, uiAlarm{Crew: key, Alarm: al, For: al.For(), Undelivered: alarmState(al)})
	}

	// The newest of what the feed tells; a watch's every run, keys and roles going up and down stay in zmina log.
	for i, n := len(evs)-1, 0; i >= 0 && n < feedMax; i-- {
		if e := evs[i]; feedEvents[e.Event] {
			ev := uiEvent{Crew: key, Event: e}
			if t, ok := byAny[e.Task]; ok {
				ev.Project, ev.Title = t.Where(), t.Headline()
			}

			snap.Log = append(snap.Log, ev)
			n++
		}
	}
}

// lane is where the page shows an active task, and who it waits on: a waiting task on the owner's todo is the
// todo item's; one the owner answered waits on the dispatcher; one set aside or waiting on a person outside the
// crew waits on others; open work, and work waiting on a role of the crew, goes.
func lane(t task.Task, onTodo bool, c *crew.Crew) (string, string) {
	if t.State != task.Waiting {
		return laneGo, ""
	}

	switch {
	case c.OnOthers(t.On):
		if _, ok := c.Roles[t.On]; ok {
			return laneGo, t.On
		}

		return laneOthers, t.On
	case onTodo:
		return laneYou, ""
	case t.Ignored.After(t.Updated):
		return laneOthers, ""
	}

	return laneGo, c.Dispatcher
}

// projects are the project names the page shows: the work's, the todo's and the feed's.
func (s *uiSnapshot) projects() []string {
	seen := map[string]bool{}

	var out []string

	add := func(p string) {
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}

	for _, w := range s.Work {
		add(w.Project)
	}

	for _, it := range s.Todo {
		add(it.Project)
	}

	for _, e := range s.Log {
		add(e.Project)
	}

	return out
}

// roleIcon maps a role name to one of the page's line icons; crew files name roles freely (zmina-dev is a developer
// too), the rest are generic.
func roleIcon(role string) string {
	base, _, _ := shift.SplitInstance(role)

	switch {
	case base == "dispatcher", base == "designer", base == "director":
		return base
	case strings.Contains(base, "dev"):
		return "developer"
	case strings.HasPrefix(base, "review"):
		return "reviewer"
	}

	return "generic"
}

// booting reports whether the line the role's turn began with is its boot line (the crew file's boot:, or the default
// pointer at its AGENT.md): the line kept is clipped, and zmina may add to the boot, so either may start the other.
func booting(s *shift.Shift, v shift.View) bool {
	if v.Opened == nil || s.Crew == nil {
		return false
	}

	r, err := s.Crew.Role(route.Base(v.Role))
	if err != nil {
		return false
	}

	boot, head := strings.TrimSpace(r.Boot), strings.TrimSpace(v.Opened.Head)

	return boot != "" && head != "" && (strings.HasPrefix(head, boot) || strings.HasPrefix(boot, head))
}
