package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// A crew on another machine: the hub reaches it with the config's ssh argv and runs this same program there as
// `zmina-telegram remote --crew <file> --name <plugin> <op>`. Ops: fetch prints what the crew's spool holds, ack removes
// the files the hub has kept, answer runs one answer's argv (checked again there), todo prints zmina todo ls --json,
// status the crew's pulse, d gives the owner's line (on stdin) to the crew's dispatcher.

// remoteArgv is the argv that runs op for cc on its machine.
func (h *hub) remoteArgv(cc CrewConf, op string, args ...string) []string {
	bin := cc.Bin
	if bin == "" {
		bin = "zmina-telegram"
	}

	argv := slices.Clone(cc.SSH)
	argv = append(argv, bin, "remote", "--crew", cc.Crew, "--name", h.Name, op)

	return append(argv, args...)
}

// remote says whether the crew is reached from afar: by ssh (or another argv that runs a command there), or by relay.
func (cc CrewConf) remote() bool { return len(cc.SSH) > 0 || cc.Relay != "" }

// remoteCall runs op for cc on its machine, as remoteMain there: what it printed, its exit code, err when it could not be
// run at all (a relayed machine not connected, too).
func (s *state) remoteCall(ctx context.Context, cc CrewConf, op string, args []string, stdin []byte) ([]byte, int, error) {
	if cc.Relay != "" {
		if s.relay == nil {
			return nil, -1, errNotConnected{cc.Relay}
		}

		return s.relay.call(ctx, cc.Relay, relayReq{Crew: cc.Crew, Name: s.Name, Op: op, Args: args, Stdin: stdin})
	}

	return s.run(ctx, s.remoteArgv(cc, op, args...), stdin, nil)
}

// Fetched is what fetch prints: the spool's files, oldest first, at most about 1 MiB of them.
type Fetched struct {
	Files []FetchedFile `json:"files"`
}

// FetchedFile is one spool file: its name and its bytes.
type FetchedFile struct {
	Name string `json:"name"`
	Data string `json:"data"` // base64
}

// remoteReply is what a write (answer, d) prints: OK when it was done; Unknown when it was started and what came of it is
// not known there either (its run outlived the request's time); neither, when it was not done.
type remoteReply struct {
	OK      bool   `json:"ok"`
	Unknown bool   `json:"unknown,omitempty"`
	Said    string `json:"said"`
}

// writeReq is the stdin of a write: Until is when the hub stops waiting for it, in Unix milliseconds of the clock of the
// machine it runs on; a write read after it, or without it, is not done.
type writeReq struct {
	Argv  []string `json:"argv,omitempty"`
	Text  string   `json:"text,omitempty"`
	Until int64    `json:"until"`
}

// readWrite reads a write's stdin and says why it is not to be run, if it is not; ctx is held to its expiry.
func readWrite(ctx context.Context, stdin io.Reader) (context.Context, context.CancelFunc, writeReq, string) {
	var req writeReq

	data, err := io.ReadAll(io.LimitReader(stdin, 64<<10))
	if err != nil || json.Unmarshal(data, &req) != nil {
		return ctx, func() {}, req, "запрос не читается"
	}

	if req.Until <= 0 {
		return ctx, func() {}, req, "запрос без срока: не выполнено"
	}

	until := time.UnixMilli(req.Until)
	if !time.Now().Before(until) {
		return ctx, func() {}, req, fmt.Sprintf("просрочено на %s: хаб уже не ждал ответа, не выполнено", time.Since(until).Round(time.Second))
	}

	ctx, cancel := context.WithDeadline(ctx, until)

	return ctx, cancel, req, ""
}

// fetch takes what waits in a remote crew's spool into the hub's in/ for it, then has it removed there: the three steps
// below in a row, for a caller that is the one goroutine that changes the state. serve runs fetchRemote and ackRemote
// in a goroutine of their own and receive in its loop.
func (s *state) fetch(ctx context.Context, cc CrewConf) error {
	files, err := s.fetchRemote(ctx, cc)
	if err != nil {
		return err
	}

	return s.ackRemote(ctx, cc, s.receive(cc, files))
}

