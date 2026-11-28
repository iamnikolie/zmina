// Command zmina-telegram is a Telegram hub for zmina: the owner's asks reach his phone as the documents of the two
// classes say (a decide as its own message with its answers to tap, a crew push with its diff whole and a yes only to
// it; a look, and a decide over the day's cap, are read with /todo), and his presses and words go back as zmina's own
// answers through its plugin.
//
//	zmina-telegram plugin                          the crew's plugin: keeps the event on stdin in the crew's spool
//	zmina-telegram serve  [--config <file>]        the hub: one per bot; reads the spools, talks to Telegram
//	zmina-telegram check  [--config <file>]        reads the config and the token file, and says what it found
//	zmina-telegram remote --crew <file> --name <plugin> fetch|ack|answer|todo|status|d
//	                                               what the hub runs over ssh on a crew's machine
//
// See README.md beside this file.
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "zmina-telegram:", err)
		os.Exit(1)
	}
}

func defaultConfig() string {
	if d, err := os.UserConfigDir(); err == nil {
		return filepath.Join(d, "zmina-telegram", "config.json")
	}

	return "config.json"
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("plugin, serve, check or remote (see README.md)")
	}

	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	config := fs.String("config", defaultConfig(), "the hub's config file")
	crew := fs.String("crew", "", "remote: the crew file")
	name := fs.String("name", "telegram", "remote: the plugin's name")

	if err := fs.Parse(args[1:]); err != nil {
		return err
	}

	switch args[0] {
	case "plugin":
		return pluginMain(stdin)
	case "remote":
		if fs.NArg() < 1 {
			return errors.New("remote: an op (fetch, ack, answer, todo, status, d)")
		}

		return remoteMain(ctx, *crew, *name, fs.Arg(0), fs.Args()[1:], stdin, stdout, execRunner)
	case "check":
		h, err := readConfig(*config)
		if err != nil {
			return err
		}

		if _, err := readToken(h.TokenFile); err != nil {
			return err
		}

		fmt.Fprintf(stdout, "config ok: plugin %s, owner set, %d crews, state %s\n", h.Name, len(h.order), h.State)

		for _, l := range h.order {
			cc := h.crews[l]
			where := "this machine, spool " + spoolDir(cc.Crew, h.Name)

			if cc.remote() {
				where = "over " + strings.Join(cc.SSH, " ")
			}

			fmt.Fprintf(stdout, "  %s: %s (%s)\n", l, cc.Crew, where)
		}

		return nil
	case "serve":
		h, err := readConfig(*config)
		if err != nil {
			return err
		}

		tok, err := readToken(h.TokenFile)
		if err != nil {
			return err
		}

		return serve(ctx, h, newAPIBot(h.API, tok), stderr)
	default:
		return fmt.Errorf("no command %q: plugin, serve, check or remote", args[0])
	}
}

// pluginMain is the plugin zmina runs: it keeps the event in the crew's spool and exits 0 (taken). It sends nothing and
// needs no token: the hub does the rest.
func pluginMain(stdin io.Reader) error {
	crew := os.Getenv("ZMINA_CREW")
	if crew == "" || !filepath.IsAbs(crew) {
		return errors.New("plugin: ZMINA_CREW is not set to the crew file (zmina sets it)")
	}

	name := os.Getenv("ZMINA_PLUGIN")
	if !nameRe.MatchString(name) {
		return errors.New("plugin: ZMINA_PLUGIN is not a plugin's name (zmina sets it)")
	}

	line, err := readPlugin(stdin)
	if err != nil {
		return err
	}

	return spoolPut(spoolDir(crew, name), line, time.Now())
}

// execRunner runs a program, its environment the hub's less ZMINA_ROLE (an answer is the owner's, never a role's),
// ZMINA_PLUGIN* and ZMINA_CREW (every argv names its crew), plus env. A bare program name not on PATH is looked for where
// a user's programs are (a launchd agent's or a systemd unit's PATH is short).
func execRunner(ctx context.Context, argv []string, stdin []byte, env []string) ([]byte, int, error) {
	cmd := exec.CommandContext(ctx, lookProgram(argv[0]), argv[1:]...)

	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "ZMINA_ROLE=") && !strings.HasPrefix(e, "ZMINA_PLUGIN") && !strings.HasPrefix(e, "ZMINA_CREW=") {
			cmd.Env = append(cmd.Env, e)
		}
	}

	cmd.Env = append(cmd.Env, env...)

	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}

	var out bytes.Buffer

	cmd.Stdout = &out
	cmd.Stderr = &out
	cmd.WaitDelay = 5 * time.Second

	err := cmd.Run()

	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return out.Bytes(), ee.ExitCode(), nil
	}

	if err != nil {
		return out.Bytes(), -1, err
	}

	return out.Bytes(), 0, nil
}