// fetchRemote reads what waits in a remote crew's spool. It only runs the ssh: it writes nothing here.
func (s *state) fetchRemote(ctx context.Context, cc CrewConf) ([]FetchedFile, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	out, code, err := s.remoteCall(ctx, cc, "fetch", nil, nil)
	if err != nil {
		return nil, err
	}

	if code != 0 {
		return nil, fmt.Errorf("fetch: exit %d: %s", code, firstLine(out))
	}

	var f Fetched
	if err := json.Unmarshal(out, &f); err != nil {
		return nil, fmt.Errorf("fetch: %w", err)
	}

	for _, file := range f.Files {
		if !spoolNameRe.MatchString(file.Name) {
			return nil, fmt.Errorf("fetch: a file named %q", file.Name)
		}
	}

	return f.Files, nil
}

// ackRemote has the files named removed from a remote crew's spool.
func (s *state) ackRemote(ctx context.Context, cc CrewConf, names []string) error {
	if len(names) == 0 {
		return nil
	}

	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	out, code, err := s.remoteCall(ctx, cc, "ack", names, nil)
	if err != nil {
		return err
	}

	if code != 0 {
		return fmt.Errorf("ack: exit %d: %s", code, firstLine(out))
	}

	return nil
}

// receive keeps what a fetch brought in the crew's in/, and returns the names that may be removed there: each one kept
// here, byte for byte as it came, or in quarantine, or taken already. A file is kept as it came, whatever its line: one
// that does not read is quarantined by the pass, where the owner is told. A fetched file never goes over one that is
// here. Every name the hub is done with has a receipt in taken/: the very bytes it took. The same bytes fetched again
// (an ack that did not go) are acked again and nothing else; other bytes under a name with a receipt are kept in
// quarantine and reported, and become its receipt. A file whose bytes are not the sum its name carries is not the
// plugin's: it is quarantined, never in in/, and its receipt written before it is acked. The same bytes in in/ again
// are already kept; other bytes there leave the file here as it is, for the pass to read or quarantine, and the remote
// one where it is, until the name is free.
func (s *state) receive(cc CrewConf, files []FetchedFile) []string {
	dir := s.inDir(cc.Label)

	s.forget(cc, files)

	var kept []string

	for _, file := range files {
		data, err := base64.StdEncoding.DecodeString(file.Data)
		if err != nil {
			s.fault("fetch "+cc.Label+" "+file.Name, fmt.Sprintf("с %s пришёл файл %s, который не читается (%v): не взят, остался там.", shortLabel(cc.Label), file.Name, err))

			continue
		}

		receipt := filepath.Join(s.takenDir(cc.Label), file.Name)

		had, err := os.ReadFile(receipt)
		switch {
		case err == nil && bytes.Equal(had, data):
			kept = append(kept, file.Name)

			continue
		case err == nil:
			if s.quarantineFetched(cc, file.Name, data, "пришло снова, но не тем, что уже взято") {
				kept = append(kept, file.Name)
			}

			continue
		case !missing(err):
			s.fault("spool "+receipt, "spool не читается: "+err.Error())

			continue
		}

		if !nameFits(file.Name, data) {
			if s.quarantineFetched(cc, file.Name, data, "не то, что названо в имени файла") {
				kept = append(kept, file.Name)
			}

			continue
		}

		path := filepath.Join(dir, file.Name)

		have, err := os.ReadFile(path)
		switch {
		case err == nil && bytes.Equal(have, data):
			kept = append(kept, file.Name)
		case err == nil:
			s.fault("conflict "+path, fmt.Sprintf("с %s снова пришёл %s, а здесь под тем же именем другое: здесь оставлено как есть (%s), там не удалено.", shortLabel(cc.Label), file.Name, path))
		case !missing(err):
			s.fault("spool "+path, "spool не читается: "+err.Error())
		default:
			if err := writeFile(path, data); err != nil {
				s.fault("io "+err.Error(), "ошибка файла: "+err.Error())

				continue
			}

			kept = append(kept, file.Name)
		}
	}

	return kept
}

// quarantineFetched keeps fetched bytes that are not to be taken in quarantine, tells the owner, and writes them as the
// name's receipt, so the same bytes fetched again are only acked. It says whether the name may be acked: only once both
// are written; without the receipt the remote file stays, and nothing is lost.
func (s *state) quarantineFetched(cc CrewConf, name string, data []byte, why string) bool {
	dst, err := s.quarantineBytes(cc.Label, name, data)
	if err != nil {
		s.fault("io "+err.Error(), "ошибка файла: "+err.Error())

		return false
	}

	s.fault("quarantine "+dst, fmt.Sprintf("с %s пришло событие %s, %s: отложено как есть в %s и выполняться не будет.", shortLabel(cc.Label), name, why, dst))

	if err := writeFile(filepath.Join(s.takenDir(cc.Label), name), data); err != nil {
		s.fault("io "+err.Error(), "ошибка файла: "+err.Error())

		return false
	}

	return true
}

// forget removes from taken/ the names the remote spool no longer has. What fetch prints is the spool from its oldest
// file on, in order, as much as fits: a name not in it that sorts before its last one is gone there, and so is every
// name when it is empty. A name after its last one may be there still, and is kept.
func (s *state) forget(cc CrewConf, files []FetchedFile) {
	dir := s.takenDir(cc.Label)

	names, err := spoolList(dir)
	if err != nil {
		s.fault("spool "+dir, "spool не читается: "+err.Error())

		return
	}

	listed := map[string]bool{}
	last := ""

	for _, f := range files {
		listed[f.Name] = true
		last = max(last, f.Name)
	}

	for _, n := range names {
		if listed[n] || (len(files) > 0 && n > last) {
			continue
		}

		if err := os.Remove(filepath.Join(dir, n)); err != nil && !missing(err) {
			s.fault("spool "+dir, "spool-файл не удаляется: "+err.Error())
		}
	}
}

// remoteAnswer runs an answer on the crew's machine.
func (s *state) remoteAnswer(ctx context.Context, cc CrewConf, argv []string) (outcome, string) {
	return s.remoteWrite(ctx, cc, "answer", writeReq{Argv: argv}, writeKey("answer", cc.Crew, argv...))
}

// writeKey names a write by what it does: the op, the crew, and its words (an answer's argv, a /d's text). The same key
// again is the same write: a relay that did it once does not do it again (relayMemo).
func writeKey(op, crew string, words ...string) string {
	h := sha256.New()

	for _, w := range append([]string{op, crew}, words...) {
		h.Write([]byte(w))
		h.Write([]byte{0})
	}

	return op + ":" + hex.EncodeToString(h.Sum(nil))[:32]
}

// remoteWrite runs a write (answer, d) for cc on its machine and says what came of it. The write carries when the hub
// stops waiting, in that machine's own time, and is not done there after it. It is said not done only when it surely was
// not: never sent (a relay not connected), refused there unrun, or done there and failed by zmina's word; a request that
// went and of which no word came back, or whose word does not read, is unknown.
func (s *state) remoteWrite(ctx context.Context, cc CrewConf, op string, req writeReq, key string) (outcome, string) {
	dl, ok := ctx.Deadline()
	if !ok {
		var cancel context.CancelFunc

		dl = s.now().Add(relayWait)
		ctx, cancel = context.WithDeadline(ctx, dl)

		defer cancel()
	}

	var (
		out  []byte
		code int
		err  error
	)

	if cc.Relay != "" {
		skew, up := time.Duration(0), false
		if s.relay != nil {
			skew, up = s.relay.skew(cc.Relay)
		}

		if !up {
			return notDone, errNotConnected{cc.Relay}.Error()
		}

		req.Until = dl.Add(skew).UnixMilli()
		in, _ := json.Marshal(req)

		out, code, err = s.relay.call(ctx, cc.Relay, relayReq{Crew: cc.Crew, Name: s.Name, Op: op, Stdin: in, Until: req.Until, Key: key})
	} else {
		// ssh, or sudo on this machine: the far clock is taken to be this one (one machine's, or NTP's).
		req.Until = dl.UnixMilli()
		in, _ := json.Marshal(req)

		out, code, err = s.run(ctx, s.remoteArgv(cc, op), in, nil)
		if err == nil && ctx.Err() != nil {
			err = errUncertain{"не ответил вовремя"}
		}
	}

	if err != nil {
		if isUncertain(err) {
			return unknown, err.Error()
		}

		return notDone, err.Error()
	}

	var r remoteReply
	if jerr := json.Unmarshal(out, &r); jerr != nil {
		return unknown, fmt.Sprintf("с той машины пришло не то (exit %d): %s", code, firstLine(out))
	}

	switch {
	case r.OK:
		return done, r.Said
	case r.Unknown:
		return unknown, r.Said
	}

	return notDone, r.Said
}