// lookProgram is name as PATH finds it, else in ~/.local/bin, /usr/local/bin or /opt/homebrew/bin, else name as it is
// (whose run then says it is not found). A path is itself.
func lookProgram(name string) string {
	if strings.ContainsRune(name, '/') {
		return name
	}

	if p, err := exec.LookPath(name); err == nil {
		return p
	}

	var dirs []string
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".local", "bin"))
	}

	for _, d := range append(dirs, "/usr/local/bin", "/opt/homebrew/bin") {
		p := filepath.Join(d, name)
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0 {
			return p
		}
	}

	return name
}

// serve is the hub: one process for its bot (a lock in its state says so). One goroutine changes the state; the poll of
// Telegram and the fetch of remote spools only hand it what they got.
func serve(ctx context.Context, h *hub, bot Bot, logw io.Writer) error {
	return serveWith(ctx, h, bot, execRunner, logw)
}

func serveWith(ctx context.Context, h *hub, bot Bot, run runner, logw io.Writer) error {
	if err := os.MkdirAll(h.State, 0o700); err != nil {
		return err
	}

	unlock, err := lockFile(filepath.Join(h.State, "hub.lock"))
	if err != nil {
		return err
	}
	defer unlock()

	s := newState(h, bot, run, logw)
	s.recover()

	type batch struct {
		ups []Update
		err error
	}

	polled := make(chan batch)
	offsets := make(chan int64, 1)

	go func() {
		for {
			var off int64

			select {
			case <-ctx.Done():
				return
			case off = <-offsets:
			}

			ups, err := bot.Updates(ctx, off, 25*time.Second)
			select {
			case polled <- batch{ups, err}:
			case <-ctx.Done():
				return
			}
		}
	}()

	// A remote crew's fetch runs the ssh in a goroutine of its own and hands what came to the loop, which keeps it and says
	// what may be acked; the ack is the goroutine's again. Only the loop writes in/.
	type receipt struct {
		cc    CrewConf
		files []FetchedFile
		ack   chan []string
	}

	receipts := make(chan receipt)

	for _, l := range h.order {
		if cc := h.crews[l]; cc.remote() {
			go fetchLoop(ctx, s, cc, func(files []FetchedFile) ([]string, bool) {
				r := receipt{cc: cc, files: files, ack: make(chan []string, 1)}

				select {
				case receipts <- r:
				case <-ctx.Done():
					return nil, false
				}

				select {
				case names := <-r.ack:
					return names, true
				case <-ctx.Done():
					return nil, false
				}
			})
		}
	}

	polling := false
	poll := func() {
		if polling {
			return
		}

		off, err := s.readOffset()
		if err != nil {
			s.corrupt(err)

			return
		}

		polling = true
		offsets <- off
	}

	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()

	var pauseUntil time.Time

	for {
		if time.Now().After(pauseUntil) {
			poll()
		}

		select {
		case <-ctx.Done():
			return nil
		case b := <-polled:
			polling = false

			if b.err != nil {
				s.logf("getUpdates: %v", b.err)

				pauseUntil = time.Now().Add(5 * time.Second)

				var ce *CallError
				if errors.As(b.err, &ce) && ce.After > 0 {
					pauseUntil = time.Now().Add(ce.After)
				}

				continue
			}

			if _, ok := s.updates(ctx, b.ups); !ok {
				pauseUntil = time.Now().Add(30 * time.Second)
			}
		case r := <-receipts:
			r.ack <- s.receive(r.cc, r.files)
		case <-tick.C:
			s.pass(ctx)
			s.editPass(ctx)
			s.tellFaults(ctx)
		}
	}
}

// fetchLoop fetches a remote crew's spool every 20 seconds, hands what came to keep, and acks what keep returns. It
// writes nothing of the state: keep is the loop's.
func fetchLoop(ctx context.Context, s *state, cc CrewConf, keep func([]FetchedFile) ([]string, bool)) {
	for {
		files, err := s.fetchRemote(ctx, cc)
		if err == nil {
			names, ok := keep(files)
			if !ok {
				return
			}

			err = s.ackRemote(ctx, cc, names)
		}

		if err != nil && ctx.Err() == nil {
			s.logf("%s: %v", cc.Label, err)
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(20 * time.Second):
		}
	}
}

// lockFile takes an exclusive lock on path, or says another hub holds it.
func lockFile(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()

		return nil, fmt.Errorf("another hub runs on %s", filepath.Dir(path))
	}

	return func() { _ = f.Close() }, nil
}