// ranWrite says what came of an answer's run: unknown when it outlived its time or was killed (it may have done its work
// first); not done when it did not start, or zmina said no (an exit other than 0); done when zmina said yes.
func ranWrite(ctx context.Context, out []byte, code int, err error) (outcome, string) {
	switch {
	case ctx.Err() != nil:
		return unknown, "ответ не кончился вовремя: " + cmp.Or(firstLine(out), ctx.Err().Error())
	case err != nil:
		return notDone, err.Error()
	case code < 0:
		return unknown, "ответ оборван, не кончившись: " + cmp.Or(firstLine(out), "убит сигналом")
	case code != 0:
		return notDone, firstLine(out)
	}

	return done, firstLine(out)
}

// reply prints a write's reply.
func reply(w io.Writer, r remoteReply) error { return json.NewEncoder(w).Encode(r) }

// remoteMain is the remote side: one op for one crew, on its machine.
func remoteMain(ctx context.Context, crew, name, op string, args []string, stdin io.Reader, stdout io.Writer, run runner) error {
	if !filepath.IsAbs(crew) || filepath.Clean(crew) != crew {
		return errors.New("--crew: a clean absolute path")
	}

	if !nameRe.MatchString(name) {
		return errors.New("--name: a plugin's name")
	}

	if _, err := os.Stat(crew); err != nil {
		return err
	}

	dir := spoolDir(crew, name)

	switch op {
	case "fetch":
		names, err := spoolList(dir)
		if err != nil {
			return err
		}

		f := Fetched{Files: []FetchedFile{}}
		size := 0

		for _, n := range names {
			data, err := os.ReadFile(filepath.Join(dir, n))
			if err != nil {
				return err
			}

			if size > 0 && size+len(data) > spoolLineMax {
				break
			}

			size += len(data)
			f.Files = append(f.Files, FetchedFile{Name: n, Data: base64.StdEncoding.EncodeToString(data)})
		}

		return json.NewEncoder(stdout).Encode(f)
	case "ack":
		for _, n := range args {
			if !spoolNameRe.MatchString(n) {
				return fmt.Errorf("ack: %q is no spool file", n)
			}

			if err := os.Remove(filepath.Join(dir, n)); err != nil && !missing(err) {
				return err
			}
		}

		return nil
	case "answer":
		ctx, cancel, req, why := readWrite(ctx, stdin)
		defer cancel()

		if why != "" {
			return reply(stdout, remoteReply{Said: why})
		}

		if err := checkArgv(req.Argv, crew, name); err != nil {
			return reply(stdout, remoteReply{Said: err.Error()})
		}

		out, code, err := run(ctx, req.Argv, nil, []string{"ZMINA_PLUGIN=" + name})
		o, said := ranWrite(ctx, out, code, err)

		return reply(stdout, remoteReply{OK: o == done, Unknown: o == unknown, Said: said})
	case "status":
		st, err := crewStatus(ctx, run, crew)
		if err != nil {
			return err
		}

		return json.NewEncoder(stdout).Encode(st)
	case "d":
		ctx, cancel, req, why := readWrite(ctx, stdin)
		defer cancel()

		if why != "" {
			return reply(stdout, remoteReply{Said: why})
		}

		said, err := crewDispatch(ctx, run, crew, req.Text)
		if err != nil {
			return reply(stdout, remoteReply{Unknown: isUncertain(err), Said: err.Error()})
		}

		return reply(stdout, remoteReply{OK: true, Said: said})
	case "todo":
		out, code, err := run(ctx, []string{"zmina", "--crew", crew, "todo", "ls", "--json"}, nil, nil)
		if err != nil {
			return err
		}

		if _, err := stdout.Write(out); err != nil {
			return err
		}

		if code != 0 {
			return fmt.Errorf("todo ls: exit %d", code)
		}

		return nil
	default:
		return fmt.Errorf("remote: no op %q (fetch, ack, answer, todo, status, d)", op)
	}
}
